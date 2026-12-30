// Package logic 是 go-zero 的业务逻辑层：承接 handler 的请求，调 store/k8s/queue 完成业务。
// 设计：handler 只做参数绑定，logic 承载全部业务逻辑——这样业务可以被复用（如未来 RPC 接入），
// 且 logic 层可以独立单测（只 mock ServiceContext 里的依赖）。
package logic // logic 层：业务核心，不感知 HTTP

import (
	"context"       // 请求上下文（超时/取消透传）
	"encoding/json" // 审计日志 detail 反序列化
	"errors"        // errors.Is：区分 ErrNotFound 与其他错误
	"fmt"           // 错误包装 fmt.Errorf
	"log"           // 入队失败降级日志
	"regexp"        // 环境变量名校验
	"strconv"       // limit/offset 字符串转整数（ListReq 收敛）
	"strings"       // 标签过滤：Split / SplitN
	"time"          // 进度流轮询间隔

	"k8s.io/apimachinery/pkg/api/resource" // 任务资源规格校验（cpu / memory / nvidia.com/gpu）

	"base/internal/model"   // 领域模型（状态机定义）
	"base/internal/store"   // 状态机仓储接口
	"base/internal/svc"     // 依赖容器
	"base/internal/types"   // HTTP 契约
	"base/internal/util"    // 分页归一化
	"base/internal/webhook" // 终态回调（第一梯队-3）
)

// TaskLogic 封装任务相关的业务方法（go-zero 标准：每个资源一个 Logic 结构体）
type TaskLogic struct {
	ctx    context.Context     // 请求上下文（从 handler 透传）
	svcCtx *svc.ServiceContext // 依赖容器（store/k8s/queue/cache）
}

// NewTaskLogic 构造 TaskLogic（handler 层调用，每次请求新实例）
func NewTaskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TaskLogic {
	return &TaskLogic{ctx: ctx, svcCtx: svcCtx}
}

