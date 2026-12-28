-- 实验与模型管理增强：自动版本、权重归档、消融基线、实验数据全链路元数据与关系映射
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS experiment_batch TEXT NOT NULL DEFAULT '';
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS iteration INTEGER NOT NULL DEFAULT 0;
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS baseline_version_id TEXT NOT NULL DEFAULT '';
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS weight_archive_path TEXT NOT NULL DEFAULT '';
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS weight_sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS weight_size BIGINT NOT NULL DEFAULT 0;
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS archive_status TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_model_version_batch ON model_version (experiment_batch);
CREATE INDEX IF NOT EXISTS idx_model_version_iteration ON model_version (iteration);

ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS source_dataset_version TEXT NOT NULL DEFAULT '';
ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS experiment_batch TEXT NOT NULL DEFAULT '';
ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS training_job_id TEXT NOT NULL DEFAULT '';
ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS code_version TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_experiment_data_batch ON experiment_data (experiment_batch);
CREATE INDEX IF NOT EXISTS idx_experiment_data_job ON experiment_data (training_job_id);

-- 实验关系映射表：显式记录数据集/模型版本/训练任务/代码版本与实验数据版本之间的血缘边
CREATE TABLE IF NOT EXISTS experiment_lineage (
    id          BIGSERIAL PRIMARY KEY,
    source_type TEXT NOT NULL,                    -- dataset | model_version | training_job | code
    source_id   TEXT NOT NULL,
    target_type TEXT NOT NULL,                    -- experiment_data
    target_id   TEXT NOT NULL,
    relation    TEXT NOT NULL,                    -- derived_from | used_model | produced_by | used_code
    metadata    JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_type, source_id, target_type, target_id, relation)
);

CREATE INDEX IF NOT EXISTS idx_experiment_lineage_target ON experiment_lineage (target_type, target_id);
CREATE INDEX IF NOT EXISTS idx_experiment_lineage_source ON experiment_lineage (source_type, source_id);