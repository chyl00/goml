-- 多集群调度（第三梯队-11，对标 K8s Federation / Karmada）
-- 管理多个 K8s 集群，任务可路由到指定集群执行
CREATE TABLE IF NOT EXISTS cluster (
    id        TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    namespace TEXT NOT NULL DEFAULT 'default',
    endpoint  TEXT,                    -- API Server 地址（空 = 用 kubeconfig）
    enabled   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