// Submit 幂等提交任务：落 PG + 入队 + 初始态路由。
// 设计决策：
//   - 依赖未满足 → SetInitialPhase(Blocked)
//   - 有并发限制 → SetInitialPhase(Queued)
//   - 否则保持 Pending（调度器后续处理）
//   - 数组作业：arraySize > 1 时一次创建 N 个 task（对标 AWS Batch array jobs）
//   - 租户配额：submitter 超过配额返回 429
//
// 返回：(resp, httpStatus, error) —— handler 按 httpStatus 决定状态码
func (l *TaskLogic) Submit(req *types.SubmitReq) (*types.TaskResp, int, error) {
	// 必填校验
	if req.ID == "" || req.Image == "" {
		return nil, 422, errors.New("id and image are required")
	}
	// 已认证请求强制以 JWT subject 作为 submitter（P1-02）
	req.Submitter = actorSubmitter(l.ctx, req.Submitter)
	// 缺省值（与旧 handler 一致）
	if req.TimeoutSeconds == 0 {
		req.TimeoutSeconds = 600
	}
	if req.TimeoutSeconds < 0 || req.TimeoutSeconds > 86400 {
		return nil, 422, errors.New("timeoutSeconds must be in [0, 86400]")
	}
	if req.BackoffLimit == 0 {
		req.BackoffLimit = 2
	}
	if req.BackoffLimit < 0 {
		return nil, 422, fmt.Errorf("%w: backoffLimit must be >= 0", ErrInvalidArgument)
	}
	if req.Priority < 0 {
		return nil, 422, errors.New("priority must be >= 0")
	}
	// Webhook 回调 URL 校验：拒绝非 http(s)、内网/回环/链路本地地址（防 SSRF）
	if req.CallbackURL != "" {
		if err := webhook.ValidateURL(req.CallbackURL); err != nil {
			return nil, 422, fmt.Errorf("%w: callbackUrl: %v", ErrInvalidArgument, err)
		}
	}
	// 通用任务运行参数校验：名称、环境变量、入口/参数、工作目录与资源规格。
	// 通用任务不绑定数据集/模型，但必须能安全表达任意容器镜像的常见运行配置。
	name, workingDir, err := normalizeTaskIdentity(req.Name, req.WorkingDir)
	if err != nil {
		return nil, 422, err
	}
	req.Name, req.WorkingDir = name, workingDir
	env, err := normalizeTaskEnv(req.Env)
	if err != nil {
		return nil, 422, err
	}
	req.Env = env
	req.Entrypoint = normalizeTaskArgv(req.Entrypoint)
	req.Command = normalizeTaskArgv(req.Command)
	resources, err := normalizeTaskResources(req.Resources)
	if err != nil {
		return nil, 422, err
	}
	req.Resources = resources

	// 数组作业规模上限（审计 P1-12）
	if req.ArraySize > 1000 {
		return nil, 422, fmt.Errorf("%w: arraySize must be <= 1000", ErrInvalidArgument)
	}

	// 幂等快速路径：已存在直接返回（HTTP 200，不是 201）——必须在配额检查与数组分支之前，
	// 否则重复提交会被配额拦截或重复创建子任务（审计 P1-12）
	// 账号归属校验 + 幂等快速路径：已存在任务仅允许提交者本人/admin 读取；
	// 数组作业若首子任务已存在但尾部缺失（上次部分失败），继续走 SubmitArray 幂等补齐。
	arrayPartial := false
	if req.ArraySize > 1 {
		firstID := fmt.Sprintf("%s-0", req.ID)
		if existing, err := l.svcCtx.Store.Get(l.ctx, firstID); err == nil {
			if !actorCanAccessOwner(l.ctx, existing.Submitter) {
				return nil, 403, fmt.Errorf("%w: task %s belongs to another submitter", ErrForbidden, firstID)
			}
			lastID := fmt.Sprintf("%s-%d", req.ID, req.ArraySize-1)
			if _, err := l.svcCtx.Store.Get(l.ctx, lastID); err == nil {
				return convertTask(existing), 200, nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, 500, err
			}
			arrayPartial = true // 已存在部分子任务：跳过配额，补齐缺失项
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, 500, err
		}
	} else if existing, err := l.svcCtx.Store.Get(l.ctx, req.ID); err == nil {
		if !actorCanAccessOwner(l.ctx, existing.Submitter) {
			return nil, 403, fmt.Errorf("%w: task %s belongs to another submitter", ErrForbidden, req.ID)
		}
		return convertTask(existing), 200, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err // 非"不存在"的错误是真故障
	}

	// GPU 容量预检放在幂等快速路径之后：重复提交同一任务应直接返回已有任务，
	// 不能因集群当前 GPU 容量变化把幂等重试误判为 422。
	if gpuRequested := taskGPURequest(resources); gpuRequested > 0 {
		if err := ValidateGPURequest(l.ctx, l.svcCtx, gpuRequested); err != nil {
			return nil, 422, err
		}
	}

	// 依赖合法性校验（P2-02）：拒绝自依赖与不存在的上游任务，避免任务永久停留 Blocked。
	for _, dep := range req.DependsOn {
		dep = strings.TrimSpace(dep)
		if dep == "" || dep == req.ID {
			return nil, 422, fmt.Errorf("%w: invalid dependency %q", ErrInvalidArgument, dep)
		}
		depTask, err := l.svcCtx.Store.Get(l.ctx, dep)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, 422, fmt.Errorf("%w: dependency %q not found", ErrInvalidArgument, dep)
			}
			return nil, 500, err
		}
		if !actorCanAccessOwner(l.ctx, depTask.Submitter) {
			return nil, 422, fmt.Errorf("%w: dependency %q not found or inaccessible", ErrInvalidArgument, dep)
		}
	}

	// 租户配额检查（对标阿里云 RAM / AWS IAM 配额管理）；补齐已有数组子任务不重复占配额
	if !arrayPartial && l.svcCtx.Config.Quota.SubmitQuota != nil {
		if limit, ok := l.svcCtx.Config.Quota.SubmitQuota[req.Submitter]; ok && limit > 0 {
			if err := l.checkQuota(l.ctx, req.Submitter, limit); err != nil {
				return nil, 429, fmt.Errorf("quota exceeded: %w", err)
			}
		}
	}

	// 数组作业：arraySize > 1 时一次创建 N 个 task（对标 AWS Batch array jobs）
	if req.ArraySize > 1 {
		t := &model.Task{
			Name: req.Name, Image: req.Image, Entrypoint: req.Entrypoint, Command: req.Command,
			WorkingDir: req.WorkingDir, Env: req.Env,
			TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
			ConcurrencyGroup: req.ConcurrencyGroup, Submitter: req.Submitter,
			Priority: req.Priority, DependsOn: req.DependsOn, Spot: req.Spot,
			CallbackURL: req.CallbackURL, Labels: req.Labels, GangSize: req.GangSize,
			QueueID: req.QueueID, Resources: req.Resources,
		}
		created, newCount, err := l.svcCtx.Store.SubmitArray(l.ctx, req.ID, t, req.ArraySize)
		if err != nil {
			return nil, 500, err
		}
		if len(created) == 0 {
			return nil, 500, errors.New("array job creation produced no tasks") // 全部子任务创建失败
		}
		// 仅在确有新建子任务时入队（Redis 不可用时跳过，dispatch 兜底扫描会补发）
		if newCount > 0 && l.svcCtx.Queue != nil {
			for _, ct := range created {
				if err := l.svcCtx.Queue.Push(l.ctx, ct.ID); err != nil {
					log.Printf("submit array %s: enqueue failed: %v", ct.ID, err)
				}
			}
		}
		status := 201
		if arrayPartial || newCount == 0 {
			status = 200
		}
		return convertTask(created[0]), status, nil // 返回第一个任务（其余按 id 查询）
	}

	// 落 PG（SQL 侧 ON CONFLICT DO NOTHING 是并发兜底，RowsAffected=0 表示并发重复提交）
	t := &model.Task{
		ID: req.ID, Name: req.Name, Image: req.Image, Entrypoint: req.Entrypoint, Command: req.Command,
		WorkingDir: req.WorkingDir, Env: req.Env,
		TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
		ConcurrencyGroup: req.ConcurrencyGroup, Submitter: req.Submitter,
		Priority: req.Priority, DependsOn: req.DependsOn, Spot: req.Spot,
		CallbackURL: req.CallbackURL, Labels: req.Labels, GangSize: req.GangSize,
		QueueID: req.QueueID, Resources: req.Resources,
		Phase: model.PhasePending,
	}
	inserted, err := l.svcCtx.Store.Submit(l.ctx, t)
	if err != nil {
		return nil, 500, err
	}
	// 初始态（Blocked/Queued/Pending）已由 Store.Submit 在插入事务内原子计算，避免提前下发窗口。

	// 只有本次真正插入的任务才入队，避免并发重复提交重复入队
	if inserted && l.svcCtx.Queue != nil {
		if err := l.svcCtx.Queue.Push(l.ctx, req.ID); err != nil {
			log.Printf("submit %s: enqueue failed (task persisted, relies on reconcile): %v", req.ID, err)
		}
	}

	// 回读拿全字段（默认值等）；读失败返回错误而非静默 null 成功
	created, err := l.svcCtx.Store.Get(l.ctx, req.ID)
	if err != nil {
		return nil, 0, fmt.Errorf("submit %s: read back: %w", req.ID, err)
	}
	if !inserted {
		return convertTask(created), 200, nil
	}
	return convertTask(created), 201, nil
}

