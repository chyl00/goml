-- 阶段 C 优化：模型版本固化（content-addressed）
-- 推理服务记录训练镜像与 checkpoint SHA256，部署时校验一致性

ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS training_image TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS checkpoint_sha256 TEXT NOT NULL DEFAULT '';
