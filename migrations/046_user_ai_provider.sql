-- 046 用户自定义 AI 模型接入（OpenAI 兼容 API）
-- API Key 仅保存 AES-256-GCM 密文，绝不明文落库/写日志；按 owner 隔离。
CREATE TABLE IF NOT EXISTS user_ai_provider (
    id          BIGSERIAL PRIMARY KEY,
    owner       TEXT NOT NULL,
    name        TEXT NOT NULL,
    base_url    TEXT NOT NULL,
    model       TEXT NOT NULL,
    api_key_enc TEXT NOT NULL,
    enabled     BOOLEAN NOT NULL DEFAULT true,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner, name)
);
CREATE INDEX IF NOT EXISTS idx_user_ai_provider_owner ON user_ai_provider (owner);