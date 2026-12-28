-- 042_security_p0_multitenant.sql
-- 安全对标 P0 整改（2026-12-28）：
--   S-01 移除公开默认种子账号（仅删除仍使用初始公开口令哈希的账号，已改密的真实账号保留）
--   S-05 多租户资源归属：为模型版本/实验数据/导出任务/推理评测增加 project_id + created_by，
--        并新增 project_members 成员表作为项目级共享的基础数据模型（成员管理 API 属 P1 S-07）。

-- ---------------------------------------------------------------------------
-- S-01：清理历史版本迁移写入的 alice/bob 默认账号
-- 注意：仅当 password_hash 仍等于迁移 012 公开的初始哈希时删除，避免误删用户已改密的账号。
-- 新部署不再由 012 写入任何种子账号，管理员通过 `server -bootstrap-admin <username>` 创建。
-- ---------------------------------------------------------------------------
DELETE FROM users
WHERE (username = 'alice' AND password_hash = '$2a$10$ybmGXg6U3yYRS3g.eJ.IW.Q/tm.LKwgKhjfrNKZhe84QzLovlKaFa')
   OR (username = 'bob'   AND password_hash = '$2a$10$jFLgwvdAPafvxQpShdCwHOhgRKtEZavfwuky9gym57V1M0UKIIpRy');

-- ---------------------------------------------------------------------------
-- S-05：业务资源归属字段（历史数据 created_by/project_id 为空 = 未归属，仅管理员/系统可访问）
-- ---------------------------------------------------------------------------
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE model_version ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE experiment_data ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE export_job ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE export_job ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_evaluation ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
ALTER TABLE inference_evaluation ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_model_version_project ON model_version (project_id);
CREATE INDEX IF NOT EXISTS idx_model_version_created_by ON model_version (created_by);
CREATE INDEX IF NOT EXISTS idx_experiment_data_project ON experiment_data (project_id);
CREATE INDEX IF NOT EXISTS idx_experiment_data_created_by ON experiment_data (created_by);
CREATE INDEX IF NOT EXISTS idx_export_job_project ON export_job (project_id);
CREATE INDEX IF NOT EXISTS idx_export_job_created_by ON export_job (created_by);
CREATE INDEX IF NOT EXISTS idx_inference_evaluation_project ON inference_evaluation (project_id);
CREATE INDEX IF NOT EXISTS idx_inference_evaluation_created_by ON inference_evaluation (created_by);

-- 项目成员（域 RBAC 基础模型，对标 K8s Namespace RoleBinding / Casbin domain）：
-- role 取值范围由 P1 S-07 项目治理 API 约束（预留 admin/developer/viewer）。
CREATE TABLE IF NOT EXISTS project_members (
    project_id  TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
    username    TEXT NOT NULL,
    role        TEXT NOT NULL DEFAULT 'developer',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, username)
);
CREATE INDEX IF NOT EXISTS idx_project_owner ON project (owner);
CREATE INDEX IF NOT EXISTS idx_project_members_username ON project_members (username);