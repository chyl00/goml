-- 第二梯队-9: Sensors 外部事件触发（对标 Argo Sensors）
-- 等待外部条件（文件到达/API 就绪/消息队列消息）后触发任务

CREATE TABLE IF NOT EXISTS sensor (
    id          TEXT PRIMARY KEY,              -- sensor ID（幂等键）
    name        TEXT NOT NULL DEFAULT '',     -- 人类可读名称
    type        TEXT NOT NULL DEFAULT 'http', -- 类型：http（轮询 URL）/ file（文件到达）
    source      TEXT NOT NULL DEFAULT '',     -- 外部源 URL 或文件路径
    task_spec   JSONB NOT NULL DEFAULT '{}',  -- 触发后创建的任务 spec
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    last_check  TIMESTAMPTZ,                  -- 上次检查时间
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
