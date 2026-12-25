-- IDE 版本控制（commit 快照 + diff，支持回溯与对比）
CREATE TABLE IF NOT EXISTS repo_commit (
    id          BIGSERIAL PRIMARY KEY,
    repo_id     TEXT NOT NULL,                      -- 所属仓库
    hash        TEXT NOT NULL,                      -- commit hash（sha256 前 12 位）
    parent_hash TEXT NOT NULL DEFAULT '',           -- 父 commit hash（空 = 初始提交）
    message     TEXT NOT NULL DEFAULT '',           -- 提交说明
    author      TEXT NOT NULL DEFAULT '',           -- 作者
    files_added JSONB NOT NULL DEFAULT '[]',         -- 新增/修改文件列表 [{path, action}]
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(repo_id, hash)
);

CREATE INDEX IF NOT EXISTS idx_repo_commit_repo ON repo_commit (repo_id);
CREATE INDEX IF NOT EXISTS idx_repo_commit_hash ON repo_commit (repo_id, hash);
