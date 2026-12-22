-- 阶段 2 横向拓展：Spot 抢占式实例（对标各厂商 Spot 实例，省 90% 成本）
-- 只加一个布尔列：spot=true 时 K8s Job 调度到 Spot 节点池

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS spot BOOLEAN NOT NULL DEFAULT FALSE; -- Spot 抢占式实例标记
