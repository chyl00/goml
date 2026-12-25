-- IDE 代码仓库（对标 GitHub Repo，每个 workspace 可含多个独立仓库）
CREATE TABLE IF NOT EXISTS repository (
    id          TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,                     -- 所属工作空间
    name        TEXT NOT NULL,                      -- 仓库名
    description TEXT NOT NULL DEFAULT '',           -- 描述
    language    TEXT NOT NULL DEFAULT '',           -- 主语言（python/go/...）
    config      JSONB NOT NULL DEFAULT '{}',         -- 依赖环境/配置参数
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(workspace_id, name)
);

CREATE INDEX IF NOT EXISTS idx_repository_workspace ON repository (workspace_id);
