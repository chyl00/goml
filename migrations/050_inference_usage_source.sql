-- 050 用量台账来源标记：区分 API Key 推理调用、Playground 与 IDE AI 助手。
ALTER TABLE inference_usage ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'gateway';
CREATE INDEX IF NOT EXISTS idx_inference_usage_source_time ON inference_usage (source, created_at DESC);
