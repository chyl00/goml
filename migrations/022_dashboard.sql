-- F9：自定义仪表盘（对标 Grafana Dashboard）
-- 用户保存自定义的监控/统计面板配置（config JSONB），多租户按 user_id 隔离
CREATE TABLE IF NOT EXISTS dashboard (
    id         TEXT PRIMARY KEY,             -- 仪表盘 ID（幂等键，客户端生成）
    name       TEXT NOT NULL,               -- 仪表盘名称
    config     JSONB NOT NULL DEFAULT '{}', -- 面板布局/指标配置（JSON）
    user_id    TEXT NOT NULL DEFAULT '',    -- 所属用户（多租户隔离）
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_dashboard_user ON dashboard (user_id);
