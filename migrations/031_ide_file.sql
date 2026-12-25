-- IDE 文件系统（仓库内文件/目录，path 为相对路径）
CREATE TABLE IF NOT EXISTS repo_file (
    id          BIGSERIAL PRIMARY KEY,
    repo_id     TEXT NOT NULL,                      -- 所属仓库
    path        TEXT NOT NULL,                      -- 文件相对路径（如 train.py / config/training.yaml）
    content     TEXT NOT NULL DEFAULT '',           -- 文件内容
    is_dir      BOOLEAN NOT NULL DEFAULT FALSE,     -- 是否目录
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(repo_id, path)
);

CREATE INDEX IF NOT EXISTS idx_repo_file_repo ON repo_file (repo_id);
CREATE INDEX IF NOT EXISTS idx_repo_file_path ON repo_file (repo_id, path);
