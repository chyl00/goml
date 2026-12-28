-- 038 IDE 外键与级联删除：补齐 repository/repo_file/repo_commit/experiment_run 的引用完整性。
-- 幂等：先清理历史孤儿数据，再按约束名判断是否已存在后添加（可安全重跑）。

DELETE FROM experiment_run er
WHERE NOT EXISTS (SELECT 1 FROM repository r WHERE r.id = er.repo_id);
DELETE FROM repo_commit rc
WHERE NOT EXISTS (SELECT 1 FROM repository r WHERE r.id = rc.repo_id);
DELETE FROM repo_file rf
WHERE NOT EXISTS (SELECT 1 FROM repository r WHERE r.id = rf.repo_id);
DELETE FROM repository r
WHERE NOT EXISTS (SELECT 1 FROM workspace w WHERE w.id = r.workspace_id);

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_repository_workspace') THEN
        ALTER TABLE repository
            ADD CONSTRAINT fk_repository_workspace
            FOREIGN KEY (workspace_id) REFERENCES workspace(id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_repo_file_repository') THEN
        ALTER TABLE repo_file
            ADD CONSTRAINT fk_repo_file_repository
            FOREIGN KEY (repo_id) REFERENCES repository(id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_repo_commit_repository') THEN
        ALTER TABLE repo_commit
            ADD CONSTRAINT fk_repo_commit_repository
            FOREIGN KEY (repo_id) REFERENCES repository(id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_experiment_run_repository') THEN
        ALTER TABLE experiment_run
            ADD CONSTRAINT fk_experiment_run_repository
            FOREIGN KEY (repo_id) REFERENCES repository(id) ON DELETE CASCADE;
    END IF;
END $$;