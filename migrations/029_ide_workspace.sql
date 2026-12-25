-- 在线 IDE 工作空间（对标 GitHub Codespaces / Gitpod Workspace）
-- 用户可创建多个独立工作空间，每个空间包含多个代码仓库
CREATE TABLE IF NOT EXISTS workspace (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL DEFAULT '',           -- 所属用户（JWT Subject）
    name        TEXT NOT NULL,                      -- 工作空间名称
    description TEXT NOT NULL DEFAULT '',           -- 描述
    config      JSONB NOT NULL DEFAULT '{}',         -- 环境配置（依赖/镜像/环境变量）
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_workspace_user ON workspace (user_id);
