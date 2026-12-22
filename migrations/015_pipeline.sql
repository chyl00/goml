-- 阶段 B4：ML 训练工作流（数据准备 → 训练 → 评估 → 注册）编排
-- training_pipeline：流水线主表，状态机 Pending → Running → Succeeded / Failed
-- pipeline_step：步骤事件时间线（每个 step 的 Running/Succeeded/Failed 留痕）

CREATE TABLE IF NOT EXISTS training_pipeline (
    id               TEXT PRIMARY KEY,           -- 幂等键（客户端生成）
    name             TEXT NOT NULL DEFAULT '',   -- 人类可读名称
    image            TEXT NOT NULL,              -- 训练/数据准备镜像
    config           TEXT NOT NULL DEFAULT '',   -- 训练 YAML 配置
    experiment_name  TEXT NOT NULL DEFAULT '',   -- MLflow 实验名
    model_name       TEXT NOT NULL DEFAULT '',   -- 评估通过后注册的模型名
    min_accuracy     DOUBLE PRECISION NOT NULL DEFAULT 0, -- 评估门槛（val_accuracy >= 该值才注册）
    workers          INT NOT NULL DEFAULT 1,     -- DDP worker 数
    timeout_seconds  INT NOT NULL DEFAULT 3600,  -- 训练超时
    backoff_limit    INT NOT NULL DEFAULT 2,     -- 训练失败重试次数
    phase            TEXT NOT NULL,              -- Pending/Running/Succeeded/Failed
    current_step     TEXT NOT NULL DEFAULT '',   -- data_prepare / train / evaluate / register
    message          TEXT NOT NULL DEFAULT '',
    data_task_id     TEXT NOT NULL DEFAULT '',   -- 数据准备 Task id
    train_job_id     TEXT NOT NULL DEFAULT '',   -- 训练 TrainingJob id
    mlflow_run_id    TEXT NOT NULL DEFAULT '',   -- 训练产生的 MLflow Run id
    model_version    TEXT NOT NULL DEFAULT '',   -- 注册后的模型版本
    eval_score       DOUBLE PRECISION NOT NULL DEFAULT 0, -- 评估指标值（val_accuracy）
    attempt          INT NOT NULL DEFAULT 0,     -- 流水线级重试次数
    submitter        TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    terminal_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_training_pipeline_phase ON training_pipeline (phase);

CREATE TABLE IF NOT EXISTS pipeline_step (
    id          BIGSERIAL PRIMARY KEY,
    pipeline_id TEXT NOT NULL REFERENCES training_pipeline(id),
    step        TEXT NOT NULL,                   -- data_prepare / train / evaluate / register
    phase       TEXT NOT NULL,                   -- Running / Succeeded / Failed
    message     TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_pipeline_step_pipeline ON pipeline_step (pipeline_id, created_at);
