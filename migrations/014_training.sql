-- 阶段 B：ML 工作负载平台（TrainingJob 状态机 + 训练任务元数据）
-- 与阶段 A 的 task 表同构：PG 是平台侧真相源，TrainingJob CRD 是集群侧期望，
-- 5s 对账循环把 CRD status 收敛回 PG，状态转移写入 training_job_event 留痕。

CREATE TABLE IF NOT EXISTS training_job (
    id                     TEXT PRIMARY KEY,          -- 幂等键（客户端生成）
    name                   TEXT NOT NULL DEFAULT '', -- 人类可读名称
    image                  TEXT NOT NULL,             -- 训练镜像
    command                JSONB NOT NULL DEFAULT '[]',
    config                 TEXT NOT NULL DEFAULT '',  -- 训练配置（YAML/JSON 字符串，挂载为 ConfigMap）
    workers                INT NOT NULL DEFAULT 1,    -- 1 = 单卡；>1 = DDP 多 worker（Gang）
    gpu_per_worker         INT NOT NULL DEFAULT 0,    -- 每 worker GPU 数（0 = CPU）
    resources              JSONB DEFAULT NULL,        -- 额外资源声明（cpu/memory 等）
    timeout_seconds        INT NOT NULL DEFAULT 0,    -- 0 = 使用默认超时
    backoff_limit          INT NOT NULL DEFAULT 2,    -- 失败自动重试上限
    resume                 BOOLEAN NOT NULL DEFAULT FALSE, -- 断点续训（从 checkpoint 恢复）
    checkpoint_s3_uri      TEXT NOT NULL DEFAULT '',  -- 最近一次 checkpoint 的 S3 地址
    experiment_name        TEXT NOT NULL DEFAULT '',  -- MLflow 实验名
    mlflow_experiment_id   TEXT NOT NULL DEFAULT '',  -- MLflow 实验 ID（平台创建 Run 时回填）
    mlflow_run_id          TEXT NOT NULL DEFAULT '',  -- MLflow Run ID（平台创建 Run 时回填）
    model_name             TEXT NOT NULL DEFAULT '',  -- 注册模型名
    model_version          TEXT NOT NULL DEFAULT '',  -- 注册后的模型版本（成功时回填）
    phase                  TEXT NOT NULL,             -- Pending/Running/Succeeded/Failed/Cancelled/TimedOut
    attempt                INT NOT NULL DEFAULT 0,    -- 已尝试次数
    message                TEXT NOT NULL DEFAULT '', -- 最近错误/原因摘要
    job_name               TEXT,                      -- TrainingJob CRD 名（下发后回填）
    cancel_requested       BOOLEAN NOT NULL DEFAULT FALSE,
    submitter              TEXT NOT NULL DEFAULT '',
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    terminal_at            TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_training_job_phase ON training_job (phase);

CREATE TABLE IF NOT EXISTS training_job_event (
    id         BIGSERIAL PRIMARY KEY,
    job_id     TEXT NOT NULL REFERENCES training_job(id),
    from_phase TEXT NOT NULL,
    to_phase   TEXT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_training_job_event_job ON training_job_event (job_id, created_at);
