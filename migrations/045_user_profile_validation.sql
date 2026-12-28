-- 045: 用户资料扩展字段 + 唯一性约束
-- 与 internal/validation/user.go、web/src/shared/validation/user.ts 的值域保持一致：
--   gender: male | female | other | unknown (默认 unknown)
--   status: active | disabled (默认 active)
--   age: 0-150（可空）
-- 邮箱/手机号允许为空，仅在非空时唯一；邮箱按小写唯一索引避免大小写绕过。
ALTER TABLE users ADD COLUMN IF NOT EXISTS phone TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS age INTEGER;
ALTER TABLE users ADD COLUMN IF NOT EXISTS gender TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE users ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'active';

UPDATE users SET email = lower(trim(email)) WHERE email IS NOT NULL AND email <> '';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_age_range_check') THEN
        ALTER TABLE users ADD CONSTRAINT users_age_range_check CHECK (age IS NULL OR (age >= 0 AND age <= 150));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_gender_enum_check') THEN
        ALTER TABLE users ADD CONSTRAINT users_gender_enum_check CHECK (gender IN ('male', 'female', 'other', 'unknown'));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_status_enum_check') THEN
        ALTER TABLE users ADD CONSTRAINT users_status_enum_check CHECK (status IN ('active', 'disabled'));
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique
    ON users (lower(email))
    WHERE email IS NOT NULL AND email <> '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_phone_unique
    ON users (phone)
    WHERE phone IS NOT NULL AND phone <> '';
