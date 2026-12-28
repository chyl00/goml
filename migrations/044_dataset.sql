-- 数据集管理（对标百炼数据管理：数据集注册 + 版本快照 + MinIO 内容存储）
-- dataset：数据集实体（名称/项目/格式/描述/最新版本指针）
-- dataset_version：不可变版本（对象键/SHA-256/行数/Schema/统计/状态），内容寻址防篡改
CREATE TABLE IF NOT EXISTS dataset (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    project_id      TEXT NOT NULL DEFAULT '',
    format          TEXT NOT NULL DEFAULT '',   -- jsonl | csv | parquet（首个版本上传后确定）
    description     TEXT NOT NULL DEFAULT '',
    latest_version  TEXT NOT NULL DEFAULT '',  -- 最新版本号 vN
    row_count       BIGINT NOT NULL DEFAULT 0, -- 最新版本行数（列表展示冗余）
    status          TEXT NOT NULL DEFAULT 'active',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_dataset_project ON dataset (project_id);
CREATE INDEX IF NOT EXISTS idx_dataset_created ON dataset (created_at DESC);

CREATE TABLE IF NOT EXISTS dataset_version (
    id             TEXT PRIMARY KEY,
    dataset_id     TEXT NOT NULL REFERENCES dataset(id) ON DELETE CASCADE,
    version        TEXT NOT NULL,               -- vN 单调递增不可变
    format         TEXT NOT NULL,               -- jsonl | csv | parquet
    object_key     TEXT NOT NULL,               -- MinIO datasets bucket 内对象键
    sha256         TEXT NOT NULL DEFAULT '',    -- 内容哈希（去重与完整性校验）
    size_bytes     BIGINT NOT NULL DEFAULT 0,
    row_count      BIGINT NOT NULL DEFAULT 0,
    schema         JSONB NOT NULL DEFAULT '[]',  -- 列名/推断类型（上传时解析一次）
    stats          JSONB NOT NULL DEFAULT '{}', -- 行数/标签分布/缺失/坏行样本
    change_summary TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'ready', -- ready | failed
    error          TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (dataset_id, version)
);

CREATE INDEX IF NOT EXISTS idx_dataset_version_dataset ON dataset_version (dataset_id, created_at DESC);
