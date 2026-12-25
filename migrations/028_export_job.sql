-- 导出任务（批量/单独导出模型权重 + 实验数据）
CREATE TABLE IF NOT EXISTS export_job (
    id          TEXT PRIMARY KEY,
    type        TEXT NOT NULL,                          -- model_version | experiment_data | batch
    target_ids  JSONB NOT NULL DEFAULT '[]',            -- 导出目标 ID 列表
    format      TEXT NOT NULL DEFAULT 'zip',            -- 导出格式（zip/tar）
    dest_path   TEXT NOT NULL DEFAULT '',               -- 存储路径（MinIO S3 URI 或本地路径）
    status      TEXT NOT NULL DEFAULT 'pending',        -- pending/running/completed/failed
    result_path TEXT NOT NULL DEFAULT '',               -- 导出结果路径
    error       TEXT NOT NULL DEFAULT '',               -- 失败原因
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_export_job_status ON export_job (status);
