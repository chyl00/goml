-- 实验数据全链路关联管理（对标 DVC + MLflow Lineage）
-- 每份实验数据分配独立版本，关联来源数据集/模型版本/权重/超参数/环境/人员
CREATE TABLE IF NOT EXISTS experiment_data (
    id               TEXT PRIMARY KEY,
    data_version     TEXT NOT NULL,                    -- 数据版本标识
    source_dataset   TEXT NOT NULL DEFAULT '',          -- 来源数据集
    model_version_id TEXT NOT NULL DEFAULT '',          -- 关联的模型版本 ID
    weight_path      TEXT NOT NULL DEFAULT '',          -- 权重文件路径
    hyperparams      JSONB NOT NULL DEFAULT '{}',      -- 完整超参数配置
    training_env     JSONB NOT NULL DEFAULT '{}',       -- 训练环境信息（K8s/GPU/镜像）
    experimenter     TEXT NOT NULL DEFAULT '',          -- 实验人员
    metrics          JSONB NOT NULL DEFAULT '{}',       -- 实验指标
    description      TEXT NOT NULL DEFAULT '',          -- 说明
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_experiment_data_version ON experiment_data (data_version);
CREATE INDEX IF NOT EXISTS idx_experiment_data_model ON experiment_data (model_version_id);
CREATE INDEX IF NOT EXISTS idx_experiment_data_experimenter ON experiment_data (experimenter);
