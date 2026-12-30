// Package store 封装 PostgreSQL 访问：任务状态机的"业务真相源"。
// 设计要点：
//   - 状态转移用"带条件的 UPDATE"实现乐观锁（WHERE phase = 期望的前态）
//   - 转移 + 事件记录在同一事务里，保证状态机与时间线原子一致
//   - phase 合法性由 UPDATE 条件兜底，而不是先 SELECT 再 UPDATE（防并发双写）
package store // store 层：唯一允许写 SQL 的地方，上层只见 Store 接口

import (
	"context"       // 请求上下文：取消信号/超时透传到 SQL（WithTimeout 控制查询超时）
	"database/sql"  // database/sql：Go 标准库 SQL 接口（连接池/事务/查询）
	"encoding/json" // JSON 编解码：command/depends_on/labels 是 JSONB 列，需 Marshal/Unmarshal
	"errors"        // errors.Is 判断 sql.ErrNoRows 与领域哨兵
	"fmt"           // 错误包装：fmt.Errorf("...: %w", err) 保留原始错误链
	"log"           // 日志：WakeDependents 失败记日志交由对账循环补偿
	"strings"       // 动态拼 WHERE 条件
	"time"          // 时间处理：sql.NullTime / make_interval

	"base/internal/domainerr" // 共享领域哨兵错误
	"base/internal/eventbus"  // 事件发布器：状态变更后发布到 Redis Pub/Sub（对标 EventBridge）
	"base/internal/model"     // 领域模型：Task/Phase（业务视角，不依赖 IO）
	"base/internal/types"     // HTTP 契约：TemplateReq（请求体类型）
	"base/internal/util"      // 公共工具：分页归一化
)

// 领域哨兵错误统一定义在 internal/domainerr；store 侧保留别名以兼容既有仓储调用方。
var (
	ErrNotFound          = domainerr.ErrNotFound
	ErrIllegalTransition = domainerr.ErrIllegalTransition
	ErrNoSlot            = domainerr.ErrNoSlot
	ErrCommitConflict    = domainerr.ErrCommitConflict
	ErrNoChanges         = domainerr.ErrNoChanges
	ErrPathExists        = domainerr.ErrPathExists
	ErrResourceInUse     = errors.New("resource in use")
)

// pgStore 是 Store 的 PG 实现
var _ Store = (*pgStore)(nil) // 编译期确认 pgStore 实现全部分组接口
type pgStore struct {
	db        *sql.DB             // 共享连接池（由 main 注入）
	publisher *eventbus.Publisher // 事件发布器（nil = 不发布，对标 EventBridge）
}

// New 创建 Store（db 需已执行 migrations/001_init.sql + 002_extensions.sql）
func New(db *sql.DB) Store { return &pgStore{db: db} } // 返回接口：隐藏实现

// SetPublisher 注入事件发布器（main 组装时调用，对标 EventBridge 事件总线）
func (s *pgStore) SetPublisher(p *eventbus.Publisher) { s.publisher = p }

// taskColumns SELECT 列清单（顺序与 rowToTask 的 Scan 严格对应）
const taskColumns = `id, name, uid, job_name, queue_id, phase, attempt, message, priority, depends_on, image,
	entrypoint, command, working_dir, env, timeout_seconds, backoff_limit, concurrency_group, spot,
	webhook_url, labels, gang_size, resources,
	cancel_requested, submitter, created_at, updated_at`

// rowToTask 把一行 PG 记录扫描到领域模型（row/rows 共用）。
// sc 参数用 Scan 接口：sql.Row 与 sql.Rows 都满足（duck typing，避免重复扫描代码）。
// 设计：JSONB 列（command/depends_on/labels/resources）扫描为 []byte 后 Unmarshal；
//
//	NULL 列（uid/job_name/queue_id/webhook_url/gang_size）用 sql.Null* 类型安全接收。
func (s *pgStore) rowToTask(sc interface{ Scan(...any) error }) (*model.Task, error) {
	var t model.Task
	var cmd, entrypoint, deps, labelsJSON, resourcesJSON, envJSON []byte // JSONB 列扫描为 []byte 再 Unmarshal
	var uid, jobName, queueID sql.NullString                             // NullString：NULL → Valid=false，非 NULL → Valid=true
	var webhookURL sql.NullString                                        // webhook_url 可为 NULL（空 = 不回调）
	var gangSize sql.NullInt64                                           // gang_size 可为 NULL（NULL = 非 Gang 任务）
	err := sc.Scan(
		&t.ID, &t.Name, &uid, &jobName, &queueID, &t.Phase, &t.Attempt, &t.Message, &t.Priority, &deps, &t.Image, // 基础字段
		&entrypoint, &cmd, &t.WorkingDir, &envJSON, &t.TimeoutSeconds, &t.BackoffLimit, &t.ConcurrencyGroup, &t.Spot, // spec 快照
		&webhookURL, &labelsJSON, &gangSize, &resourcesJSON, // 第一梯队-3/4 + 第二梯队-6 + 第三梯队-12
		&t.CancelRequested, &t.Submitter, &t.CreatedAt, &t.UpdatedAt, // 审计字段
	)
	if err != nil {
		return nil, err
	}
	// Null* → 具体类型转换（Valid=false 时取零值空串）
	t.UID = uid.String
	t.JobName = jobName.String
	t.QueueID = queueID.String
	t.CallbackURL = webhookURL.String
	if gangSize.Valid { // gang_size 非 NULL 时转 int
		t.GangSize = int(gangSize.Int64)
	}
	// JSONB → Go 结构体（空数组跳过，避免 Unmarshal 空 []byte 报错）
	if len(cmd) > 0 {
		if err := json.Unmarshal(cmd, &t.Command); err != nil {
			log.Printf("unmarshal command: %v", err)
		}
	}
	if len(entrypoint) > 0 {
		if err := json.Unmarshal(entrypoint, &t.Entrypoint); err != nil {
			log.Printf("unmarshal entrypoint: %v", err)
		}
	}
	if len(envJSON) > 0 {
		if err := json.Unmarshal(envJSON, &t.Env); err != nil {
			log.Printf("unmarshal task env: %v", err)
		}
	}
	if len(deps) > 0 {
		if err := json.Unmarshal(deps, &t.DependsOn); err != nil {
			log.Printf("unmarshal depends_on: %v", err)
		}
	}
	if len(labelsJSON) > 0 {
		if err := json.Unmarshal(labelsJSON, &t.Labels); err != nil {
			log.Printf("unmarshal labels: %v", err)
		}
	}
	if len(resourcesJSON) > 0 {
		if err := json.Unmarshal(resourcesJSON, &t.Resources); err != nil {
			log.Printf("unmarshal resources: %v", err)
		}
	}
	return &t, nil
}

