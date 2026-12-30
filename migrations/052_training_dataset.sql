-- P0-1：训练任务固化“数据集 + 版本”快照，后端解析对象路径并注入训练环境变量。
-- dataset_bucket/dataset_object_key/dataset_sha256 为提交时快照，作业重试/克隆时仍可复现；
-- dataset_id 仅作血缘索引，不建外键（数据集追加式管理，删除时需拦截活动作业引用）。
ALTER TABLE training_job ADD COLUMN IF NOT EXISTS dataset_id TEXT NOT NULL DEFAULT '';
ALTER TABLE training_job ADD COLUMN IF NOT EXISTS dataset_version TEXT NOT NULL DEFAULT '';
ALTER TABLE training_job ADD COLUMN IF NOT EXISTS dataset_bucket TEXT NOT NULL DEFAULT '';
ALTER TABLE training_job ADD COLUMN IF NOT EXISTS dataset_object_key TEXT NOT NULL DEFAULT '';
ALTER TABLE training_job ADD COLUMN IF NOT EXISTS dataset_sha256 TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_training_job_dataset ON training_job (dataset_id) WHERE dataset_id <> '';
