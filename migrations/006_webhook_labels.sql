-- 第一梯队-3 + 第一梯队-4: Webhook 回调 + 任务标签
-- webhook_url: 任务终态时主动 POST 到用户 URL（替代轮询查询）
-- labels: 任务标签 JSONB，列表查询按标签过滤

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS webhook_url TEXT NOT NULL DEFAULT '',  -- 终态回调 URL（空 = 不回调）
    ADD COLUMN IF NOT EXISTS labels      JSONB NOT NULL DEFAULT '{}'; -- 任务标签（team/env/project 等）