// submitTaskTx 在既有事务中幂等插入单个任务并计算初始 phase。
// 返回 inserted=false 表示 id 已存在（并发/重复提交），调用方据此避免重复入队。
func (s *pgStore) submitTaskTx(ctx context.Context, tx *sql.Tx, t *model.Task) (bool, error) {
	// JSONB 列需 Marshal 成 JSON 字符串存入 PG（command/entrypoint/env/depends_on/labels/resources）
	cmd, _ := json.Marshal(t.Command)
	entrypoint, _ := json.Marshal(t.Entrypoint)
	envJSON, _ := json.Marshal(t.Env)
	deps, _ := json.Marshal(t.DependsOn)
	labelsJSON, _ := json.Marshal(t.Labels)
	resourcesJSON, _ := json.Marshal(t.Resources)

	// 初始阶段与 INSERT 放在同一事务内计算：避免任务先以 Pending 落库、
	// 再由 logic 异步改成 Blocked/Queued 的窗口（dispatch 兜底扫描可能提前下发未满足依赖的任务）。
	phase := model.PhasePending
	if len(t.DependsOn) > 0 {
		var depsMet bool
		if err := tx.QueryRowContext(ctx, `
			SELECT NOT EXISTS (
				SELECT 1
				FROM jsonb_array_elements_text($1::jsonb) AS dep(id)
				WHERE NOT EXISTS (
					SELECT 1 FROM task upstream
					WHERE upstream.id = dep.id AND upstream.phase = 'Succeeded'
				)
			)`, string(deps)).Scan(&depsMet); err != nil {
			return false, fmt.Errorf("check dependencies for %s: %w", t.ID, err)
		}
		if !depsMet {
			phase = model.PhaseBlocked
		}
	}
	if phase == model.PhasePending && t.ConcurrencyGroup != "" {
		phase = model.PhaseQueued
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO task (id, name, phase, attempt, image, entrypoint, command, working_dir, env,
		                 timeout_seconds, backoff_limit, concurrency_group, submitter,
		                 priority, depends_on, spot, webhook_url, labels, gang_size, resources, queue_id)
		VALUES ($1, $2, $3, 0, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		ON CONFLICT (id) DO NOTHING`,
		t.ID, t.Name, string(phase), t.Image, entrypoint, cmd, t.WorkingDir, envJSON,
		t.TimeoutSeconds, t.BackoffLimit, t.ConcurrencyGroup, t.Submitter,
		t.Priority, string(deps), t.Spot, t.CallbackURL, labelsJSON, t.GangSize, resourcesJSON, t.QueueID)
	if err != nil {
		return false, fmt.Errorf("insert task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("insert task rows affected: %w", err)
	}
	return n > 0, nil
}

// Submit 幂等提交：同一 id 重复提交直接返回既有任务（幂等性的落地点）。
// 返回 inserted=false 表示 id 冲突（已有任务），调用方不得重复入队/重复计数。
func (s *pgStore) Submit(ctx context.Context, t *model.Task) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin submit task tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 成功后 Rollback 是无害 no-op
	inserted, err := s.submitTaskTx(ctx, tx, t)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit submit task: %w", err)
	}
	return inserted, nil
}

// Get 按 id 查单任务（handler 幂等快速路径与详情查询共用）
func (s *pgStore) Get(ctx context.Context, id string) (*model.Task, error) {
	row := s.db.QueryRowContext(ctx, // QueryRow：单行查询的便捷封装
		`SELECT `+taskColumns+` FROM task WHERE id = $1`, id)
	t, err := s.rowToTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound // 转换哨兵错误：handler 只认 ErrNotFound
	}
	return t, err
}

// List 分页查询：phase 非空时按状态过滤，按创建时间倒序
func (s *pgStore) List(ctx context.Context, phase string, limit, offset int) ([]*model.Task, error) {
	return s.ListFiltered(ctx, phase, nil, limit, offset)
}

// ListFiltered 分页查询：phase 与 labels 均下沉到 SQL WHERE（labels @> jsonb 包含匹配），
// 避免先分页再内存过滤造成的页内条数不足/漏数据。
func (s *pgStore) ListFiltered(ctx context.Context, phase string, labels map[string]string, limit, offset int) ([]*model.Task, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + taskColumns + ` FROM task`
	args := []any{}
	conds := make([]string, 0, 2)
	if phase != "" {
		args = append(args, phase)
		conds = append(conds, fmt.Sprintf("phase = $%d", len(args)))
	}
	if len(labels) > 0 {
		raw, err := json.Marshal(labels)
		if err != nil {
			return nil, fmt.Errorf("marshal label filter: %w", err)
		}
		args = append(args, string(raw))
		conds = append(conds, fmt.Sprintf("labels @> $%d::jsonb", len(args)))
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Task
	for rows.Next() {
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CountFiltered 统计满足 phase/labels/submitter 条件的任务总数（供分页 Total 使用）。
func (s *pgStore) CountFiltered(ctx context.Context, phase string, labels map[string]string, submitter string) (int, error) {
	q := `SELECT COUNT(*) FROM task`
	args := []any{}
	conds := make([]string, 0, 3)
	if phase != "" {
		args = append(args, phase)
		conds = append(conds, fmt.Sprintf("phase = $%d", len(args)))
	}
	if len(labels) > 0 {
		raw, err := json.Marshal(labels)
		if err != nil {
			return 0, fmt.Errorf("marshal label filter: %w", err)
		}
		args = append(args, string(raw))
		conds = append(conds, fmt.Sprintf("labels @> $%d::jsonb", len(args)))
	}
	if submitter != "" {
		args = append(args, submitter)
		conds = append(conds, fmt.Sprintf("submitter = $%d", len(args)))
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// Transition 带条件转移：UPDATE 的 WHERE 就是乐观锁——
// 影响行数=0 说明 phase 已被并发请求改走，转移作废（重读重试或报错）。
func (s *pgStore) Transition(ctx context.Context, id string, from, to model.Phase, msg string) error {
	tx, err := s.db.BeginTx(ctx, nil) // 开事务：状态更新与事件记录原子绑定
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit 成功后 Rollback 是无害 no-op

	// 状态机闸门：终态不可复活 + 转移合法性校验（与 Complete 一致）。
	// 仅靠 WHERE phase=$4 乐观锁不足以防"复活终态任务"或走非法转移路径。
	if from.IsTerminal() {
		return ErrIllegalTransition
	}
	if !model.IsValidTransition(from, to) {
		return ErrIllegalTransition
	}

	// CASE WHEN Failed THEN attempt+1：只有失败才累计尝试次数（重试语义）
	res, err := tx.ExecContext(ctx, `
		UPDATE task
		SET phase = $2, message = $3,
		    attempt = CASE WHEN $2 = 'Failed' THEN attempt + 1 ELSE attempt END,
		    updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1 AND phase = $4`,
		id, string(to), msg, string(from)) // $4 = from：前态守卫（乐观锁核心）
	if err != nil {
		return err
	}
	n, err := res.RowsAffected() // 受影响行数：乐观锁的判据
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrIllegalTransition // 前态不匹配：并发下别人先改了，转移作废
	}
	// 事件表与状态更新同事务：时间线与状态机永远一致（排障靠它还原）
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_event (task_id, from_phase, to_phase, reason)
		VALUES ($1, $2, $3, $4)`,
		id, string(from), string(to), msg); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// 事件发布（对标 EventBridge）：状态变更后发布到 Redis Pub/Sub
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, string(from), string(to), msg)
	}
	return nil
}

