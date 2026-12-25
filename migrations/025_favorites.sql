-- F12：收藏与快捷访问（对标 Grafana 收藏夹 / K8s 快捷链接）
-- 用户把常用资源（项目/任务/推理服务等）加入个人收藏夹，spec JSONB 存资源引用
CREATE TABLE IF NOT EXISTS favorite (
    id         TEXT PRIMARY KEY,             -- 收藏 ID（幂等键，客户端生成）
    user_id    TEXT NOT NULL DEFAULT '',    -- 所属用户（多租户隔离）
    type       TEXT NOT NULL,               -- 收藏类型（project/task/inference...）
    spec       JSONB NOT NULL DEFAULT '{}', -- 目标资源引用（JSON：id/name 等）
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_favorite_user ON favorite (user_id);
