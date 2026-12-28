-- 安全 P0 收口（2026-12-28）：Cron 归属、项目 namespace 唯一、API Key Scope 回填。
-- 上线前请先检查 project(namespace) 是否存在历史重复：
--   SELECT namespace, count(*) FROM project GROUP BY namespace HAVING count(*) > 1;
-- 若存在重复需先人工确认归属并修正，否则下方唯一索引会创建失败。

-- P0-1：Cron 定时任务归属（旧数据 submitter='' 仅 admin 可见/可管理）
ALTER TABLE cron_job ADD COLUMN IF NOT EXISTS submitter TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_cron_job_submitter ON cron_job (submitter);

-- P0-3：启用中的项目 namespace 全局唯一（防止跨项目占用/覆盖配额/误删）。
-- 逻辑删除（enabled=false）的旧项目不占用 namespace，允许新项目在清理 K8s namespace 后复用。
CREATE UNIQUE INDEX IF NOT EXISTS uq_project_namespace_active ON project (namespace) WHERE enabled = TRUE;

-- P0-5：API Key Scope 最小权限集合回填与旧 scope 归一化
-- 空 scopes 的旧 Key 显式授予基础推理 + 模型目录读取权限，不再隐含“全权限”。
UPDATE inference_api_key
SET scopes = '["inference:invoke","models:list"]'::jsonb
WHERE scopes IS NULL
   OR jsonb_typeof(scopes) <> 'array'
   OR jsonb_array_length(scopes) = 0;

UPDATE inference_api_key
SET scopes = (scopes || '["inference:invoke"]'::jsonb)
WHERE scopes @> '["inference:write"]'::jsonb
  AND NOT (scopes @> '["inference:invoke"]'::jsonb);

UPDATE inference_api_key
SET scopes = (scopes || '["models:list"]'::jsonb)
WHERE scopes @> '["inference:read"]'::jsonb
  AND NOT (scopes @> '["models:list"]'::jsonb);

UPDATE inference_api_key
SET scopes = (scopes - 'inference:write' - 'inference:read')
WHERE scopes @> '["inference:write"]'::jsonb OR scopes @> '["inference:read"]'::jsonb;
