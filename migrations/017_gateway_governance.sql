-- 阶段 C 优化：推理网关治理（多厂商/多租户/成本/评测/模型资产闭环）
-- 说明：所有 ALTER 使用 IF NOT EXISTS，可重复执行。

-- 1) 推理服务：模型资产引用（MLflow Registered Model 版本 / 训练 Run）
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS model_version_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS source_run_id TEXT NOT NULL DEFAULT '';
-- 上一可用版本快照（发布/回滚）
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS previous_model_version TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS previous_model_version_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS previous_source_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS previous_image TEXT NOT NULL DEFAULT '';

-- 2) 请求日志扩展：Provider/版本/API Key/项目/Canary/缓存 token/成本
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS model_version TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS api_key_id TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS project TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS is_canary BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS cached_tokens INT NOT NULL DEFAULT 0;
ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS total_cost DOUBLE PRECISION NOT NULL DEFAULT 0;

-- 3) API Key 表（只存哈希，支持项目/模型白名单/RPM/TPM/Token 预算）
CREATE TABLE IF NOT EXISTS inference_api_key (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL DEFAULT '',
    key_prefix      TEXT NOT NULL DEFAULT '',
    key_hash        TEXT NOT NULL UNIQUE,
    project         TEXT NOT NULL DEFAULT 'default',
    scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    allowed_models  JSONB NOT NULL DEFAULT '[]'::jsonb,
    rpm_limit       INT NOT NULL DEFAULT 0,
    tpm_limit       INT NOT NULL DEFAULT 0,
    token_budget    BIGINT NOT NULL DEFAULT 0,
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    expires_at      TIMESTAMPTZ,
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_inference_api_key_project ON inference_api_key (project);

-- 4) Token 成本台账（按请求记录 provider / 版本 / 项目 / API Key / 成本）
CREATE TABLE IF NOT EXISTS inference_usage (
    id                BIGSERIAL PRIMARY KEY,
    request_id        TEXT NOT NULL DEFAULT '',
    provider          TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    model_version     TEXT NOT NULL DEFAULT '',
    service_id        TEXT NOT NULL DEFAULT '',
    api_key_id        TEXT NOT NULL DEFAULT '',
    project           TEXT NOT NULL DEFAULT '',
    prompt_tokens     INT NOT NULL DEFAULT 0,
    completion_tokens INT NOT NULL DEFAULT 0,
    cached_tokens     INT NOT NULL DEFAULT 0,
    input_cost        DOUBLE PRECISION NOT NULL DEFAULT 0,
    output_cost       DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_cost        DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_ms        DOUBLE PRECISION NOT NULL DEFAULT 0,
    ttft_ms           DOUBLE PRECISION NOT NULL DEFAULT 0,
    tpot_ms           DOUBLE PRECISION NOT NULL DEFAULT 0,
    status            INT NOT NULL DEFAULT 0,
    stream            BOOLEAN NOT NULL DEFAULT FALSE,
    is_canary         BOOLEAN NOT NULL DEFAULT FALSE,
    fallback_from     TEXT NOT NULL DEFAULT '',
    error             TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_inference_usage_model_time ON inference_usage (model, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_inference_usage_project_time ON inference_usage (project, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_inference_usage_provider_time ON inference_usage (provider, created_at DESC);

-- 5) 推理评测任务（质量门禁 / 跨厂商对比）
CREATE TABLE IF NOT EXISTS inference_evaluation (
    id              TEXT PRIMARY KEY,
    model           TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'Pending',
    total_samples   INT NOT NULL DEFAULT 0,
    passed_samples  INT NOT NULL DEFAULT 0,
    pass_rate       DOUBLE PRECISION NOT NULL DEFAULT 0,
    avg_score       DOUBLE PRECISION NOT NULL DEFAULT 0,
    avg_latency_ms  DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_cost      DOUBLE PRECISION NOT NULL DEFAULT 0,
    result          JSONB NOT NULL DEFAULT '{}'::jsonb,
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_inference_evaluation_model_time ON inference_evaluation (model, created_at DESC);
