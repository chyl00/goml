-- 通用任务补齐“任意容器任务”所需的基础运行参数：
--   name：用户可读的任务名称（仅平台展示，不影响 K8s Job 命名）
--   env：容器环境变量；working_dir：容器工作目录；entrypoint：覆盖镜像 ENTRYPOINT
-- 全部列带默认值，兼容历史任务（任务名/环境变量/入口命令为空，沿用旧行为）。
ALTER TABLE task ADD COLUMN IF NOT EXISTS name TEXT NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN IF NOT EXISTS env JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE task ADD COLUMN IF NOT EXISTS entrypoint JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE task ADD COLUMN IF NOT EXISTS working_dir TEXT NOT NULL DEFAULT '';
