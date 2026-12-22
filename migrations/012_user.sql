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

-- 种子用户（幂等：ON CONFLICT DO NOTHING，已存在则跳过）
-- bcrypt 哈希由 bcrypt.DefaultCost=10 生成，密码分别为 alice-pass / bob-pass
INSERT INTO users (username, password_hash, roles) VALUES
    ('alice', '$2a$10$ybmGXg6U3yYRS3g.eJ.IW.Q/tm.LKwgKhjfrNKZhe84QzLovlKaFa', '{"submit"}'),
    ('bob',   '$2a$10$jFLgwvdAPafvxQpShdCwHOhgRKtEZavfwuky9gym57V1M0UKIIpRy', '{"admin"}')
ON CONFLICT (username) DO NOTHING;