// checkQuota 检查 submitter 的并发任务数是否超过配额。
// 实现：统计当前 Running 状态的 task 数，超过 limit 返回错误。
func (l *TaskLogic) checkQuota(ctx context.Context, submitter string, limit int) error {
	// 分页统计全部 Running 任务：不能只取第一页（曾经传入 10000 被归一成 50 条导致配额绕过）
	const pageSize = util.MaxListLimit
	count := 0
	for offset := 0; offset <= 1000000; offset += pageSize {
		rows, err := l.svcCtx.Store.List(ctx, string(model.PhaseRunning), pageSize, offset)
		if err != nil {
			return err
		}
		for _, t := range rows {
			if t.Submitter == submitter {
				count++
			}
		}
		if len(rows) < pageSize {
			break
		}
	}
	if count >= limit {
		return fmt.Errorf("submitter %s has %d running tasks (limit %d)", submitter, count, limit)
	}
	return nil
}

// GetTask 查任务详情：先查 cache（终态探测），miss 回源 PG。
// 返回 ErrNotFound 时 handler 映射 404
func (l *TaskLogic) GetTask(id string) (*types.TaskResp, error) {
	t, err := l.svcCtx.Store.Get(l.ctx, id)
	if err != nil {
		return nil, err // handler 层判断是否 ErrNotFound
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "task "+id); err != nil {
		return nil, err
	}
	return convertTask(t), nil
}

// ListTasks 分页列表：收敛 limit/offset 边界（1~100，默认 20），支持标签过滤。
func (l *TaskLogic) ListTasks(phase string, limit, offsetStr, labels string) ([]*types.TaskResp, error) {
	limitN, _ := strconv.Atoi(limit)
	limitN = util.NormalizeListLimit(limitN)
	offsetN, _ := strconv.Atoi(offsetStr)
	if offsetN < 0 {
		offsetN = 0
	}

	// 标签过滤（客户端传 "team=ml,env=prod" 格式）：过滤条件下沉 SQL，保证分页条数与页内内容正确
	var (
		tasks []*model.Task
		err   error
	)
	if labelMap := parseLabelFilter(labels); len(labelMap) > 0 {
		tasks, err = l.svcCtx.Store.ListFiltered(l.ctx, phase, labelMap, limitN, offsetN)
	} else {
		tasks, err = l.svcCtx.Store.List(l.ctx, phase, limitN, offsetN)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*types.TaskResp, 0, len(tasks))
	for _, t := range tasks {
		if !actorCanAccessOwner(l.ctx, t.Submitter) {
			continue
		}
		out = append(out, convertTask(t))
	}
	return out, nil
}

