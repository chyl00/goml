-- 018_drift_monitoring.sql — 数据漂移监控：inference_request_log 加 prompt_length 字段
-- 用于在线输入分布采样，与训练基线对比检测漂移

ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS prompt_length INT NOT NULL DEFAULT 0;
