-- 040 在线 IDE 工作空间增强：commit 真实文件快照，支持内容级 diff 与安全回溯。
-- snapshot 结构为 {"path": "content"}（仅记录普通文件，目录由路径隐含）。
ALTER TABLE repo_commit
    ADD COLUMN IF NOT EXISTS snapshot JSONB NOT NULL DEFAULT '{}'::jsonb;

-- 历史 commit 按时间倒序查询（列表/最新 parent）走覆盖索引
CREATE INDEX IF NOT EXISTS idx_repo_commit_repo_created
    ON repo_commit (repo_id, created_at DESC, id DESC);

-- 仓库按 workspace + 更新时间列出（仓库管理页排序）
CREATE INDEX IF NOT EXISTS idx_repository_workspace_updated
    ON repository (workspace_id, updated_at DESC);