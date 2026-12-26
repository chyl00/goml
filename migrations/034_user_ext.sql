-- 034 用户体系扩展：email 列 + 密码找回令牌表
-- 幂等：ADD COLUMN IF NOT EXISTS + CREATE TABLE IF NOT EXISTS

-- email：注册/找回密码用（可空，dev 种子用户为 NULL）
ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT;

-- 密码找回令牌：一次性、30 分钟有效
CREATE TABLE IF NOT EXISTS password_reset_tokens (
    id          BIGSERIAL PRIMARY KEY,
    username    TEXT NOT NULL,
    token       TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_reset_token ON password_reset_tokens (token);

-- 角色注册表：角色名 → 展示信息（前端角色管理页的数据源）
CREATE TABLE IF NOT EXISTS roles (
    name        TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO roles (name, description) VALUES
    ('admin',  '系统管理员：全量权限'),
    ('submit', '任务提交者：提交/管理自己的任务'),
    ('viewer', '只读访客：仅可查看')
ON CONFLICT (name) DO NOTHING;
