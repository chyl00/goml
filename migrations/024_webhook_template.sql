-- F11：Webhook 模板库（预置/自定义事件 → URL/payload 模板）
CREATE TABLE IF NOT EXISTS webhook_template (
    id               TEXT PRIMARY KEY,               -- 模板 ID（幂等键）
    name             TEXT NOT NULL,                 -- 模板名称
    event_type       TEXT NOT NULL,                 -- 事件类型（task.failed/inference.error/training.completed...）
    url_template     TEXT NOT NULL DEFAULT '',      -- URL 模板（含 {{事件字段}} 占位符）
    payload_template JSONB NOT NULL DEFAULT '{}'::jsonb, -- payload 模板（JSON）
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_webhook_template_event ON webhook_template (event_type);
