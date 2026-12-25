# 机器学习实验与模型管理模块使用说明

> 版本：0.5.0+ · 适用读者：研究生 / 算法工程师（无需开发背景）

本模块解决实验流程中的三大核心痛点：**版本迭代混乱**、**权重难以追溯**、**变量控制困难**。

---

## 模块总览

| 子模块 | 解决的痛点 | 核心能力 |
|---|---|---|
| M1 模型版本管理 | 版本混乱、变量控制困难 | 自动版本标识、权重归档检索、消融实验组对比 |
| M2 实验数据全链路关联 | 数据易混淆、溯源困难 | 数据版本化、全链路元数据、多维度反向查询 |
| M3 导出工具集 | 交付困难 | 批量/单独导出、自动附带元数据、自定义格式路径 |

---

## M1：模型版本管理

### 核心概念

- **版本标识**：每次训练自动生成唯一版本（如 `v1`、`v2`、`ablation-lr-0.01`）
- **权重归档**：权重文件路径统一存储（MinIO S3 URI），按模型名/版本检索
- **消融实验组**：将不同变量配置的版本归入同一组，自动记录变量差异

### API 使用

#### 创建模型版本

训练完成后，将模型版本注册到平台：

```bash
curl -X POST http://localhost:8080/api/v1/model-versions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "mv-001",
    "modelName": "synthetic-digits-clf",
    "version": "v1",
    "trainingJobId": "train-001",
    "weightPath": "s3://checkpoints/synthetic-digits-clf/v1/model.pt",
    "metrics": {"accuracy": 0.95, "loss": 0.05},
    "hyperparams": {"lr": 0.001, "epochs": 10, "hidden": 64},
    "ablationGroup": "",
    "experimenter": "alice",
    "description": "baseline model"
  }'
```

#### 查询模型版本

```bash
# 按模型名查询所有版本
curl 'http://localhost:8080/api/v1/model-versions?modelName=synthetic-digits-clf'

# 按 id 查单版本
curl 'http://localhost:8080/api/v1/model-versions?id=mv-001'
```

#### 消融实验组对比

将不同变量配置的版本归入同一组，一键对比变量差异：

```bash
# 创建消融组内的多个版本
curl -X POST http://localhost:8080/api/v1/model-versions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "mv-002", "modelName": "synthetic-digits-clf", "version": "ablation-lr-0.01",
    "trainingJobId": "train-002", "weightPath": "s3://checkpoints/v2/model.pt",
    "metrics": {"accuracy": 0.93}, "hyperparams": {"lr": 0.01, "epochs": 10},
    "ablationGroup": "ablation-lr", "ablationVars": {"lr": "0.001 → 0.01"},
    "experimenter": "alice"
  }'

# 对比消融组：自动列出组内全部版本 + 变量差异矩阵
curl 'http://localhost:8080/api/v1/model-versions/compare?group=ablation-lr'
```

响应示例：
```json
{
  "code": 0,
  "data": {
    "group": "ablation-lr",
    "versions": [
      {"id": "mv-001", "version": "v1", "hyperparams": {"lr": 0.001, ...}},
      {"id": "mv-002", "version": "ablation-lr-0.01", "hyperparams": {"lr": 0.01, ...}}
    ],
    "diffs": [
      {"field": "lr", "value1": 0.001, "value2": 0.01, "diff": "0.001 → 0.01"}
    ]
  }
}
```

---

## M2：实验数据全链路关联

### 核心概念

- **数据版本化**：每份实验数据分配独立版本标识
- **全链路元数据**：自动关联来源数据集、模型版本、权重路径、超参数、训练环境、实验人员
- **多维度反向查询**：通过数据版本、模型版本、超参数范围等任意维度反向查询

### API 使用

#### 创建实验数据记录

```bash
curl -X POST http://localhost:8080/api/v1/experiment-data \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "ed-001",
    "dataVersion": "data-v1",
    "sourceDataset": "s3://datasets/mnist",
    "modelVersionId": "mv-001",
    "weightPath": "s3://checkpoints/v1/model.pt",
    "hyperparams": {"lr": 0.001, "batch_size": 32, "epochs": 10},
    "trainingEnv": {"gpu": "A100", "k8s": "gpu-node-1", "image": "mini-ml-trainer:latest"},
    "experimenter": "bob",
    "metrics": {"accuracy": 0.92, "loss": 0.08},
    "description": "first experiment with baseline model"
  }'
```

#### 按模型版本反向查询

想知道某个模型版本参与了哪些实验：

```bash
curl 'http://localhost:8080/api/v1/experiment-data/by-model?modelVersionId=mv-001'
```

#### 按实验人员查询

```bash
curl 'http://localhost:8080/api/v1/experiment-data?experimenter=bob'
```

#### 按模型版本 + 人员联合查询

```bash
curl 'http://localhost:8080/api/v1/experiment-data?modelVersionId=mv-001&experimenter=bob'
```

---

## M3：导出工具集

### 核心概念

- **批量/单独导出**：支持导出单个或多个模型版本、实验数据
- **自动附带元数据**：导出包自动包含完整元数据说明文件（`metadata.json`）
- **自定义格式与路径**：支持 zip/tar 格式，自定义存储路径

