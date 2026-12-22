-- GPU/CPU 资源声明（第三梯队-12，对标 AWS Batch nvidia GPU 资源）
-- resources 存 JSONB：{"nvidia.com/gpu": "1", "cpu": "4", "memory": "8Gi"}
ALTER TABLE task ADD COLUMN IF NOT EXISTS resources JSONB DEFAULT NULL;
