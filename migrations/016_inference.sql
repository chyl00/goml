-- 阶段 C：Mini Inference Platform
-- inference_service: 推理服务声明式元数据（平台真相源，对应 InferenceService CRD）
-- inference_request_log: 推理网关请求日志（延迟 / TTFT / TPOT / token 统计）

CREATE TABLE IF NOT EXISTS inference_service (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL DEFAULT '',
    model_name            TEXT NOT NULL,
    model_version         TEXT NOT NULL DEFAULT 'v1',
    engine                TEXT NOT NULL DEFAULT 'vllm',       -- vllm | openai-compatible | mock
    backend               TEXT NOT NULL DEFAULT 'k8s',        -- k8s（Deployment/Service）| external（外部推理端点，如宿主机 GPU vLLM）
    image                 TEXT NOT NULL DEFAULT '',
    command               JSONB NOT NULL DEFAULT '[]'::jsonb,
    args                  JSONB NOT NULL DEFAULT '[]'::jsonb,
    port                  INT NOT NULL DEFAULT 8000,
    replicas              INT NOT NULL DEFAULT 1,
    min_replicas          INT NOT NULL DEFAULT 1,
    max_replicas          INT NOT NULL DEFAULT 1,
    gpu_per_replica       INT NOT NULL DEFAULT 0,
    resources             JSONB NOT NULL DEFAULT '{}'::jsonb,
    env                   JSONB NOT NULL DEFAULT '{}'::jsonb,
    endpoint              TEXT NOT NULL DEFAULT '',
    service_type          TEXT NOT NULL DEFAULT 'NodePort',   -- NodePort | ClusterIP
    node_port             INT NOT NULL DEFAULT 0,
    health_path           TEXT NOT NULL DEFAULT '/health',
    max_concurrency       INT NOT NULL DEFAULT 8,
    autoscaling           JSONB NOT NULL DEFAULT '{}'::jsonb,
    crd_name              TEXT,
    phase                 TEXT NOT NULL DEFAULT 'Pending',
    ready_replicas        INT NOT NULL DEFAULT 0,
    current_replicas      INT NOT NULL DEFAULT 0,
    message               TEXT NOT NULL DEFAULT '',
    submitter             TEXT NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_inference_service_model_name ON inference_service (model_name);
CREATE INDEX IF NOT EXISTS idx_inference_service_phase ON inference_service (phase);

CREATE TABLE IF NOT EXISTS inference_request_log (
    id                BIGSERIAL PRIMARY KEY,
    request_id        TEXT NOT NULL,
    model             TEXT NOT NULL,
    service_id        TEXT NOT NULL DEFAULT '',
    status            INT NOT NULL DEFAULT 0,
    stream            BOOLEAN NOT NULL DEFAULT FALSE,
    prompt_tokens     INT NOT NULL DEFAULT 0,
    completion_tokens INT NOT NULL DEFAULT 0,
    ttft_ms           DOUBLE PRECISION NOT NULL DEFAULT 0,
    tpot_ms           DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_ms        DOUBLE PRECISION NOT NULL DEFAULT 0,
    client_ip         TEXT NOT NULL DEFAULT '',
    error             TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_inference_request_log_model_time ON inference_request_log (model, created_at DESC);
