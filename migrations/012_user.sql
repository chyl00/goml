-- 用户表：JWT 登录凭据存储（bcrypt 哈希）
-- 登录流程：查 users 表 → bcrypt.CompareHashAndPassword 比对密码 → Issue 签发 JWT

CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,     -- 自增主键
    username     TEXT NOT NULL UNIQUE,      -- 用户名（唯一索引，登录时按此查）
    password_hash TEXT NOT NULL,            -- bcrypt 哈希（bcrypt.DefaultCost=10）
    roles        TEXT[] NOT NULL DEFAULT '{}', -- PostgreSQL 数组：角色列表（["submit"] / ["admin"]）
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按 username 查（登录时索引查找）
CREATE INDEX IF NOT EXISTS idx_users_username ON users (username);

-- 安全基线（S-01）：本迁移不再写入任何默认种子账号/公开口令。
-- 首次部署后由运维显式执行一次性引导命令创建管理员账号（密码取 BOOTSTRAP_ADMIN_PASSWORD 或随机生成）：
--   ./server -bootstrap-admin <username>