// CountTasks 统计当前调用方可见的任务总数（分页 Total 与列表过滤口径一致）。
func (l *TaskLogic) CountTasks(phase, labels string) (int, error) {
	submitter := ""
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin {
		if strings.TrimSpace(subject) == "" {
			return 0, nil
		}
		submitter = strings.TrimSpace(subject)
	}
	return l.svcCtx.Store.CountFiltered(l.ctx, phase, parseLabelFilter(labels), submitter)
}

// parseLabelFilter 解析 "team=ml,env=prod" 为 map；缺失 '=' 的畸形项沿用旧语义忽略。
func parseLabelFilter(filter string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(filter, ",") {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 {
			continue
		}
		out[kv[0]] = kv[1]
	}
	return out
}

// matchLabels 检查任务标签是否匹配过滤条件（逗号分隔 key=value 对）
func matchLabels(taskLabels map[string]string, filter string) bool {
	for _, pair := range strings.Split(filter, ",") {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 {
			continue
		}
		if taskLabels[kv[0]] != kv[1] {
			return false
		}
	}
	return true
}

// CancelTask 幂等取消：已终态直接返回当前状态，不报错。
func (l *TaskLogic) CancelTask(id string) (*types.TaskResp, error) {
	t, err := l.svcCtx.Store.Get(l.ctx, id)
	if err != nil {
		return nil, err // handler 层判断是否 ErrNotFound → 404
	}
	if err := requireOwnerAccess(l.ctx, t.Submitter, "task "+id); err != nil {
		return nil, err
	}
	if t.Phase.IsTerminal() {
		return convertTask(t), nil // 幂等：终态不重复操作
	}
	if err := l.svcCtx.Store.RequestCancel(l.ctx, id); err != nil {
		return nil, err
	}
	updated, err := l.svcCtx.Store.Get(l.ctx, id)
	if err != nil {
		return nil, fmt.Errorf("cancel %s: read back: %w", id, err)
	}
	return convertTask(updated), nil
}

// Stats 查询平台统计：按 phase 计数 + 按并发分组统计 running 数
func (l *TaskLogic) Stats() (*types.StatsResp, error) {
	data, err := l.svcCtx.Store.Stats(l.ctx)
	if err != nil {
		return nil, err
	}
	// 防御性类型断言：store 契约变化（如返回 nil）时不 panic
	byPhase, _ := data["byPhase"].(map[string]int)
	runningByGroup, _ := data["runningByGroup"].(map[string]int)
	return &types.StatsResp{
		ByPhase:        byPhase,
		RunningByGroup: runningByGroup,
	}, nil
}

// ---- Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）----

