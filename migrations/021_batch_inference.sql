-- F5：批量推理 API（异步批量任务）
-- 请求项与结果均以 JSONB 存储；batch_id 幂等键
CREATE TABLE IF NOT EXISTS batch_inference (
    id         TEXT PRIMARY KEY,              -- 批量任务 ID（幂等键）
    items      JSONB NOT NULL DEFAULT '[]',   -- 批量请求项（[]PlaygroundReq）
    status     TEXT NOT NULL DEFAULT 'pending', -- pending | running | completed | failed
    results    JSONB NOT NULL DEFAULT '[]',   -- 批量结果（[]BatchResult）
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_batch_inference_status ON batch_inference (status);
