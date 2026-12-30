# 模型、权重与数据集：单一事实源与删除清理约定

> 适用版本：2026-12-30。目标：消除「MinIO / MLflow Model Registry / 平台 DB」三套概念并存造成的口径漂移与孤儿数据。

## 1. 唯一事实源分工

| 资产/信息 | 唯一事实源 | 说明 | 不当成事实源 |
|---|---|---|---|
| 实验指标、参数、Run 对比、MLflow 模型注册与 Staging→Production 阶段 | **MLflow Tracking / Model Registry** | 训练脚本上报的 loss/accuracy、MLflow Run、Registry 版本与阶段以 MLflow 为准 | 平台 DB 不复制 Registry 阶段，MinIO 不承载指标语义 |
| 物理文件：数据集对象、Checkpoint、模型权重、MLflow artifacts | **MinIO 对象存储** | 平台按 bucket/prefix 约定存放：`datasets`（数据集）、`checkpoints`、`models`、MLflow artifacts；平台只登记对象 URI 与校验和 | 不用对象目录当作版本目录来浏览业务版本；旧对象不作为版本索引 |
| 权限、项目归属、数据集版本元数据、训练作业快照、平台模型版本索引、消融组/血缘、导出任务、推理服务引用 | **平台 PostgreSQL（compute）** | 权限校验（RBAC/项目/创建者）、数据集版本列表、训练任务固化快照、平台模型版本（`model_version`）与导出任务以平台 DB 为准 | 平台 DB 不保存权重二进制；不替代 MLflow 指标历史 |

**概念对齐（UI 文案统一使用以下称呼）：**

- **MLflow 模型注册版本**：MLflow Model Registry 中按 `模型名 + 版本` 管理的注册记录，负责阶段（Staging/Production/Archived）。
- **平台模型版本**：本平台「模型版本」页面登记的 `mv-*` 记录，负责权限、消融组、指标快照、权重归档索引、血缘与导出关联。它可以指向 MLflow Run 产物或平台本地/对象存储权重，但不会自动改写 MLflow Registry。
- **权重归档**：平台模型版本登记的权重文件。本地文件复制到 `MODEL_ARCHIVE_DIR/<清洗后模型名>/<清洗后版本号>-<模型名+版本哈希>/` 并计算 SHA-256（`archiveStatus=archived`）；版本快照不可变，源文件内容变化后重新归档会被拒绝（需创建新的模型版本），仅在归档缺失/损坏且源文件校验和与登记值一致时允许恢复归档；`s3/http/minio` 仅记录外部引用（`external`），平台不复制也不删除外部对象。
- **导出包**：导出中心基于平台模型版本/实验数据生成的独立归档（`zip/tar/tar.gz`），是生成时刻的只读快照，不是新的模型事实源。

## 2. 删除与更新联动清理

| 操作 | 前置校验 | 联动清理 | 不清理/说明 |
|---|---|---|---|
| 删除数据集（`DELETE /api/v1/datasets/:id`） | 仅创建者/管理员可删；**存在非终态训练作业引用或实验数据引用该数据集时返回 409** | 删除该数据集在 MinIO `projects/{projectId}/datasets/{datasetId}/` 下的全部对象前缀；删除 `dataset_version` 与 `dataset` 记录 | 已结束训练作业保留提交时快照（`dataset_id/dataset_version/dataset_bucket/dataset_object_key/dataset_sha256`）；被实验数据版本引用的数据集为保留版本血缘禁止删除 |
| 删除平台模型版本（`DELETE /api/v1/model-versions/:id`） | 仅创建者/管理员可删；**仍被推理服务引用（按 `model_version_ref` 或 `model_name + model_version`）或仍被实验数据引用时返回 409** | 事务内复检实验数据引用并删除 `model_version` 记录、清空其他版本的 `ablation_group` 基线引用与以该版本为源的谱系边；数据库删除成功后清理 `archiveStatus=archived` 且位于 `MODEL_ARCHIVE_DIR` 内的本地权重文件及空父目录 | 不删除 MLflow Run/Registry 记录与指标；不删除外部 `s3/http/minio` 权重对象；不清空 `experiment_data.model_version_id`（被实验数据引用时直接拒绝删除以保留血缘） |
| 重新归档模型版本（`POST /api/v1/model-versions/:id/archive`） | 仅创建者/管理员 | 校验已归档权重完整性（归档完整且源文件未变化时为幂等操作）；仅 `missing`/`external` 或归档缺失/损坏时尝试归档/恢复，恢复要求源文件 SHA-256 与登记值一致 | 已归档版本不可变：`weightPath` 内容变化返回 409，不刷新/覆盖既有归档与 SHA-256；外部引用仍保持 `external`，不下载大文件 |
| 导出任务 | 创建时校验目标存在并固化快照 | 导出包自包含 `metadata.json`、权重副本与关系映射 | 当前不提供导出任务删除接口；导出包为只读快照，清理 `EXPORT_ROOT_DIR` 由运维生命周期策略负责；删除模型版本不会破坏已完成导出包 |
| MLflow Registry 阶段流转 | MLflow `models:admin` 权限 | 调用 MLflow API 更新阶段 | 平台 DB 不缓存阶段，避免双写不一致 |

## 3. 代码落点与排障入口

- 数据集删除与活动训练拦截：`internal/logic/datasetlogic.go`、`HasActiveTrainingJobsByDataset`（`internal/store/training.go`）。
- 训练提交数据集解析/环境变量注入：`internal/logic/training_dataset.go`、`internal/worker/training_worker.go`（`DATASET_ID/DATASET_VERSION/DATASET_BUCKET/DATASET_KEY/DATASET_SHA256/DATASET_S3_URI`）。
- 模型版本归档/删除清理：`internal/logic/modelversionlogic.go`、`internal/logic/experiment_helpers.go`、`internal/store/experiment.go`。
- 推理引用保护：`CountInferenceServicesByModelVersion`（`internal/store/inference.go`）。

> 常见误解：在 MLflow UI 看到模型注册版本 ≠ 出现在平台「模型版本」页；在「导出中心」下载的压缩包 ≠ 在线推理服务正在加载的权重。三者按上表分工查询与清理。
