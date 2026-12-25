-- IDE 实验运行（从仓库代码一键触发训练/推理，自定义权重/参数/环境）
CREATE TABLE IF NOT EXISTS experiment_run (
    id              TEXT PRIMARY KEY,
    repo_id         TEXT NOT NULL,                   -- 触发来源仓库
    commit_hash     TEXT NOT NULL DEFAULT '',        -- 基于哪个 commit
    type            TEXT NOT NULL,                   -- training | inference
    model_weight    TEXT NOT NULL DEFAULT '',        -- 指定模型权重路径
    params          JSONB NOT NULL DEFAULT '{}',     -- 运行参数（超参/环境变量等）
    env_config      JSONB NOT NULL DEFAULT '{}',     -- 环境配置（GPU/镜像/资源）
    training_job_id TEXT NOT NULL DEFAULT '',        -- 关联的训练任务 ID（训练时回填）
    status          TEXT NOT NULL DEFAULT 'pending', -- pending/running/completed/failed
    result          JSONB NOT NULL DEFAULT '{}',     -- 运行结果（指标/日志）
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_experiment_run_repo ON experiment_run (repo_id);
CREATE INDEX IF NOT EXISTS idx_experiment_run_status ON experiment_run (status);
