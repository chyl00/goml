-- 阶段 1 横向拓展：优先级 + 任务依赖（DAG）
-- phase 列是 TEXT，无需改类型；只加两个新列

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS priority INT NOT NULL DEFAULT 0,   -- 优先级：越大越先被调度（调度器排序用）
    ADD COLUMN IF NOT EXISTS depends_on JSONB NOT NULL DEFAULT '[]'; -- 依赖的上游任务 id 数组（DAG 边）

-- 依赖查询按 depends_on 反查：GIN 索引加速 JSONB 包含查询
CREATE INDEX IF NOT EXISTS idx_task_depends ON task USING GIN (depends_on);
