-- 批量推理归属：绑定创建请求的 API Key ID，防止任意合法 Key 读取/轮询他人批量任务（审计 P0-1）
ALTER TABLE batch_inference ADD COLUMN IF NOT EXISTS owner TEXT NOT NULL DEFAULT '';