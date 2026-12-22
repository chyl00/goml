-- Task 平台状态机表结构（阶段 A · 阶段 1）
-- 对应设计：Task CRD 的业务真相源，Controller 回写 K8s status 后同步回这里

-- 1. 任务状态机表：存"当前在哪"
CREATE TABLE IF NOT EXISTS task (
    id               TEXT PRIMARY KEY,          -- 业务侧任务 ID（幂等键，客户端生成）
    uid              TEXT,                      -- K8s 分配的 UID（阶段 2 回填，用于对账）
    job_name         TEXT,                      -- 底层 K8s Job 名（阶段 2 回填）
    phase            TEXT NOT NULL,            -- 状态机当前阶段
    attempt          INT  NOT NULL DEFAULT 0,   -- 已尝试次数
    message          TEXT NOT NULL DEFAULT '', -- 最近错误/原因摘要
    -- spec 快照（审计与重放用）
    image            TEXT NOT NULL,
    command          JSONB NOT NULL DEFAULT '[]',
    timeout_seconds  INT  NOT NULL DEFAULT 600,
    backoff_limit    INT  NOT NULL DEFAULT 2,
    concurrency_group TEXT NOT NULL DEFAULT '',
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    submitter        TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    terminal_at      TIMESTAMPTZ               -- 进入终态的时间，用于 TTL 清理
);

-- 2. 状态转移事件表：每次跳变一条记录，排障时还原时间线
CREATE TABLE IF NOT EXISTS task_event (
    id         BIGSERIAL PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES task(id),
    from_phase TEXT NOT NULL,
    to_phase   TEXT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_task_event_task ON task_event (task_id, created_at);

-- 3. 并发分组计数（阶段 3 可迁移到 Redis，这里先用 PG 保证真相）
CREATE TABLE IF NOT EXISTS concurrency_counter (
    concurrency_group TEXT PRIMARY KEY,
    running          INT NOT NULL DEFAULT 0
);
