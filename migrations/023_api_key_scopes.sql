-- F10：API Key 作用域（allowed_projects 允许项目列表；allowed_models 已存在）
-- 空数组 = 不限制；非空时网关仅放行命中项目的请求
ALTER TABLE inference_api_key
    ADD COLUMN IF NOT EXISTS allowed_projects JSONB NOT NULL DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS idx_inference_api_key_project ON inference_api_key (project);
