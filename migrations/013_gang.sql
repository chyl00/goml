-- Gang Scheduling 大小（第二梯队-6）
-- NULL = 非 Gang 任务；>0 表示需要同时调度的 Pod/副本数（对标 Volcano Gang 调度）
ALTER TABLE task ADD COLUMN IF NOT EXISTS gang_size INT DEFAULT NULL;
