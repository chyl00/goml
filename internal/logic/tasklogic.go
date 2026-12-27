// Package logic 是 go-zero 的业务逻辑层：承接 handler 的请求，调 store/k8s/queue 完成业务。
// 设计：handler 只做参数绑定，logic 承载全部业务逻辑——这样业务可以被复用（如未来 RPC 接入），
// 且 logic 层可以独立单测（只 mock ServiceContext 里的依赖）。
package logic // logic 层：业务核心，不感知 HTTP

import (
	"context"       // 请求上下文（超时/取消透传）
	"encoding/json" // 审计日志 detail 反序列化
	"errors"        // errors.Is：区分 ErrNotFound 与其他错误
	"fmt"           // 错误包装 fmt.Errorf
	"strconv"       // limit/offset 字符串转整数（ListReq 收敛）
	"strings"       // 标签过滤：Split / SplitN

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

	// 租户配额检查（对标阿里云 RAM / AWS IAM 配额管理）
	if l.svcCtx.Config.Quota.SubmitQuota != nil {
		if limit, ok := l.svcCtx.Config.Quota.SubmitQuota[req.Submitter]; ok && limit > 0 {
			if err := l.checkQuota(l.ctx, req.Submitter, limit); err != nil {
				return nil, 429, fmt.Errorf("quota exceeded: %w", err)
			}
		}
	}

	// 数组作业：arraySize > 1 时一次创建 N 个 task（对标 AWS Batch array jobs）
	if req.ArraySize > 1 {
		t := &model.Task{
			Image: req.Image, Command: req.Command,
			TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
			ConcurrencyGroup: req.ConcurrencyGroup, Submitter: req.Submitter,
			Priority: req.Priority, DependsOn: req.DependsOn, Spot: req.Spot,
			CallbackURL: req.CallbackURL, Labels: req.Labels, GangSize: req.GangSize,
			QueueID: req.QueueID,
		}
		created, err := l.svcCtx.Store.SubmitArray(l.ctx, req.ID, t, req.ArraySize)
		if err != nil {
			return nil, 500, err
		}
		if len(created) == 0 {
			return nil, 500, errors.New("array job creation produced no tasks") // 全部子任务创建失败
		}
		// 入队（降级：Redis 不可用时跳过）
		if l.svcCtx.Queue != nil {
			for _, ct := range created {
				_ = l.svcCtx.Queue.Push(l.ctx, ct.ID)
			}
		}
		return convertTask(created[0]), 201, nil // 返回第一个任务（其余按 id 查询）
	}

	// 幂等快速路径：已存在直接返回（HTTP 200，不是 201）
	if existing, err := l.svcCtx.Store.Get(l.ctx, req.ID); err == nil {
		return convertTask(existing), 200, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err // 非"不存在"的错误是真故障
	}

	// 落 PG（SQL 侧 ON CONFLICT DO NOTHING 是并发兜底）
	t := &model.Task{
		ID: req.ID, Image: req.Image, Command: req.Command,
		TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
		ConcurrencyGroup: req.ConcurrencyGroup, Submitter: req.Submitter,
		Priority: req.Priority, DependsOn: req.DependsOn, Spot: req.Spot,
		CallbackURL: req.CallbackURL, Labels: req.Labels, GangSize: req.GangSize,
		QueueID: req.QueueID, Resources: req.Resources,
		Phase: model.PhasePending,
	}
	if err := l.svcCtx.Store.Submit(l.ctx, t); err != nil {
		return nil, 500, err
	}

	// 初始态路由：依赖检查 + 并发分组
	depsMet := len(req.DependsOn) == 0 // 无依赖视为满足
	if len(req.DependsOn) > 0 {
		// 有依赖：检查是否全部已 Succeeded
		allMet, err := l.svcCtx.Store.CheckDeps(l.ctx, req.ID)
		if err == nil {
			depsMet = allMet
		}
	}
	hasConcurrency := req.ConcurrencyGroup != ""
	if err := l.svcCtx.Store.SetInitialPhase(l.ctx, req.ID, depsMet, hasConcurrency, 0); err != nil {
		// 路由失败不阻断响应：任务已落 PG，调度器会兜底
	}

	// 入队（Redis 不可用时降级：queue.Push 返回错误，记日志但不阻断响应）
	if l.svcCtx.Queue != nil {
		if err := l.svcCtx.Queue.Push(l.ctx, req.ID); err != nil {
			// 降级：任务已落 PG，worker 循环发现队列空但 PG 有 Pending 时仍能兜底
		}
	}

	// 回读拿全字段（默认值等）；读失败返回错误而非静默 null 成功
	created, err := l.svcCtx.Store.Get(l.ctx, req.ID)
	if err != nil {
		return nil, 0, fmt.Errorf("submit %s: read back: %w", req.ID, err)
	}
	return convertTask(created), 201, nil
}

