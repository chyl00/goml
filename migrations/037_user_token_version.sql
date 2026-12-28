-- 037 用户令牌版本：改角色/改密后 token_version 自增，使旧 JWT 立即失效
ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 1;