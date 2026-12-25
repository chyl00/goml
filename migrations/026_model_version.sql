-- 模型版本管理（对标 MLflow Model Registry + Weights & Biases Artifacts）
-- 每次训练/迭代生成唯一版本，支持消融实验组、变量差异记录
CREATE TABLE IF NOT EXISTS model_version (
    id              TEXT PRIMARY KEY,
    model_name      TEXT NOT NULL,                    -- 模型名（MLflow Registry）
    version         TEXT NOT NULL,                    -- 版本标识（如 v1, v2, ablation-lr-0.01）
    training_job_id TEXT NOT NULL DEFAULT '',         -- 关联的训练任务 ID
    weight_path     TEXT NOT NULL DEFAULT '',          -- 权重文件路径（MinIO S3 URI）
    metrics         JSONB NOT NULL DEFAULT '{}',       -- 评测指标（accuracy/precision/recall...）
    hyperparams     JSONB NOT NULL DEFAULT '{}',      -- 超参数配置
    ablation_group  TEXT NOT NULL DEFAULT '',          -- 消融实验组名（空 = 非消融）
    ablation_vars   JSONB NOT NULL DEFAULT '{}',       -- 消融变量差异（vs 基线）
    experimenter    TEXT NOT NULL DEFAULT '',          -- 实验人员
    description     TEXT NOT NULL DEFAULT '',          -- 版本说明
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(model_name, version)
);

CREATE INDEX IF NOT EXISTS idx_model_version_name ON model_version (model_name);
CREATE INDEX IF NOT EXISTS idx_model_version_ablation ON model_version (ablation_group);
CREATE INDEX IF NOT EXISTS idx_model_version_job ON model_version (training_job_id);