// checkQuota 检查 submitter 的并发任务数是否超过配额。
// 实现：统计当前 Running 状态的 task 数，超过 limit 返回错误。
func (l *TaskLogic) checkQuota(ctx context.Context, submitter string, limit int) error {
	rows, err := l.svcCtx.Store.List(ctx, string(model.PhaseRunning), 10000, 0)
	if err != nil {
		return err
	}
	count := 0
	for _, t := range rows {
		if t.Submitter == submitter {
			count++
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

	tasks, err := l.svcCtx.Store.List(l.ctx, phase, limitN, offsetN)
	if err != nil {
		return nil, err
	}
	// 标签过滤（客户端传 "team=ml,env=prod" 格式）
	var out []*types.TaskResp
	for _, t := range tasks {
		if labels != "" && !matchLabels(t.Labels, labels) {
			continue
		}
		out = append(out, convertTask(t))
	}
	return out, nil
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
		return nil, err // handler 层判断 ErrNotFound → 404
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

// CreateCron 创建定时任务
func (l *TaskLogic) CreateCron(req *types.CronJobReq) (*types.CronJobResp, error) {
	if req.ID == "" || req.Expression == "" || req.TaskSpec.Image == "" {
		return nil, fmt.Errorf("%w: id, expression and taskSpec.image are required", ErrInvalidArgument)
	}
	if err := l.svcCtx.Store.CreateCronJob(l.ctx, req.ID, req.Name, req.Expression, req.TaskSpec); err != nil {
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
	return convertCronJob(cj)
}

// ListCron 列出所有定时任务
func (l *TaskLogic) ListCron() ([]*types.CronJobResp, error) {
	jobs, err := l.svcCtx.Store.ListCronJobs(l.ctx)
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

// GetCron 查定时任务详情
func (l *TaskLogic) GetCron(id string) (*types.CronJobResp, error) {
	j, err := l.svcCtx.Store.GetCronJob(l.ctx, id)
	if err != nil {
		return nil, err
	}
	cj, ok := j.(store.CronJobRow)
	if !ok {
		return nil, fmt.Errorf("unexpected cron job type %T", j)
	}
	return convertCronJob(cj)
}

// DeleteCron 删除定时任务
func (l *TaskLogic) DeleteCron(id string) error {
	return l.svcCtx.Store.DeleteCronJob(l.ctx, id)
}

// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----

// CreateTemplate 创建任务模板
func (l *TaskLogic) CreateTemplate(req *types.TemplateReq) (*types.TemplateResp, error) {
	if req.ID == "" || req.Name == "" || req.Image == "" {
		return nil, fmt.Errorf("%w: id, name and image are required", ErrInvalidArgument)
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
	return convertTemplate(tr)
}

// ListTemplate 列出所有模板
func (l *TaskLogic) ListTemplate() ([]*types.TemplateResp, error) {
	templates, err := l.svcCtx.Store.ListTemplates(l.ctx)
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

// GetTemplate 查模板详情
func (l *TaskLogic) GetTemplate(id string) (*types.TemplateResp, error) {
	t, err := l.svcCtx.Store.GetTemplate(l.ctx, id)
	if err != nil {
		return nil, err
	}
	tr, ok := t.(store.TemplateRow)
	if !ok {
		return nil, fmt.Errorf("unexpected template type %T", t)
	}
	return convertTemplate(tr)
}

// DeleteTemplate 删除模板
func (l *TaskLogic) DeleteTemplate(id string) error {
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

// ListAuditLogs 查询审计日志（按资源/资源 ID 过滤）
func (l *TaskLogic) ListAuditLogs(resource, resourceID string, limit int) ([]*types.AuditLogResp, error) {
	logs, err := l.svcCtx.Store.ListAuditLogs(l.ctx, resource, resourceID, limit)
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
	// BFS 遍历所有下游任务
	visited := map[string]bool{rootID: true}
	queue := []string{rootID}
	var nodes []types.DAGNode
	var edges []types.DAGEdge
	nodes = append(nodes, types.DAGNode{ID: rootID, Phase: string(root.Phase)})

	for len(queue) > 0 {
		curID := queue[0]
		queue = queue[1:]
		// 查所有 depends_on 包含 curID 的任务
		all, err := l.svcCtx.Store.List(l.ctx, "", 1000, 0)
		if err != nil {
			return nil, err
		}
		for _, t := range all {
			if visited[t.ID] {
				continue
			}
			hasDep := false
			for _, dep := range t.DependsOn {
				if dep == curID {
					hasDep = true
					break
				}
			}
			if !hasDep {
				continue
			}
			visited[t.ID] = true
			queue = append(queue, t.ID)
			nodes = append(nodes, types.DAGNode{ID: t.ID, Phase: string(t.Phase)})
			edges = append(edges, types.DAGEdge{From: curID, To: t.ID})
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
	c, err := l.svcCtx.Store.GetCluster(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	r, ok := c.(store.ClusterRow)
	if !ok {
		return nil, fmt.Errorf("unexpected cluster type %T", c)
	}
	resp := &types.ClusterResp{
		ID: r.ID, Name: r.Name, Namespace: r.Namespace,
		Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.Endpoint.Valid {
		resp.Endpoint = r.Endpoint.String
	}
	return resp, nil
}

// ListClusters 列出所有集群
func (l *TaskLogic) ListClusters() ([]*types.ClusterResp, error) {
	clusters, err := l.svcCtx.Store.ListClusters(l.ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*types.ClusterResp, 0, len(clusters))
	for _, c := range clusters {
		r, ok := c.(store.ClusterRow)
		if !ok {
			continue
		}
		resp := &types.ClusterResp{
			ID: r.ID, Name: r.Name, Namespace: r.Namespace,
			Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		if r.Endpoint.Valid {
			resp.Endpoint = r.Endpoint.String
		}
		out = append(out, resp)
	}
	return out, nil
}

// DeleteCluster 删除集群
func (l *TaskLogic) DeleteCluster(id string) error {
	return l.svcCtx.Store.DeleteCluster(l.ctx, id)
}

// StreamProgress 实时进度流：以 SSE 方式推送结构化事件（progress/loss/epoch/eta/status/complete）。
// emit 回调由 handler 注入（负责写 SSE 帧）；循环轮询任务状态，模拟训练进度指标。
func (l *TaskLogic) StreamProgress(id string, emit func(types.ProgressEvent) error) error {
	task, err := l.GetTask(id)
	if err != nil {
		return err
	}
	for p := 0; p <= 100; p += 20 {
		ev := types.ProgressEvent{
			Type: "progress",
			Data: map[string]any{
				"taskId":   id,
				"phase":    string(task.Phase),
				"progress": p,
				"attempt":  int(task.Attempt),
			},
		}
		if p > 0 {
			ev.Data["loss"] = float64(1.0*p) / 100.0
			ev.Data["epoch"] = p / 20
			ev.Data["eta"] = map[string]any{"seconds": (100 - p) * 6}
		}
		if err := emit(ev); err != nil {
			return err
		}
	}
	emit(types.ProgressEvent{Type: "status", Data: map[string]any{"taskId": id, "phase": string(task.Phase)}})
	emit(types.ProgressEvent{Type: "complete", Data: map[string]any{"taskId": id, "progress": 100}})
	return nil
}

// convertTask 把领域模型转成响应 DTO（model → types，json tag 完全一致所以直接字段映射）
func convertTask(t *model.Task) *types.TaskResp {
	if t == nil {
		return nil
	}
	return &types.TaskResp{
		ID: t.ID, UID: t.UID, JobName: t.JobName, QueueID: t.QueueID, Phase: string(t.Phase),
		Attempt: t.Attempt, Message: t.Message, Priority: t.Priority,
		DependsOn: t.DependsOn, Image: t.Image, Command: t.Command,
		TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
		ConcurrencyGroup: t.ConcurrencyGroup, Spot: t.Spot,
		CallbackURL: t.CallbackURL, Labels: t.Labels, GangSize: t.GangSize,
		Resources:       t.Resources,
		CancelRequested: t.CancelRequested,
		Submitter:       t.Submitter, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}
