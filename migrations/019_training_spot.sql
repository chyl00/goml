-- 019_training_spot.sql — 训练任务 Spot 抢占式 GPU 支持
-- Spot 省 90% 成本，依赖 checkpoint 间隔续训

ALTER TABLE training_job ADD COLUMN IF NOT EXISTS spot BOOLEAN NOT NULL DEFAULT FALSE;
