-- 版本管理完整性：并发安全的版本号分配、不可变版本约束与实验数据版本唯一性
-- 1) 数据集：为每个数据集维护单调递增的版本计数，避免并发上传抢占同一个 vN 导致对象互相覆盖
ALTER TABLE dataset ADD COLUMN IF NOT EXISTS version_seq BIGINT NOT NULL DEFAULT 0;

-- 2) 模型版本：按模型名维护 vN 计数（启动时按存量 vN 回填）
CREATE TABLE IF NOT EXISTS model_version_counter (
    model_name  TEXT PRIMARY KEY,
    last_number BIGINT NOT NULL DEFAULT 0
);
INSERT INTO model_version_counter (model_name, last_number)
SELECT model_name, COALESCE(MAX(CAST(substring(version FROM '^[vV]([0-9]+)$') AS INTEGER)), 0)
FROM model_version
WHERE version ~ '^[vV][0-9]+$'
GROUP BY model_name
ON CONFLICT (model_name) DO NOTHING;

-- 3) 实验数据：先清理历史重复 data_version，再建立全局唯一约束；版本号分配采用原子计数器
UPDATE experiment_data ed
SET data_version = ed.data_version || '-' || ed.id
FROM (
    SELECT id, row_number() OVER (PARTITION BY data_version ORDER BY created_at ASC, id ASC) AS rn
    FROM experiment_data
) ranked
WHERE ed.id = ranked.id AND ranked.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS uq_experiment_data_version ON experiment_data (data_version);

CREATE TABLE IF NOT EXISTS experiment_data_counter (
    id          SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    last_number BIGINT NOT NULL DEFAULT 0
);
INSERT INTO experiment_data_counter (id, last_number)
VALUES (
    1,
    COALESCE((
        SELECT MAX(CAST(substring(data_version FROM '^dv-([0-9]+)$') AS INTEGER))
        FROM experiment_data
        WHERE data_version ~ '^dv-[0-9]+$'
    ), 0)
)
ON CONFLICT (id) DO UPDATE
SET last_number = GREATEST(experiment_data_counter.last_number, EXCLUDED.last_number);