// CreateCron 创建定时任务（归属强制取 JWT subject；同 ID 幂等返回前先校验归属）
func (l *TaskLogic) CreateCron(req *types.CronJobReq) (*types.CronJobResp, error) {
	if req.ID == "" || req.Expression == "" || req.TaskSpec.Image == "" {
		return nil, fmt.Errorf("%w: id, expression and taskSpec.image are required", ErrInvalidArgument)
	}
	if err := normalizeTaskSpecRuntime(&req.TaskSpec); err != nil {
		return nil, err
	}
	submitter := actorSubmitter(l.ctx, "")
	if existing, err := l.svcCtx.Store.GetCronJob(l.ctx, req.ID); err == nil {
		cj, ok := existing.(store.CronJobRow)
		if !ok {
			return nil, fmt.Errorf("unexpected cron job type %T", existing)
		}
		if err := requireOwnerAccess(l.ctx, cj.Submitter, "cron job "+req.ID); err != nil {
			return nil, err
		}
		return convertCronJob(cj)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err := l.svcCtx.Store.CreateCronJob(l.ctx, req.ID, req.Name, req.Expression, submitter, req.TaskSpec); err != nil {
		return nil, err
	}
	j, err := l.svcCtx.Store.GetCronJob(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	cj, ok := j.(store.CronJobRow)
	if !ok {
		return nil, fmt.Errorf("unexpected cron job type %T", j)
	}
	if err := requireOwnerAccess(l.ctx, cj.Submitter, "cron job "+req.ID); err != nil {
		return nil, err
	}
	return convertCronJob(cj)
}

// ListCron 列出定时任务（非 admin 仅返回自己创建的 Cron；历史无归属数据仅 admin 可见）
func (l *TaskLogic) ListCron() ([]*types.CronJobResp, error) {
	var jobs []any
	var err error
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin {
		jobs, err = l.svcCtx.Store.ListCronJobsBySubmitter(l.ctx, subject)
	} else {
		jobs, err = l.svcCtx.Store.ListCronJobs(l.ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*types.CronJobResp, 0, len(jobs))
	for _, j := range jobs {
		cj, ok := j.(store.CronJobRow)
		if !ok {
			continue
		}
		resp, err := convertCronJob(cj)
		if err != nil {
			continue
		}
		out = append(out, resp)
	}
	return out, nil
}

// GetCron 查定时任务详情（归属校验：仅创建者或 admin）
func (l *TaskLogic) GetCron(id string) (*types.CronJobResp, error) {
	j, err := l.svcCtx.Store.GetCronJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	cj, ok := j.(store.CronJobRow)
	if !ok {
		return nil, fmt.Errorf("unexpected cron job type %T", j)
	}
	if err := requireOwnerAccess(l.ctx, cj.Submitter, "cron job "+id); err != nil {
		return nil, err
	}
	return convertCronJob(cj)
}

// DeleteCron 删除定时任务（先校验归属，防止跨租户删除）
func (l *TaskLogic) DeleteCron(id string) error {
	j, err := l.svcCtx.Store.GetCronJob(l.ctx, id)
	if err != nil {
		return err
	}
	cj, ok := j.(store.CronJobRow)
	if !ok {
		return fmt.Errorf("unexpected cron job type %T", j)
	}
	if err := requireOwnerAccess(l.ctx, cj.Submitter, "cron job "+id); err != nil {
		return err
	}
	return l.svcCtx.Store.DeleteCronJob(l.ctx, id)
}

// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----

// CreateTemplate 创建任务模板（submitter 强制取 JWT subject，忽略请求体自报；同 ID 幂等前先校验归属）
func (l *TaskLogic) CreateTemplate(req *types.TemplateReq) (*types.TemplateResp, error) {
	if req.ID == "" || req.Name == "" || req.Image == "" {
		return nil, fmt.Errorf("%w: id, name and image are required", ErrInvalidArgument)
	}
	req.Submitter = actorSubmitter(l.ctx, req.Submitter)
	if existing, err := l.svcCtx.Store.GetTemplate(l.ctx, req.ID); err == nil {
		tr, ok := existing.(store.TemplateRow)
		if !ok {
			return nil, fmt.Errorf("unexpected template type %T", existing)
		}
		if err := requireOwnerAccess(l.ctx, tr.Submitter, "template "+req.ID); err != nil {
			return nil, err
		}
		return convertTemplate(tr)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err := l.svcCtx.Store.CreateTemplate(l.ctx, req); err != nil {
		return nil, err
	}
	t, err := l.svcCtx.Store.GetTemplate(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	tr, ok := t.(store.TemplateRow)
	if !ok {
		return nil, fmt.Errorf("unexpected template type %T", t)
	}
	if err := requireOwnerAccess(l.ctx, tr.Submitter, "template "+req.ID); err != nil {
		return nil, err
	}
	return convertTemplate(tr)
}

// ListTemplate 列出模板（非 admin 仅返回自己创建的模板；历史无归属数据仅 admin 可见）
func (l *TaskLogic) ListTemplate() ([]*types.TemplateResp, error) {
	var templates []any
	var err error
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin {
		templates, err = l.svcCtx.Store.ListTemplatesBySubmitter(l.ctx, subject)
	} else {
		templates, err = l.svcCtx.Store.ListTemplates(l.ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*types.TemplateResp, 0, len(templates))
	for _, t := range templates {
		tr, ok := t.(store.TemplateRow)
		if !ok {
			continue
		}
		resp, err := convertTemplate(tr)
		if err != nil {
			continue
		}
		out = append(out, resp)
	}
	return out, nil
}

// GetTemplate 查模板详情（归属校验：仅创建者或 admin）
func (l *TaskLogic) GetTemplate(id string) (*types.TemplateResp, error) {
	t, err := l.svcCtx.Store.GetTemplate(l.ctx, id)
	if err != nil {
		return nil, err
	}
	tr, ok := t.(store.TemplateRow)
	if !ok {
		return nil, fmt.Errorf("unexpected template type %T", t)
	}
	if err := requireOwnerAccess(l.ctx, tr.Submitter, "template "+id); err != nil {
		return nil, err
	}
	return convertTemplate(tr)
}

// DeleteTemplate 删除模板（先校验归属，防止跨租户删除）
func (l *TaskLogic) DeleteTemplate(id string) error {
	t, err := l.svcCtx.Store.GetTemplate(l.ctx, id)
	if err != nil {
		return err
	}
	tr, ok := t.(store.TemplateRow)
	if !ok {
		return fmt.Errorf("unexpected template type %T", t)
	}
	if err := requireOwnerAccess(l.ctx, tr.Submitter, "template "+id); err != nil {
		return err
	}
	return l.svcCtx.Store.DeleteTemplate(l.ctx, id)
}

// ---- Webhook 回调（第一梯队-3，对标 Airflow Callbacks）----

// FireWebhook 任务终态后异步 POST 到用户 callbackUrl（best-effort，不影响主流程）
func (l *TaskLogic) FireWebhook(t *model.Task, toPhase string, msg string) {
	if t.CallbackURL == "" {
		return
	}
	webhook.Send(t.CallbackURL, t.ID, string(toPhase), msg)
}

// convertCronJob 把 store CronJobRow 转成响应 DTO
func convertCronJob(j store.CronJobRow) (*types.CronJobResp, error) {
	resp := &types.CronJobResp{
		ID:         j.ID,
		Name:       j.Name,
		Expression: j.Expression,
		Enabled:    j.Enabled,
		CreatedAt:  j.CreatedAt,
		UpdatedAt:  j.UpdatedAt,
	}
	if j.LastRunAt.Valid {
		resp.LastRunAt = &j.LastRunAt.Time
	}
	return resp, nil
}

// convertTemplate 把 store templateRow 转成响应 DTO
func convertTemplate(t store.TemplateRow) (*types.TemplateResp, error) {
	return &types.TemplateResp{
		ID:               t.ID,
		Name:             t.Name,
		Image:            t.Image,
		TimeoutSeconds:   t.TimeoutSeconds,
		BackoffLimit:     t.BackoffLimit,
		ConcurrencyGroup: t.ConcurrencyGroup,
		Submitter:        t.Submitter,
		CreatedAt:        t.CreatedAt,
		UpdatedAt:        t.UpdatedAt,
	}, nil
}

// ---- 审计日志（第三梯队-15，对标 CloudTrail）----

// ListAuditLogs 查询审计日志（按资源 / 资源 ID / 操作人 / 动作 / 时间范围过滤）
func (l *TaskLogic) ListAuditLogs(resource, resourceID, actor, action string, from, to *time.Time, limit int) ([]*types.AuditLogResp, error) {
	logs, err := l.svcCtx.Store.ListAuditLogs(l.ctx, resource, resourceID, actor, action, from, to, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*types.AuditLogResp, 0, len(logs))
	for _, log := range logs {
		r, ok := log.(store.AuditLogRow)
		if !ok {
			continue
		}
		var detail map[string]interface{}
		if len(r.Detail) > 0 {
			_ = json.Unmarshal(r.Detail, &detail)
		}
		out = append(out, &types.AuditLogResp{
			ID: r.ID, Actor: r.Actor, Action: r.Action,
			Resource: r.Resource, ResourceID: r.ResourceID,
			Detail: detail, IPAddress: r.IPAddress, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// ---- DAG 可视化（第三梯队-14，对标 Argo Workflows DAG）----

// GetDAG 构建任务依赖 DAG 图（节点 = 任务，边 = depends_on 关系）
func (l *TaskLogic) GetDAG(rootID string) (*types.DAGResp, error) {
	// 查根任务
	root, err := l.svcCtx.Store.Get(l.ctx, rootID)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, root.Submitter, "task "+rootID); err != nil {
		return nil, err
	}
	// 分页拉取全部任务（每页 200，直到不足一页或达到 10000 条上限），一次建图，
	// 避免 BFS 每层都全表 List（O(V×N) 且旧 limit 归一化会截断到 50 条导致漏边）。
	const pageSize = util.MaxListLimit
	const maxTasks = 10000
	all := make([]*model.Task, 0, pageSize)
	for offset := 0; offset < maxTasks; offset += pageSize {
		rows, err := l.svcCtx.Store.List(l.ctx, "", pageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < pageSize {
			break
		}
	}
	children := make(map[string][]string, len(all))
	phaseByID := make(map[string]model.Phase, len(all))
	ownerByID := make(map[string]string, len(all))
	for _, t := range all {
		phaseByID[t.ID] = t.Phase
		ownerByID[t.ID] = t.Submitter
		for _, dep := range t.DependsOn {
			children[dep] = append(children[dep], t.ID)
		}
	}
	// BFS 遍历所有下游任务
	visited := map[string]bool{rootID: true}
	queue := []string{rootID}
	var nodes []types.DAGNode
	var edges []types.DAGEdge
	nodes = append(nodes, types.DAGNode{ID: rootID, Phase: string(root.Phase)})

	for len(queue) > 0 {
		curID := queue[0]
		queue = queue[1:]
		for _, childID := range children[curID] {
			if visited[childID] {
				continue
			}
			if !actorCanAccessOwner(l.ctx, ownerByID[childID]) {
				continue // 不向非管理员暴露其他用户的下游任务
			}
			visited[childID] = true
			queue = append(queue, childID)
			nodes = append(nodes, types.DAGNode{ID: childID, Phase: string(phaseByID[childID])})
			edges = append(edges, types.DAGEdge{From: curID, To: childID})
		}
	}
	return &types.DAGResp{Nodes: nodes, Edges: edges}, nil
}

// ---- 多集群（第三梯队-11，对标 K8s Federation）----

// CreateCluster 注册集群
func (l *TaskLogic) CreateCluster(req *types.ClusterReq) (*types.ClusterResp, error) {
	if req.ID == "" || req.Name == "" || req.Namespace == "" {
		return nil, fmt.Errorf("%w: id, name and namespace are required", ErrInvalidArgument)
	}
	if err := l.svcCtx.Store.CreateCluster(l.ctx, req.ID, req.Name, req.Namespace, req.Endpoint, req.Enabled); err != nil {
		return nil, err
	}
	r, err := l.svcCtx.Store.GetCluster(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	return &types.ClusterResp{
		ID: r.ID, Name: r.Name, Namespace: r.Namespace, Endpoint: r.Endpoint,
		Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}, nil
}

// ListClusters 列出所有集群
func (l *TaskLogic) ListClusters() ([]*types.ClusterResp, error) {
	clusters, err := l.svcCtx.Store.ListClusters(l.ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*types.ClusterResp, 0, len(clusters))
	for _, r := range clusters {
		if r == nil {
			continue
		}
		out = append(out, &types.ClusterResp{
			ID: r.ID, Name: r.Name, Namespace: r.Namespace, Endpoint: r.Endpoint,
			Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

// DeleteCluster 删除集群
func (l *TaskLogic) DeleteCluster(id string) error {
	return l.svcCtx.Store.DeleteCluster(l.ctx, id)
}

// StreamProgress 实时进度流：基于真实任务状态轮询推送结构化 SSE 事件。
// 不再伪造 loss/epoch/progress 曲线——仅推送数据库中的真实 phase/attempt/message，
// 任务进入终态后发送 complete 并结束；客户端断开（ctx 取消）立即停止轮询。
func (l *TaskLogic) StreamProgress(id string, emit func(types.ProgressEvent) error) error {
	task, err := l.GetTask(id)
	if err != nil {
		return err
	}
	emitStatus := func(t *types.TaskResp) error {
		return emit(types.ProgressEvent{
			Type: "status",
			Data: map[string]any{
				"taskId":  id,
				"phase":   t.Phase,
				"attempt": int(t.Attempt),
				"message": t.Message,
			},
		})
	}
	if err := emitStatus(task); err != nil {
		return err
	}
	if isTerminalPhase(task.Phase) {
		return emit(types.ProgressEvent{Type: "complete", Data: map[string]any{"taskId": id, "phase": task.Phase}})
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return nil
		case <-ticker.C:
			latest, err := l.GetTask(id)
			if err != nil {
				return err
			}
			if latest.Phase != task.Phase || latest.Attempt != task.Attempt || latest.Message != task.Message {
				if err := emitStatus(latest); err != nil {
					return err
				}
				task = latest
			}
			if isTerminalPhase(latest.Phase) {
				return emit(types.ProgressEvent{Type: "complete", Data: map[string]any{"taskId": id, "phase": latest.Phase}})
			}
		}
	}
}

// isTerminalPhase 判断任务响应 phase 是否终态
func isTerminalPhase(phase string) bool {
	switch model.Phase(phase) {
	case model.PhaseSucceeded, model.PhaseFailed, model.PhaseCancelled, model.PhaseTimedOut:
		return true
	}
	return false
}

// convertTask 把领域模型转成响应 DTO（model → types，json tag 完全一致所以直接字段映射）
var taskEnvKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var taskResourceAllowlist = map[string]struct{}{
	"cpu":            {},
	"memory":         {},
	"nvidia.com/gpu": {},
}

// normalizeTaskIdentity 校验并规范化任务名称与容器工作目录（Submit 与 Cron TaskSpec 共用）。
func normalizeTaskIdentity(name, workingDir string) (string, string, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 120 {
		return "", "", fmt.Errorf("%w: name must be <= 120 characters", ErrInvalidArgument)
	}
	workingDir = strings.TrimSpace(workingDir)
	if workingDir != "" {
		if len(workingDir) > 256 || !strings.HasPrefix(workingDir, "/") || strings.ContainsRune(workingDir, 0) {
			return "", "", fmt.Errorf("%w: workingDir must be an absolute container path (e.g. /app) and <= 256 characters", ErrInvalidArgument)
		}
	}
	return name, workingDir, nil
}

// normalizeTaskSpecRuntime 对 Cron 到点创建的任务 spec 应用与 Submit 相同的运行参数校验与规范化。
func normalizeTaskSpecRuntime(spec *types.TaskSpec) error {
	name, workingDir, err := normalizeTaskIdentity(spec.Name, spec.WorkingDir)
	if err != nil {
		return err
	}
	env, err := normalizeTaskEnv(spec.Env)
	if err != nil {
		return err
	}
	spec.Name, spec.WorkingDir, spec.Env = name, workingDir, env
	spec.Entrypoint = normalizeTaskArgv(spec.Entrypoint)
	spec.Command = normalizeTaskArgv(spec.Command)
	return nil
}

// normalizeTaskEnv 校验并规范化通用任务环境变量：键名必须是合法变量名，限制数量与总大小，
// 防止通过巨型环境变量写爆 PodSpec；值保持原样，不做 shell 展开。
func normalizeTaskEnv(env map[string]string) (map[string]string, error) {
	if len(env) == 0 {
		return nil, nil
	}
	if len(env) > 64 {
		return nil, fmt.Errorf("%w: env supports at most 64 variables", ErrInvalidArgument)
	}
	out := make(map[string]string, len(env))
	totalBytes := 0
	for rawKey, value := range env {
		key := strings.TrimSpace(rawKey)
		if !taskEnvKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("%w: invalid environment variable name %q (must start with letter/underscore and contain only letters, digits, underscores)", ErrInvalidArgument, rawKey)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("%w: environment variable %s contains NUL byte", ErrInvalidArgument, key)
		}
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("%w: duplicate environment variable %s", ErrInvalidArgument, key)
		}
		totalBytes += len(key) + len(value)
		if totalBytes > 32*1024 {
			return nil, fmt.Errorf("%w: environment variables exceed 32KiB", ErrInvalidArgument)
		}
		out[key] = value
	}
	return out, nil
}

// normalizeTaskArgv 去掉入口命令/参数中的空白 token，保留用户原始顺序。
func normalizeTaskArgv(argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := make([]string, 0, len(argv))
	for _, item := range argv {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeTaskResources 校验通用任务资源声明，只允许 cpu / memory / nvidia.com/gpu，
// 拒绝非法或非正数规格（避免 K8s Job 下发时 MustParse panic 或 scheduling 异常）。
func normalizeTaskResources(resources map[string]string) (map[string]string, error) {
	if len(resources) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(resources))
	for rawKey, rawVal := range resources {
		key := strings.TrimSpace(rawKey)
		val := strings.TrimSpace(rawVal)
		if _, ok := taskResourceAllowlist[key]; !ok {
			return nil, fmt.Errorf("%w: unsupported resource %q (supported: cpu, memory, nvidia.com/gpu)", ErrInvalidArgument, rawKey)
		}
		q, err := resource.ParseQuantity(val)
		if err != nil || q.Sign() <= 0 {
			return nil, fmt.Errorf("%w: invalid resource %s=%q", ErrInvalidArgument, key, rawVal)
		}
		if key == "nvidia.com/gpu" && q.MilliValue()%1000 != 0 {
			return nil, fmt.Errorf("%w: nvidia.com/gpu must be a positive integer", ErrInvalidArgument)
		}
		out[key] = val
	}
	return out, nil
}

// taskGPURequest 返回资源规格中的 GPU 卡数（未申请或解析失败返回 0）。
func taskGPURequest(resources map[string]string) int {
	raw := strings.TrimSpace(resources["nvidia.com/gpu"])
	if raw == "" {
		return 0
	}
	q, err := resource.ParseQuantity(raw)
	if err != nil || q.Sign() <= 0 {
		return 0
	}
	return int(q.Value())
}

func convertTask(t *model.Task) *types.TaskResp {
	if t == nil {
		return nil
	}
	return &types.TaskResp{
		ID: t.ID, Name: t.Name, UID: t.UID, JobName: t.JobName, QueueID: t.QueueID, Phase: string(t.Phase),
		Attempt: t.Attempt, Message: t.Message, Priority: t.Priority,
		DependsOn: t.DependsOn, Image: t.Image, Entrypoint: t.Entrypoint, Command: t.Command,
		WorkingDir: t.WorkingDir, Env: t.Env,
		TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
		ConcurrencyGroup: t.ConcurrencyGroup, Spot: t.Spot,
		CallbackURL: t.CallbackURL, Labels: t.Labels, GangSize: t.GangSize,
		Resources:       t.Resources,
		CancelRequested: t.CancelRequested,
		Submitter:       t.Submitter, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}