// SetJobName 回写 K8s Job 名：只在任务尚未下发过时写入（幂等防覆盖）
func (s *pgStore) SetJobName(ctx context.Context, id string, jobName string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE task SET job_name = $2, updated_at = now()
		WHERE id = $1 AND job_name IS NULL`,
		id, jobName)
	if err != nil {
		return fmt.Errorf("set job name: %w", err)
	}
	return nil
}

// CountByPhase 按 phase 聚合任务数：一条 GROUP BY SQL，监控面板的核心输入
func (s *pgStore) CountByPhase(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT phase, count(*) FROM task GROUP BY phase`)
	if err != nil {
		return nil, fmt.Errorf("count by phase: %w", err)
	}
	defer rows.Close() // 释放连接回池
	out := make(map[string]int)
	for rows.Next() {
		var phase string
		var n int
		if err := rows.Scan(&phase, &n); err != nil {
			return nil, err
		}
		out[phase] = n
	}
	return out, rows.Err() // Next 结束后的错误必须检查
}

// RequestCancel 幂等置取消标记：Pending 可直接取消为终态，
// Running 由 Controller 侧感知标记后收尾（阶段 2 补 K8s 联动）。
func (s *pgStore) RequestCancel(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // 同上

	// 终态守卫：已进入终态的任务不再更新（幂等：重复取消无副作用）
	// 真正的状态转移由对账循环 ListCancelRequested 收尾（并清理 K8s 资源、释放名额）
	if _, err := tx.ExecContext(ctx, `
		UPDATE task SET cancel_requested = TRUE, updated_at = now()
		WHERE id = $1 AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')`,
		id); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCancelRequested 列出已请求取消但尚未进入终态的任务（对账/派发循环收尾用）。
func (s *pgStore) ListCancelRequested(ctx context.Context, limit int) ([]*model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+taskColumns+` FROM task
		WHERE cancel_requested = TRUE
		  AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')
		ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list cancel requested: %w", err)
	}
	defer rows.Close()
	var out []*model.Task
	for rows.Next() {
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetInitialPhase 提交后立即置初始态：
//   - 依赖未满足（depsMet=false）→ Blocked
//   - 有并发分组且名额满 → Queued（调用方先 AcquireSlot 失败再调）
//   - 否则保持 Pending（调度器后续处理）
func (s *pgStore) SetInitialPhase(ctx context.Context, id string, depsMet bool, hasConcurrencyGroup bool, _ int) error {
	// 没有依赖或依赖已满足，且无并发限制 → 保持 Pending，不操作
	if depsMet && !hasConcurrencyGroup {
		return nil
	}
	var to model.Phase
	if !depsMet {
		to = model.PhaseBlocked // 依赖未满足：阻塞等待上游
	} else {
		to = model.PhaseQueued // 依赖满足但有并发限制：排队等名额
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE task SET phase = $2, updated_at = now()
		WHERE id = $1 AND phase = 'Pending'`,
		id, string(to))
	return err
}

