-- 第二梯队-8: 层级队列（对标 Kueue ClusterQueue / Volcano Queue）
-- 团队级配额 + 队列级配额 + 层级继承（父队列配额分配给子队列）

CREATE TABLE IF NOT EXISTS queue (
    id          TEXT PRIMARY KEY,              -- 队列 ID
    name        TEXT NOT NULL UNIQUE,         -- 队列名称（唯一）
    parent_id   TEXT REFERENCES queue(id),     -- 父队列（NULL = 根队列）
    quota       INT NOT NULL DEFAULT 0,        -- 并发上限（0 = 不限制）
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- task 表加 queue_id 列（任务绑定到队列，对标 Kueue job 绑定 ClusterQueue）
ALTER TABLE task
    ADD COLUMN IF NOT EXISTS queue_id TEXT NOT NULL DEFAULT '';
