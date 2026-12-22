-- 第一梯队-2: 任务模板（对标 Argo Workflows WorkflowTemplate）
-- 预定义任务 spec，用户引用模板名提交，避免重复配置

CREATE TABLE IF NOT EXISTS task_template (
    id                TEXT PRIMARY KEY,               -- 模板 ID（幂等键）
    name              TEXT NOT NULL,                 -- 模板名称（唯一）
    image             TEXT NOT NULL,                  -- 容器镜像
    command           JSONB NOT NULL DEFAULT '[]',   -- 启动命令
    timeout_seconds   INT  NOT NULL DEFAULT 600,     -- 超时秒数
    backoff_limit     INT  NOT NULL DEFAULT 2,       -- 重试上限
    concurrency_group TEXT NOT NULL DEFAULT '',      -- 并发分组
    submitter         TEXT NOT NULL DEFAULT '',     -- 默认提交人
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_template_name ON task_template (name);