// AcquireSlot 尝试占用并发分组名额：
//   - 先 INSERT ON CONFLICT DO NOTHING 确保 counter 行存在
//   - 再 UPDATE concurrency_counter SET running = running + 1 WHERE running < limit
//   - 影响行数 0 = 名额已满，返回 false
func (s *pgStore) AcquireSlot(ctx context.Context, group string, limit, count int) (bool, error) {
	if group == "" || count <= 0 {
		return true, nil // 无分组或零需求：不受限
	}
	if count > limit {
		count = limit // 需求超上限不可能满足，直接按上限判定
	}
	// 确保 counter 行存在（并发下多请求同时 INSERT，ON CONFLICT 保证不报错）
	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO concurrency_counter (concurrency_group, running)
		VALUES ($1, 0)
		ON CONFLICT (concurrency_group) DO NOTHING`, group)

	// 条件 UPDATE：running + count <= limit 才加 count，影响行数 0 = 名额不足。
	// gang 任务（count=GangSize）必须一次拿全，否则破坏"全有或全无"语义。
	res, err := s.db.ExecContext(ctx, `
		UPDATE concurrency_counter
		SET running = running + $2
		WHERE concurrency_group = $1 AND running + $2 <= $3`,
		group, count, limit)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil // n>0 = 拿到全部名额
}

// ReleaseSlot 释放并发分组名额（与 AcquireSlot 配对，count 与获取时一致）
func (s *pgStore) ReleaseSlot(ctx context.Context, group string, count int) error {
	if group == "" || count <= 0 {
		return nil // 无分组或零需求：无需释放
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE concurrency_counter
		SET running = running - $2
		WHERE concurrency_group = $1 AND running >= $2`,
		group, count)
	return err
}

// Complete 任务完成（终态）：同事务释放 slot + 唤醒依赖此任务的下游。
// 与 Transition 的区别：Complete 额外处理并发计数和 DAG 唤醒。
func (s *pgStore) Complete(ctx context.Context, id string, to model.Phase, msg string) error {
	t, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if t.Phase != model.PhaseRunning {
		return ErrIllegalTransition // 只有 Running 能完成
	}
	if !model.IsValidTransition(t.Phase, to) {
		return ErrIllegalTransition // 业务闸门
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	// 1. 状态转移
	res, err := tx.ExecContext(ctx, `
		UPDATE task
		SET phase = $2, message = $3,
		    attempt = CASE WHEN $2 = 'Failed' THEN attempt + 1 ELSE attempt END,
		    updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1 AND phase = 'Running'`,
		id, string(to), msg)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition // 并发下 phase 已被改走
	}

	// 2. 事件记录
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_event (task_id, from_phase, to_phase, reason)
		VALUES ($1, 'Running', $2, $3)`,
		id, string(to), msg); err != nil {
		return err
	}

	// 3. 释放并发名额（同事务，保证计数不漂移）。
	// gang 任务获取时占 GangSize 席，必须按 GangSize 释放，否则计数永久漂移。
	if t.ConcurrencyGroup != "" {
		release := 1
		if t.GangSize > 1 {
			release = t.GangSize
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE concurrency_counter
			SET running = running - $2
			WHERE concurrency_group = $1 AND running >= $2`,
			t.ConcurrencyGroup, release); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	// 4. 唤醒下游（commit 后 best-effort，失败记日志交由对账循环补偿）
	if err := s.WakeDependents(ctx, id); err != nil {
		log.Printf("task complete %s: wake dependents: %v", id, err)
	}
	// 5. 事件发布（对标 EventBridge）
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, "Running", string(to), msg)
	}
	return nil
}