### API 使用

#### 导出单个模型版本

```bash
curl -X POST http://localhost:8080/api/v1/exports \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "export-001",
    "type": "model_version",
    "targetIds": ["mv-001"],
    "format": "zip",
    "destPath": "/tmp/exports"
  }'
```

#### 批量导出实验数据

```bash
curl -X POST http://localhost:8080/api/v1/exports \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "export-002",
    "type": "experiment_data",
    "targetIds": ["ed-001", "ed-002", "ed-003"],
    "format": "zip"
  }'
```

#### 批量混合导出（模型版本 + 实验数据）

```bash
curl -X POST http://localhost:8080/api/v1/exports \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id": "export-003",
    "type": "batch",
    "targetIds": ["mv-001", "ed-001", "mv-002", "ed-002"],
    "format": "tar"
  }'
```

#### 查询导出状态

```bash
# 查单个导出任务
curl 'http://localhost:8080/api/v1/exports?id=export-001'

# 列出全部导出任务
curl 'http://localhost:8080/api/v1/exports'
```

响应示例：
```json
{
  "code": 0,
  "data": {
    "id": "export-001",
    "type": "model_version",
    "status": "completed",
    "resultPath": "/tmp/exports",
    "targetIds": ["mv-001"],
    "format": "zip"
  }
}
```

导出完成后，`resultPath` 目录下会生成 `metadata.json`，包含全部导出目标的完整元数据。

---

## 典型工作流

### 场景：消融实验全流程

```bash
# 1. 训练基线模型
curl -X POST http://localhost:8080/api/v1/training-jobs -d '{...}'

# 2. 注册基线版本
curl -X POST http://localhost:8080/api/v1/model-versions -d '{
  "id": "mv-001", "modelName": "clf", "version": "v1",
  "trainingJobId": "train-001", "weightPath": "s3://.../v1/model.pt",
  "metrics": {"accuracy": 0.95}, "hyperparams": {"lr": 0.001},
  "ablationGroup": "ablation-lr"
}'

# 3. 训练消融变体（修改 lr）
curl -X POST http://localhost:8080/api/v1/training-jobs -d '{...}'

# 4. 注册消融版本
curl -X POST http://localhost:8080/api/v1/model-versions -d '{
  "id": "mv-002", "modelName": "clf", "version": "ablation-lr-0.01",
  "trainingJobId": "train-002", "weightPath": "s3://.../v2/model.pt",
  "metrics": {"accuracy": 0.93}, "hyperparams": {"lr": 0.01},
  "ablationGroup": "ablation-lr", "ablationVars": {"lr": "0.001 → 0.01"}
}'

# 5. 对比消融结果
curl 'http://localhost:8080/api/v1/model-versions/compare?group=ablation-lr'

# 6. 记录实验数据
curl -X POST http://localhost:8080/api/v1/experiment-data -d '{
  "id": "ed-001", "dataVersion": "data-v1",
  "modelVersionId": "mv-001", "experimenter": "alice",
  "hyperparams": {"lr": 0.001}, "metrics": {"accuracy": 0.95}
}'

# 7. 导出交付
curl -X POST http://localhost:8080/api/v1/exports -d '{
  "id": "export-001", "type": "batch",
  "targetIds": ["mv-001", "mv-002", "ed-001"], "format": "zip"
}'
```

---

## 数据模型

| 表 | 用途 | 关键字段 |
|---|---|---|
| `model_version` | 模型版本管理 | id, model_name, version, weight_path, metrics, hyperparams, ablation_group, ablation_vars |
| `experiment_data` | 实验数据关联 | id, data_version, source_dataset, model_version_id, hyperparams, training_env, experimenter |
| `export_job` | 导出任务 | id, type, target_ids, format, dest_path, status, result_path |

---

## 架构说明

```
POST /api/v1/model-versions     ──> handler.ModelVersionCreateHandler
                                   ──> logic.ModelVersionLogic.Create
                                   ──> store.CreateModelVersion (PG model_version 表)

GET  /api/v1/model-versions      ──> handler.ModelVersionListHandler
                                   ──> logic.ModelVersionLogic.List
                                   ──> store.ListModelVersions (按 modelName 过滤)

GET  /api/v1/model-versions/compare ──> handler.ModelVersionCompareHandler
                                   ──> logic.ModelVersionLogic.CompareAblationGroup
                                   ──> store.ListModelVersionsByAblationGroup
                                   ──> 自动计算变量差异矩阵

POST /api/v1/experiment-data     ──> handler.ExperimentDataCreateHandler
                                   ──> logic.ExperimentDataLogic.Create
                                   ──> store.CreateExperimentData (PG experiment_data 表)

GET  /api/v1/experiment-data/by-model ──> handler.ExperimentDataFindByModelHandler
                                   ──> logic.ExperimentDataLogic.FindByModelVersion
                                   ──> store.FindExperimentDataByModelVersion

POST /api/v1/exports             ──> handler.ExportCreateHandler
                                   ──> logic.ExportLogic.Create (异步执行)
                                   ──> store.SaveExportJob
                                   ──> 收集元数据 → 写入 metadata.json
```

分层遵循项目架构铁律：`handler → logic → store → model`，`util` 为叶子包。
