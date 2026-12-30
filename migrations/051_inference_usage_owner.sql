-- 051 用量台账归属人：记录 AI 助手 / Playground 等无项目归属调用的用户 subject，
-- 让普通用户在“调用与用量”中可以看到自己的调用流水。
ALTER TABLE inference_usage ADD COLUMN IF NOT EXISTS owner TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_inference_usage_owner_time ON inference_usage (owner, created_at DESC);