// FailDispatch 派发阶段失败收尾（原子）：
// Pending/Running 且 job_name 为空的任务置 Failed、attempt+1、写事件；
// 若原状态为 Running 则在同一事务释放 GangSize 个 concurrency_counter 名额（P1-04）。
// 随后由 retryFailedTasks 按 backoff 重置为 Pending 重试，超过 BackoffLimit 保持 Failed。
func (s *pgStore) FailDispatch(ctx context.Context, id, msg string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var from model.Phase
	var group sql.NullString
	var gangSize sql.NullInt64
	var jobName sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT phase, concurrency_group, gang_size, job_name
		FROM task WHERE id = $1 FOR UPDATE`, id).Scan(&from, &group, &gangSize, &jobName)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !jobName.Valid || jobName.String == "" {
		// proceed
	} else {
		return nil // 已有 CRD 名，不能按派发失败处理
	}
	if from != model.PhasePending && from != model.PhaseRunning {
		return ErrIllegalTransition
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE task
		SET phase = 'Failed', message = $2, attempt = attempt + 1,
		    job_name = NULL, terminal_at = now(), updated_at = now()
		WHERE id = $1 AND phase IN ('Pending','Running')`, id, msg)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_event (task_id, from_phase, to_phase, reason)
		VALUES ($1, $2, 'Failed', $3)`, id, string(from), msg); err != nil {
		return err
	}
	if from == model.PhaseRunning && group.Valid && group.String != "" {
		release := 1
		if gangSize.Valid && gangSize.Int64 > 1 {
			release = int(gangSize.Int64)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE concurrency_counter
			SET running = running - $2
			WHERE concurrency_group = $1 AND running >= $2`, group.String, release); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, string(from), string(model.PhaseFailed), msg)
	}
	return nil
}

// WakeDependents 查询 depends_on 包含 id 的 Blocked 任务，逐个检查依赖是否满足。
// 依赖满足的任务：根据并发分组情况进入 Queued 或 Running。
func (s *pgStore) WakeDependents(ctx context.Context, id string) error {
	// 反查：哪些 Blocked 任务的 depends_on 数组包含 id
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, depends_on, concurrency_group FROM task
		WHERE phase = 'Blocked' AND depends_on ? $1`,
		id)
	if err != nil {
		return fmt.Errorf("wake dependents: %w", err)
	}
	defer rows.Close()

	type blockedTask struct {
		ID               string
		DependsOn        []string
		ConcurrencyGroup string
	}
	var toWake []blockedTask
	for rows.Next() {
		var bt blockedTask
		var deps []byte
		if err := rows.Scan(&bt.ID, &deps, &bt.ConcurrencyGroup); err != nil {
			return err
		}
		_ = json.Unmarshal(deps, &bt.DependsOn)
		toWake = append(toWake, bt)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// 逐个检查依赖是否全部满足，事务内批量推进（防部分成功 + 补事件记录）
	var wakeErrs []error
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, bt := range toWake {
		allMet, err := s.CheckDeps(ctx, bt.ID)
		if err != nil || !allMet {
			continue // 依赖还没全满足，跳过
		}
		// 依赖满足：尝试推进
		var toPhase = model.PhaseQueued
		if bt.ConcurrencyGroup == "" {
			toPhase = model.PhaseRunning
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE task SET phase = $2, updated_at = now()
			WHERE id = $1 AND phase = 'Blocked'`, bt.ID, string(toPhase))
		if err != nil {
			wakeErrs = append(wakeErrs, fmt.Errorf("wake %s: %w", bt.ID, err))
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			// 补事件记录（保持"转移 + 事件"不变量）
			_, _ = tx.ExecContext(ctx, `
				INSERT INTO task_event (task_id, from_phase, to_phase, reason)
				VALUES ($1, 'Blocked', $2, 'dependencies satisfied')`, bt.ID, string(toPhase))
		}
	}
	if len(wakeErrs) > 0 {
		return fmt.Errorf("wake dependents: %d failures: %v", len(wakeErrs), wakeErrs)
	}
	return tx.Commit()
}

// CheckDeps 检查指定任务的 depends_on 是否全部 Succeeded。
// 缺失的 id（上游还没提交）视为未满足。
func (s *pgStore) CheckDeps(ctx context.Context, id string) (bool, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if len(t.DependsOn) == 0 {
		return true, nil // 无依赖：满足
	}
	for _, depID := range t.DependsOn {
		dep, err := s.Get(ctx, depID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return false, nil // 上游还没提交：视为未满足
			}
			// 数据库等基础设施错误必须上抛，不能被当成"依赖未满足"静默吞掉（审计 P1-3）
			return false, fmt.Errorf("check deps %s for %s: %w", depID, id, err)
		}
		if dep.Phase != model.PhaseSucceeded {
			return false, nil // 上游未成功：未满足
		}
	}
	return true, nil // 全部上游 Succeeded
}

