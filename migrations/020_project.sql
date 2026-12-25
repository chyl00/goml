-- 多租户命名空间隔离（对标 AWS IAM Tenant / GCP Project）
-- 每个 Project 对应一个独立 K8s namespace，实现资源隔离 + RBAC + 网络隔离
CREATE TABLE IF NOT EXISTS project (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,              -- 项目名称（唯一，K8s namespace 名）
    namespace       TEXT NOT NULL,                    -- 关联的 K8s namespace
    owner           TEXT NOT NULL DEFAULT '',         -- 项目负责人
    token_budget_daily BIGINT NOT NULL DEFAULT 0,      -- 日 token 预算（0 = 不限制）
    tpm_limit       INTEGER NOT NULL DEFAULT 0,       -- TPM 限制（0 = 不限制）
    cpu_request     BIGINT NOT NULL DEFAULT 0,        -- CPU 请求配额（millicores）
    gpu_request     BIGINT NOT NULL DEFAULT 0,        -- GPU 请求配额
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_project_name ON project (name);
CREATE INDEX IF NOT EXISTS idx_project_namespace ON project (namespace);
