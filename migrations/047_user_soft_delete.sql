-- 047 用户软删除：deleted_at 非空表示已删除
-- 保留用户行、用户名/邮箱/手机号唯一占位与历史归属；删除时递增 token_version 使旧 JWT 立即失效
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
COMMENT ON COLUMN users.deleted_at IS '软删除时间；NULL 表示未删除';
CREATE INDEX IF NOT EXISTS idx_users_active_id ON users (id) WHERE deleted_at IS NULL;