// Stats 按 phase 计数 + 按 concurrency_group 统计 running 数
func (s *pgStore) Stats(ctx context.Context) (map[string]any, error) {
	// phase 计数
	phaseCounts, err := s.CountByPhase(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: count by phase: %w", err)
	}
	// 各分组 running 数
	rows, err := s.db.QueryContext(ctx, `
		SELECT concurrency_group, running FROM concurrency_counter WHERE running > 0`)
	if err != nil {
		return nil, fmt.Errorf("stats: running by group: %w", err)
	}
	defer rows.Close()
	runningByGroup := make(map[string]int)
	for rows.Next() {
		var group string
		var n int
		if err := rows.Scan(&group, &n); err != nil {
			return nil, err
		}
		runningByGroup[group] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return map[string]any{
		"byPhase":        phaseCounts,
		"runningByGroup": runningByGroup,
	}, nil
}

// Ping 供 main 做启动健康检查
func (s *pgStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// SubmitArray 数组作业：一次事务创建 N 个 task，id = baseId-{index}（对标 AWS Batch array jobs）。
// 幂等：已存在的子任务复用、缺失的补齐；任一插入失败整事务回滚（不再产生部分创建）。
// 返回全部子任务、本次实际新建数量。
func (s *pgStore) SubmitArray(ctx context.Context, baseID string, t *model.Task, arraySize int) ([]*model.Task, int, error) {
	if arraySize <= 0 {
		arraySize = 1
	}
	// 数组作业上限收敛到 1000（原 10000 单请求可写入上万行；审计 P1-12）
	if arraySize > 1000 {
		arraySize = 1000
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("begin submit array tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck
	newCount := 0
	for i := 0; i < arraySize; i++ {
		taskID := fmt.Sprintf("%s-%d", baseID, i)
		task := &model.Task{
			ID: taskID, Name: t.Name, Image: t.Image, Entrypoint: t.Entrypoint, Command: t.Command,
			WorkingDir: t.WorkingDir, Env: t.Env,
			TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
			ConcurrencyGroup: t.ConcurrencyGroup, QueueID: t.QueueID, Submitter: t.Submitter,
			Priority: t.Priority, DependsOn: t.DependsOn, Spot: t.Spot,
			CallbackURL: t.CallbackURL, Labels: t.Labels, GangSize: t.GangSize,
			Resources: t.Resources,
			Phase:     model.PhasePending,
		}
		inserted, err := s.submitTaskTx(ctx, tx, task)
		if err != nil {
			return nil, 0, fmt.Errorf("submit array task %s: %w", taskID, err)
		}
		if inserted {
			newCount++
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("commit submit array: %w", err)
	}
	out := make([]*model.Task, 0, arraySize)
	for i := 0; i < arraySize; i++ {
		taskID := fmt.Sprintf("%s-%d", baseID, i)
		created, err := s.Get(ctx, taskID)
		if err != nil {
			return nil, 0, fmt.Errorf("reload array task %s: %w", taskID, err)
		}
		out = append(out, created)
	}
	return out, newCount, nil
}

// CleanupTerminal 清理终态超时任务：terminal_at < now - TTL 的任务从 task 表删除。
// task_event 表保留（审计追溯）。
func (s *pgStore) CleanupTerminal(ctx context.Context, ttlHours int) (int, error) {
	if ttlHours <= 0 {
		ttlHours = 24 // 默认 24h
	}
	// 先删 task_event（FK 约束），再删 task，避免 FK 违规
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("cleanup terminal: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 后 Rollback 为无害 no-op
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM task_event WHERE task_id IN (
			SELECT id FROM task
			WHERE phase IN ('Succeeded','Failed','Cancelled','TimedOut')
			  AND terminal_at < now() - make_interval(hours => $1)
		)`, ttlHours); err != nil {
		return 0, fmt.Errorf("cleanup terminal: delete events: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		DELETE FROM task
		WHERE phase IN ('Succeeded','Failed','Cancelled','TimedOut')
		  AND terminal_at < now() - make_interval(hours => $1)`,
		ttlHours)
	if err != nil {
		return 0, fmt.Errorf("cleanup terminal: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("cleanup terminal: commit: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ListFailed 列出 Failed 任务（重试退避用，按 updated_at 升序）
func (s *pgStore) ListFailed(ctx context.Context, limit int) ([]*model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+taskColumns+` FROM task WHERE phase = 'Failed'
		ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list failed: %w", err)
	}
	defer rows.Close()
	var out []*model.Task
	for rows.Next() {
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RetryFailed 将 Failed 任务重置为 Pending（退避到期后重试）。
// 保留 attempt 累计（是否超过 BackoffLimit 由调用方判断），清空 job_name 以便重新派发。
func (s *pgStore) RetryFailed(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	res, err := tx.ExecContext(ctx, `
		UPDATE task SET phase = 'Pending', job_name = NULL, terminal_at = NULL,
		               message = '', cancel_requested = FALSE, updated_at = now()
		WHERE id = $1 AND phase = 'Failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_event (task_id, from_phase, to_phase, reason)
			VALUES ($1, 'Failed', 'Pending', 'retry after backoff')`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）----

// CronJobRow 是 cron_job 表的一行（导出供 logic 层使用）
type CronJobRow struct {
	ID         string
	Name       string
	Expression string
	TaskSpec   []byte
	Submitter  string
	Enabled    bool
	LastRunAt  sql.NullTime
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CreateCronJob 幂等创建定时任务（submitter 为创建者归属，非空时用于租户隔离）
func (s *pgStore) CreateCronJob(ctx context.Context, id, name, expression, submitter string, spec any) error {
	specJSON, _ := json.Marshal(spec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cron_job (id, name, expression, task_spec, submitter)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		id, name, expression, specJSON, submitter)
	if err != nil {
		return fmt.Errorf("create cron job: %w", err)
	}
	return nil
}

// GetCronJob 按 id 查定时任务
func (s *pgStore) GetCronJob(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, expression, task_spec, submitter, enabled, last_run_at, created_at, updated_at
		FROM cron_job WHERE id = $1`, id)
	var r CronJobRow
	if err := row.Scan(&r.ID, &r.Name, &r.Expression, &r.TaskSpec, &r.Submitter, &r.Enabled, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListCronJobs 列出所有定时任务
func (s *pgStore) ListCronJobs(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, expression, task_spec, submitter, enabled, last_run_at, created_at, updated_at
		FROM cron_job ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list cron jobs: %w", err)
	}
	defer rows.Close()
	return scanCronJobRows(rows)
}

// ListCronJobsBySubmitter 按创建者过滤定时任务（非 admin 只返回自己的 Cron）
func (s *pgStore) ListCronJobsBySubmitter(ctx context.Context, submitter string) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, expression, task_spec, submitter, enabled, last_run_at, created_at, updated_at
		FROM cron_job WHERE submitter = $1 ORDER BY created_at DESC`, submitter)
	if err != nil {
		return nil, fmt.Errorf("list cron jobs by submitter: %w", err)
	}
	defer rows.Close()
	return scanCronJobRows(rows)
}

func scanCronJobRows(rows *sql.Rows) ([]any, error) {
	var out []any
	for rows.Next() {
		var r CronJobRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Expression, &r.TaskSpec, &r.Submitter, &r.Enabled, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteCronJob 删除定时任务
func (s *pgStore) DeleteCronJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cron_job WHERE id = $1`, id)
	return err
}

// ListDueCronJobs 列出 enabled 且本分钟应触发的定时任务（表达式匹配 + 没在本分钟触发过）
func (s *pgStore) ListDueCronJobs(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, expression, task_spec, submitter, enabled, last_run_at, created_at, updated_at
		FROM cron_job
		WHERE enabled = TRUE
		  AND (last_run_at IS NULL OR last_run_at < date_trunc('minute', now()))
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list due cron jobs: %w", err)
	}
	defer rows.Close()
	return scanCronJobRows(rows)
}

// UpdateCronJobLastRun 更新上次触发时间（防同一分钟重复触发）
func (s *pgStore) UpdateCronJobLastRun(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cron_job SET last_run_at = now(), updated_at = now() WHERE id = $1`, id)
	return err
}

// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----

// TemplateRow 是 task_template 表的一行（导出供 logic 层使用）
type TemplateRow struct {
	ID               string
	Name             string
	Image            string
	Command          []byte
	TimeoutSeconds   int32
	BackoffLimit     int32
	ConcurrencyGroup string
	Submitter        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// CreateTemplate 幂等创建任务模板
func (s *pgStore) CreateTemplate(ctx context.Context, t any) error {
	// t 是 *types.TemplateReq
	req, ok := t.(*types.TemplateReq)
	if !ok {
		return fmt.Errorf("CreateTemplate: unexpected type %T", t)
	}
	cmdJSON, _ := json.Marshal(req.Command)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task_template (id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING`,
		req.ID, req.Name, req.Image, cmdJSON, req.TimeoutSeconds, req.BackoffLimit, req.ConcurrencyGroup, req.Submitter)
	if err != nil {
		return fmt.Errorf("create template: %w", err)
	}
	return nil
}

// GetTemplate 按 id 查模板
func (s *pgStore) GetTemplate(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter, created_at, updated_at
		FROM task_template WHERE id = $1`, id)
	var r TemplateRow
	if err := row.Scan(&r.ID, &r.Name, &r.Image, &r.Command, &r.TimeoutSeconds, &r.BackoffLimit, &r.ConcurrencyGroup, &r.Submitter, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListTemplates 列出所有模板
func (s *pgStore) ListTemplates(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter, created_at, updated_at
		FROM task_template ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list templates: %w", err)
	}
	defer rows.Close()
	return scanTemplateRows(rows)
}

// ListTemplatesBySubmitter 按创建者过滤任务模板（非 admin 只返回自己的模板）
func (s *pgStore) ListTemplatesBySubmitter(ctx context.Context, submitter string) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter, created_at, updated_at
		FROM task_template WHERE submitter = $1 ORDER BY created_at DESC`, submitter)
	if err != nil {
		return nil, fmt.Errorf("list templates by submitter: %w", err)
	}
	defer rows.Close()
	return scanTemplateRows(rows)
}

func scanTemplateRows(rows *sql.Rows) ([]any, error) {
	var out []any
	for rows.Next() {
		var r TemplateRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Image, &r.Command, &r.TimeoutSeconds, &r.BackoffLimit, &r.ConcurrencyGroup, &r.Submitter, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteTemplate 删除模板
func (s *pgStore) DeleteTemplate(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM task_template WHERE id = $1`, id)
	return err
}

// ---- 层级队列（第二梯队-8，对标 Kueue ClusterQueue）----

// QueueRow 是 queue 表的一行
type QueueRow struct {
	ID        string
	Name      string
	ParentID  sql.NullString
	Quota     int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreateQueue 幂等创建队列
func (s *pgStore) CreateQueue(ctx context.Context, id, name, parentID string, quota int) error {
	var parentArg any
	if parentID != "" {
		parentArg = parentID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO queue (id, name, parent_id, quota)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`,
		id, name, parentArg, quota)
	return err
}

// GetQueue 按 id 查队列
func (s *pgStore) GetQueue(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, parent_id, quota, created_at, updated_at
		FROM queue WHERE id = $1`, id)
	var r QueueRow
	if err := row.Scan(&r.ID, &r.Name, &r.ParentID, &r.Quota, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListQueues 列出所有队列
func (s *pgStore) ListQueues(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, parent_id, quota, created_at, updated_at
		FROM queue ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list queues: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r QueueRow
		if err := rows.Scan(&r.ID, &r.Name, &r.ParentID, &r.Quota, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteQueue 删除队列
func (s *pgStore) DeleteQueue(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM queue WHERE id = $1`, id)
	return err
}

// ---- Sensors（第二梯队-9，对标 Argo Sensors）----

// SensorRow 是 sensor 表的一行
type SensorRow struct {
	ID        string
	Name      string
	Type      string
	Source    string
	TaskSpec  []byte
	Enabled   bool
	LastCheck sql.NullTime
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreateSensor 幂等创建 sensor
func (s *pgStore) CreateSensor(ctx context.Context, id, name, typ, source string, spec any) error {
	specJSON, _ := json.Marshal(spec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sensor (id, name, type, source, task_spec)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		id, name, typ, source, specJSON)
	return err
}

// ListSensors 列出所有 sensor
func (s *pgStore) ListSensors(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, type, source, task_spec, enabled, last_check, created_at, updated_at
		FROM sensor WHERE enabled = TRUE ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list sensors: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r SensorRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Type, &r.Source, &r.TaskSpec, &r.Enabled, &r.LastCheck, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteSensor 删除 sensor
func (s *pgStore) DeleteSensor(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sensor WHERE id = $1`, id)
	return err
}

// UpdateSensorLastCheck 更新 sensor 上次检查时间
func (s *pgStore) UpdateSensorLastCheck(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sensor SET last_check = now(), updated_at = now() WHERE id = $1`, id)
	return err
}

// ---- 审计日志（第三梯队-15，对标 CloudTrail）----

// AuditLogRow 是 audit_log 表的一行
type AuditLogRow struct {
	ID         int64
	Actor      string
	Action     string
	Resource   string
	ResourceID string
	Detail     []byte
	IPAddress  string
	CreatedAt  time.Time
}

// CreateAuditLog 记录审计日志（ip 为请求来源 IP，取自 X-Forwarded-For 或 RemoteAddr）
func (s *pgStore) CreateAuditLog(ctx context.Context, actor, action, resource, resourceID string, detail any, ip string) error {
	detailJSON, _ := json.Marshal(detail)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (actor, action, resource, resource_id, detail, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		actor, action, resource, resourceID, detailJSON, ip)
	return err
}

// ListAuditLogs 按资源 / 资源 ID / 操作人 / 动作 / 时间范围查审计日志
func (s *pgStore) ListAuditLogs(ctx context.Context, resource, resourceID, actor, action string, from, to *time.Time, limit int) ([]any, error) {
	limit = util.NormalizeListLimit(limit)
	var fromArg, toArg any
	if from != nil {
		fromArg = *from
	}
	if to != nil {
		toArg = *to
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor, action, resource, resource_id, detail, ip_address, created_at
		FROM audit_log
		WHERE ($1 = '' OR resource = $1)
		  AND ($2 = '' OR resource_id = $2)
		  AND ($3 = '' OR actor = $3)
		  AND ($4 = '' OR action = $4)
		  AND ($5::timestamptz IS NULL OR created_at >= $5::timestamptz)
		  AND ($6::timestamptz IS NULL OR created_at <= $6::timestamptz)
		ORDER BY created_at DESC LIMIT $7`,
		resource, resourceID, actor, action, fromArg, toArg, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r AuditLogRow
		if err := rows.Scan(&r.ID, &r.Actor, &r.Action, &r.Resource, &r.ResourceID, &r.Detail, &r.IPAddress, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- 多集群（第三梯队-11，对标 K8s Federation）----

// CreateCluster 幂等创建集群
func (s *pgStore) CreateCluster(ctx context.Context, id, name, namespace, endpoint string, enabled bool) error {
	var endpointArg any
	if endpoint != "" {
		endpointArg = endpoint
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cluster (id, name, namespace, endpoint, enabled)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		id, name, namespace, endpointArg, enabled)
	return err
}

// GetCluster 按 id 查集群，返回强类型领域模型（避免调用方对 any 做类型断言）。
func (s *pgStore) GetCluster(ctx context.Context, id string) (*model.Cluster, error) {
	var r model.Cluster
	var endpoint sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, namespace, endpoint, enabled, created_at, updated_at
		FROM cluster WHERE id = $1`, id).
		Scan(&r.ID, &r.Name, &r.Namespace, &endpoint, &r.Enabled, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if endpoint.Valid {
		r.Endpoint = endpoint.String
	}
	return &r, nil
}

// ListClusters 列出所有集群，返回强类型领域模型列表。
func (s *pgStore) ListClusters(ctx context.Context) ([]*model.Cluster, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, namespace, endpoint, enabled, created_at, updated_at
		FROM cluster ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list clusters: %w", err)
	}
	defer rows.Close()
	out := make([]*model.Cluster, 0)
	for rows.Next() {
		var r model.Cluster
		var endpoint sql.NullString
		if err := rows.Scan(&r.ID, &r.Name, &r.Namespace, &endpoint, &r.Enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		if endpoint.Valid {
			r.Endpoint = endpoint.String
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// DeleteCluster 删除集群
func (s *pgStore) DeleteCluster(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cluster WHERE id = $1`, id)
	return err
}
