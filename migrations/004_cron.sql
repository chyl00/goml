-- 第一梯队-1: Cron 定时触发（对标 Argo Workflows CronWorkflows / Airflow schedule）
-- 存储定时任务定义，调度器 tick 时匹配表达式，到点自动创建任务

CREATE TABLE IF NOT EXISTS cron_job (
    id          TEXT PRIMARY KEY,              -- 客户侧 cron 任务 ID（幂等键）
    name        TEXT NOT NULL DEFAULT '',     -- 人类可读名称
    expression  TEXT NOT NULL,                -- 标准 5 字段 cron 表达式（分 时 日 月 周）
    task_spec   JSONB NOT NULL DEFAULT '{}',    -- 到点创建的任务 spec 快照（image/command/timeout 等）
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,-- 是否启用
    last_run_at TIMESTAMPTZ,                   -- 上次触发时间（防同一分钟重复触发）
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
