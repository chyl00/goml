-- 第三梯队-15: 审计与合规（对标各厂商 CloudTrail）
-- 完整操作审计日志：谁提交/谁取消/谁修改配置 + 数据保留策略

CREATE TABLE IF NOT EXISTS audit_log (
    id          BIGSERIAL PRIMARY KEY,        -- 自增主键
    actor       TEXT NOT NULL DEFAULT '',     -- 操作人（submitter / system / admin）
    action      TEXT NOT NULL,               -- 操作类型：submit/cancel/delete/update/...
    resource    TEXT NOT NULL DEFAULT '',     -- 资源类型：task/template/cron/sensor/queue
    resource_id TEXT NOT NULL DEFAULT '',     -- 资源 ID
    detail      JSONB NOT NULL DEFAULT '{}',  -- 操作详情（变更前后等）
    ip_address  TEXT NOT NULL DEFAULT '',     -- 请求来源 IP
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_audit_actor ON audit_log (actor);
CREATE INDEX IF NOT EXISTS idx_audit_resource ON audit_log (resource, resource_id);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_log (created_at);
