# 数据管理模块对标百炼数据管理调试报告

> 日期：2026-12-28  
> 视角：数据平台工程师 + 源码级逐项调试  
> 项目：Mini ML Platform（Go + go-zero 后端 / Vue 3.5 + Ant Design Vue 4.2 前端）  
> 仓库：`/home/<deploy-user>/goproject/src/base`  
> 任务性质：只读源码核查与对标调试，**未修改代码、未编译、未运行测试、未连接外部服务**  
> 证据边界：百炼能力依据公开产品能力及仓库既有调研 `docs/project-audit/BAILIAN_GAP_MAP_2026-12-28.md:22`；本项目结论全部来自当前工作区源码，精确到 `文件:行号`。

---

## 1. 执行摘要

**核心结论：当前项目没有百炼式的“数据管理”模块。** 现有实现是**“实验数据元数据台账 + 模型/实验归档导出”**，不是数据集内容资产管理：

- **数据集：缺失。** 没有 `dataset`/`dataset_version` 表、上传 API、预览/清洗流水线或数据集内容存储；`experiment_data` 只记录来源数据集名称/版本等**元数据**（`migrations/027_experiment_data.sql:3-15`、`internal/model/experiment.go:62-80`），`dataVersion=dv-N` 是实验记录版本，不是数据集文件版本。
- **知识库：缺失。** 无知识库/文档/切片表、模型、API、页面或权限；无文档解析、切片策略、Embedding 调用与向量索引；`migrations/` 无 pgvector 扩展，`go.mod` 无 Qdrant/Milvus/Weaviate/pgvector 依赖。
- **检索策略：缺失。** 无纯向量检索、混合检索（向量+关键词）、cross-encoder 重排或 `/v1/embeddings`、`/v1/rerank` 接口；`internal/gateway/semcache/cache.go` 是 SHA-256 精确匹配缓存，不是语义向量检索；AI 助手联网检索是 DuckDuckGo HTML 摘要注入，不是知识库检索。
- **数据标注：缺失。** 无标注任务/样本/标签/审核表、工作台、预标注或质量评估；`docs/manual.md:281` 明确“平台不做数据标注”。`EvaluationsView` 的临时粘贴评测样本（最多 500 条，`input/expected`）是模型评测输入，不是标注流程。
- **数据导出：部分对齐。** 已有较完整的**模型版本/实验数据归档导出**（zip/tar/tar.gz、异步任务、租户校验、路径沙箱），但导出内容是 `metadata.json`/`relation_map.json`/权重文件/实验元数据 JSON，**不是训练数据格式转换**；不支持 JSONL/Parquet，不支持数据集版本导出，导出产物只落本机 `EXPORT_ROOT_DIR` 文件系统，未写入 MinIO。

| 能力项 | 当前状态 | 已有相邻能力 | 关键差距 | 优先级 |
| --- | --- | --- | --- | --- |
| 1. 数据集（上传/预览/清洗/版本） | **缺失** | `experiment_data` 元数据台账 + `experiment_lineage`；训练脚本内部合成 `.npz` 上传 MinIO | 无数据集实体与内容存储；无 JSONL/CSV/Parquet 上传、预览、清洗；`experiment_data` 版本不等于数据集版本 | **P1**（数据集注册/上传/预览/版本）；清洗 P2 |
| 2. 知识库（文档→切片→向量化→索引） | **缺失** | MinIO `datasets` bucket（仅训练用）；网关 Chat 能力 | 无 KB/文档/切片表与 API；无解析/切片/Embedding/向量索引；无前端页面与权限 | **P2**（前置 P1：Embedding API） |
| 3. 检索策略（纯向量/混合/重排） | **缺失** | 网关精确缓存；AI 助手 DuckDuckGo 联网检索 | 无向量检索、全文检索融合、Rerank/cross-encoder、TopK/阈值/引用溯源 | **P2** |
| 4. 数据标注（人工/预标注/质检） | **缺失** | 推理评测可临时粘贴样本/期望输出（最多 500 条） | 无标注任务、标注工作台、模型预标注、一致性/质检/返修闭环 | **P2** |
| 5. 数据导出（JSONL/Parquet 转换） | **部分**（仅归档导出） | `/api/v1/exports` 导出模型/实验元数据归档，zip/tar/tar.gz | 不支持 JSONL/Parquet、无数据集行级导出、无字段映射/切分/分片、无 MinIO 产物与下载 TTL | **P1**（JSONL/Parquet 转换，依赖 P1 数据集）；P2（对象存储/可靠性） |

**总体判断：** 当前平台数据侧真正可用的闭环是“登记实验数据元数据 → 写血缘边 → 归档导出模型权重与实验元数据”。数据集内容管理（上传、预览、清洗、版本快照、训练格式转换）和知识库/RAG 数据链路均未建设；应沿用既有“实验数据血缘 + 导出中心”基础，但需新建独立的数据集/知识库领域，不能把 `experiment_data` 当作数据集表扩展使用。

---

## 2. 检查范围与源码基线

| 检查维度 | 检查位置 | 核查结果 |
| --- | --- | --- |
| 数据库迁移 | `migrations/027_experiment_data.sql`、`028_export_job.sql`、`039_experiment_management.sql`、`042_security_p0_multitenant.sql`、全量 `001`–`042` | 只有 `experiment_data`（元数据台账）、`export_job`（归档任务）、`experiment_lineage`（血缘边）；无 `dataset`/`dataset_version`/`knowledge_base`/`knowledge_document`/`knowledge_chunk`/`annotation_*` 表；`002_extensions.sql` 是 `task.priority/depends_on`，无 `CREATE EXTENSION vector`；`006_webhook_labels.sql` 的 `labels` 是**任务标签**，不是数据标注 |
| 后端模型/Store | `internal/model/experiment.go`、`internal/store/experiment.go`、`internal/store/interfaces.go:217-228` | `ExperimentData` 字段为 `dataVersion`/`sourceDataset`/`sourceDatasetVersion`/权重/超参/指标/训练任务/代码版本/描述等元数据，无 `object_key`/`row_count`/`schema`/`latest_version`；`ExportJob` 仅任务元数据；Store 只持久化元数据、血缘与导出任务状态，无数据集内容或向量存储 |
| 业务 API | `internal/handler/business_routes.go:139-149`、`internal/handler/routes.go:265-325` | 数据相关 API 只有：`POST/GET /api/v1/experiment-data`、`GET /experiment-data/by-model`、`GET /experiment-data/:id`、`GET /experiment-data/:id/lineage`、`POST/GET /api/v1/exports`、`GET /exports/:id`、`GET /exports/:id/download`；无 `/datasets*`、上传/预览/清洗接口、`/knowledge*`、`/annotations*`；OpenAI 网关仅 `/v1/chat/completions`、`/v1/completions`、`/v1/models`、Triton `/v2/*`、批量推理，无 `/v1/embeddings`、`/v1/rerank` |
| 业务逻辑 | `internal/logic/experimentdatalogic.go`、`exportlogic.go`、`exportarchive.go`、`governance_logic.go`、`internal/gateway/eval.go` | `ExperimentDataLogic` 仅创建/查询实验元数据、继承模型版本字段、写血缘边（`:31-135,247-304`）；`ExportLogic` 打包归档（`:94-450`）；无数据集/知识库/标注逻辑文件 |
| MinIO / 对象存储 | `internal/config/config.go:41-47`、`internal/worker/worker.go:371-405,620-647`、`training/prepare_dataset.py`、`deployments/docker-compose.yml:74-103`、`go.mod` | Compose 初始化 `datasets/checkpoints/models/mlflow` 四个 bucket；Go 后端仅将 MinIO 地址/密钥注入训练 Pod 环境变量，**无 S3/MinIO Go 客户端、无上传/预签名/列举 API**；`go.mod` 无 minio/aws-sdk/s3/parquet/jsonl/arrow/duckdb 依赖；`prepare_dataset.py` 仅在训练容器内生成合成数据 `.npz` 并用 boto3 尝试上传 |
| 训练侧数据读取 | `training/train.py:119-130,245-262,328-393`、`training/config.example.yaml:17-26`、`training/ml_preprocess.py:190-213` | 仅支持 `.npz/.npy` 数据集（`x_train/y_train/x_val/y_val`）或内联合成数据；`dataset_fingerprint` 计算数组 SHA-256 并写 MLflow tag，属训练运行时追踪，不是平台数据集版本/预览服务 |
| 前端页面 | `web/src/router/index.ts:65-66`、`web/src/views/ExperimentDataView.vue`、`ExportsView.vue`、`EvaluationsView.vue` | 数据相关路由只有“实验数据”和“导出任务”；`ExperimentDataView` 是元数据表单/列表/血缘/导出；`ExportsView` 是归档任务列表/创建/下载；`EvaluationsView` 为临时文本/JSON 评测样本；无数据集上传/预览/清洗、知识库、检索、标注页面 |
| 权限与审计 | `internal/auth/permissions.go:42-45`、`route_permissions.go` | 只有 `experiments:view/write`、`exports:view/write`；无 `datasets:*`、`knowledge:*`、`annotation:*` 权限码 |

**相邻能力边界说明（避免误判）：**
- `experiment_data`：定位对标 DVC + MLflow Lineage 的**实验元数据记录**（`migrations/027_experiment_data.sql:1-2`），`data_version` 自动生成 `dv-N`（`internal/logic/experimentdatalogic.go:62-69`），`source_dataset`/`source_dataset_version` 为自由文本，不做数据集内容存储、唯一性约束或文件快照。
- `training_pipeline` 的 `data_prepare` 步骤：调用训练镜像内 `prepare_dataset.py` 生成**合成 npz**（`prepare_dataset.py:41-46,90-98`）；`worker.go:620-647` 只传 `--endpoint` 与 `--require-upload`，Go 侧未注入 `DATASET_BUCKET`/`DATASET_KEY`（全仓库仅 `docs/platform-runbook.md:149`、脚本与测试出现这些变量；若镜像未预置默认 env，脚本在 `prepare_dataset.py:67-72` 跳过上传并在 `--require-upload` 下失败）。
- `inference_evaluation`：评测任务接收临时 `samples[{input,expected}]`（≤500 条、单条 ≤64KB），执行模型推理并输出通过率/平均分（`internal/logic/governance_logic.go:340-355`、`internal/gateway/eval.go:22-110`），无持久化评测集/数据集版本/标注审核。
- AI 助手联网检索：DuckDuckGo HTML 前 5 条标题/摘要注入 Prompt（`internal/logic/ai_websearch.go:17-20,33-97,132-145`），非知识库 RAG，也无向量检索/重排。

---

## 3. 逐项调试报告（7 列矩阵）

> 状态口径：**已实现** = 端到端可用；**部分** = 有相邻底层能力但缺完整业务闭环；**缺失** = 无对应实体/API/存储/页面。  
> 列固定为：功能项 / 百炼行为 / 当前实现 / 差距 / 代码位置 / 修复方案 / 优先级。

### 3.1 数据集

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 1.1 数据集上传导入（JSONL/CSV/Parquet） | 在数据管理创建数据集，上传 JSONL/CSV/Parquet（及文档类数据），校验格式/字段，显示行数与导入状态 | **缺失。** 无 `dataset`/`dataset_version` 实体、无上传/导入 API、无前端上传入口；`experiment_data` 只能手填来源数据集名称/版本；MinIO `datasets` bucket 仅在 compose 初始化，Go 服务无 S3 客户端/上传/预签名接口；训练容器 `prepare_dataset.py` 仅生成**合成 `.npz`** 并可选 boto3 上传；`train.py` 只读取 `.npz/.npy`；全仓库无 JSONL/CSV/Parquet 解析代码（`go.mod` 也无 parquet/arrow/csv 数据框架依赖） | 没有数据集实体与对象存储编排；不支持三种训练格式上传/字段 Schema 校验/大文件分片；无内容级别 SHA-256 去重、行数/文件大小统计、导入任务状态机；无项目隔离与权限；`experiment_data.source_dataset` 仅为自由文本，无法防重名/追溯真实对象 | `migrations/027_experiment_data.sql:3-15`；`internal/handler/business_routes.go:139-149`；`internal/types/types.go:967-983`；`internal/config/config.go:41-47`；`deployments/docker-compose.yml:74-103`；`internal/worker/worker.go:379-381,620-647`；`training/prepare_dataset.py:41-46,67-102`；`training/train.py:119-130,328-366`；`go.mod` 无相关依赖 | 新增 `dataset`（id/name/project_id/format/schema JSONB/description/latest_version/status/created_by）与 `dataset_version`（id/dataset_id/version/object_key/sha256/size_bytes/row_count/schema JSONB/stats JSONB/status=uploading\|processing\|ready\|failed/created_by）；MinIO `datasets` bucket 使用 `projects/{project_id}/datasets/{dataset_id}/{version}/` 路径；Go 侧实现 `ObjectStore` 接口（MinIO S3 SDK，需审批新增依赖）或经内网转换服务，提供 `POST /api/v1/datasets`、`POST /datasets/:id/versions:presign`/multipart 上传、`POST /datasets/:id/versions/:vid/commit`；异步 import worker 解析 JSONL/CSV/Parquet（Parquet 可用 `parquet-go`/Arrow 或容器化 pyarrow 转换，遵守依赖审批）校验行格式/字段类型/编码、记录统计；补 `datasets:view/write/admin` 权限、项目 ACL 与审计；前端新增“数据集”页（列表/新建/上传进度/版本列表） | **P1** |
| 1.2 数据集预览与统计 | 上传后可预览前 N 行、字段 Schema/类型、样本统计（行数、标签分布、缺失值）、失败行定位 | **缺失。** 无数据集内容读取/预览 API 与页面；`ExperimentDataView` 只展示元数据 JSON（hyperparams/metrics/lineage），不展示任何样本行；`CreateExperimentDataReq` 仅 JSON 元数据字段；训练脚本只在内存读取 npz 并做有限/维度校验（`train.py:375-383`），结果不写回平台、不可浏览 | 无样本浏览器/列统计/Schema 推断/失败样本定位；无预览数据与原始文件分离策略；无大文件按区间读取/分页；无标签分布与数据质量看板 | `web/src/views/ExperimentDataView.vue:41-70,175-214,217-249`；`internal/types/types.go:967-1005`；`training/train.py:375-383`；`migrations/027_experiment_data.sql`（无内容字段） | 在 import worker 完成后写入 `dataset_version.stats`（row_count/columns/label_distribution/missing_count/invalid_rows/sample 前 20 行脱敏快照）；提供 `GET /datasets/:id/versions/:vid/preview?offset=&limit=&columns=`，从 MinIO 按格式流式读取（JSONL/CSV 逐行、Parquet RowGroup 读取）；错误行写入 `dataset_import_error` 或 `dataset_version.stats.invalidSamples` 并支持下载；前端数据集详情页展示 Schema 表、标签分布、分页样本预览与失败行列表 | **P1** |
| 1.3 数据清洗与质量校验 | 规则清洗（去重、去空、标签规范化、文本清洗/脱敏）、质量规则/过滤、清洗前后对比并可生成新版本 | **缺失。** 无清洗任务/规则/预览/执行 API 或页面；平台不解析数据内容；训练时无去重/异常检测（仅 `NaN/Inf` 与 shape 校验）；无 PII 脱敏/标签合法性/样本泄漏检查；无清洗任务记录与审计 | 无清洗规则引擎与前后统计；无去重（内容 hash/MinHash/精确去重）、空值/重复/乱码/标签越界处理；清洗若直接覆盖原文件不可追溯；无训练/验证集切分与泄漏检测；无清洗任务异步状态/重试 | `training/train.py:375-383`；`internal/logic/experimentdatalogic.go:31-135`（只登记元数据）；`internal/handler/business_routes.go:139-149`（无清洗路由）；`migrations/` 无清洗任务表 | 新增 `dataset_clean_job`（id/dataset_version_id/rules JSONB/status/before_stats/after_stats/output_version_id/error）；规则首批：去空行、精确 hash 去重、字段投影/重命名、标签白名单/映射、正则/长度过滤、简单 PII 脱敏、train/val 分层切分；执行流程读取源版本对象→流式清洗→写新对象到新 `dataset_version`（不覆盖原件）→生成新版本并记录血缘（`source_version_id`）；提供清洗预览（dry-run 仅统计）与任务 API；前端版本详情页配置规则/查看前后对比；质量指标接入 `dataset_version.stats` 与导出报告；大文件按块处理并限制并发/内存 | **P2** |
| 1.4 数据集版本管理与血缘 | 每次变更生成不可变版本号（v1、v2…），记录变更说明/来源/指标，可对比、切换训练引用与回滚 | **部分（相邻：仅实验元数据版本）。** `experiment_data` 每次创建生成 `dv-N` 版本并写 `experiment_lineage`（dataset 边 metadata 带 `datasetVersion`），只读追溯、不覆盖；但 `source_dataset`/`source_dataset_version` 只是手填文本，无 `dataset`/`dataset_version` 表、无内容对象/哈希/行数快照，无法做真实数据集版本 diff/回滚/训练绑定；训练运行时 `dataset_fingerprint` 生成的 sha256 仅写 MLflow（`train.py:383-388,525-527`） | 实验数据版本 ≠ 数据集版本：无数据集维度的版本链与内容快照；无版本 diff（schema/行数/标签分布/样本变化）；无“用某版本训练”的强引用（训练 config 里手写 `bucket/key` 或本地路径）；`experiment_lineage` 的 dataset source_id 无外键校验，同名/写错无法发现；无版本删除/归档策略 | `migrations/027_experiment_data.sql:1-19`；`migrations/039_experiment_management.sql:13-35`；`internal/logic/experimentdatalogic.go:62-87,138-195`；`internal/model/experiment.go:62-80,106-116`；`training/train.py:337-393,525-527`；`training/ml_preprocess.py:190-213`；`docs/experiment-management.md:473` | 以 `dataset_version` 作为唯一版本事实源，版本号 `vN` 单调递增且不可变；字段含 `parent_version_id`、`source_type=upload\|clean\|export`、`change_summary`、`sha256`、`row_count`、`stats`；所有写入走“读源版本→写新对象→新版本记录”；训练提交时 `dataset_version_id` 关联并在 `experiment_data`/`experiment_lineage` 写入真实版本 ID（替换或兼容旧 `sourceDataset` 文本）；提供版本列表/对比（schema/统计/样本 diff）/归档；复用 `experiment_lineage` 扩展 `dataset_version → experiment_data` 边；训练 YAML 注入 `DATASET_BUCKET/DATASET_KEY` 与只读 URI，避免手工填写 | **P1** |

### 3.2 知识库

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 2.1 文档上传、解析与切片 | 上传 PDF/Word/HTML/Markdown/TXT 等文档到知识库，解析文本并按字数/段落/语义切片，保留页码/标题等元数据 | **缺失。** 无 `knowledge_base`/`knowledge_document`/`knowledge_chunk` 表、模型、Logic、Handler、路由与页面；无文档上传表单或文件存储路径（MinIO 仅训练数据集/权重/checkpoint/MLflow artifacts）；无解析器/切片器/切片策略；`workspaces/repos/repo_file` 是 IDE 代码仓库文件，不是知识库文档 | 无知识库资产模型与文档生命周期；无 PDF/Word/HTML/Markdown 解析与编码处理；无按字数/段落/标题/语义切片策略及 overlap；无切片预览/重建索引/文档版本/删除级联；无项目权限、容量配额、审计 | `migrations/029_ide_workspace.sql`、`030_ide_repository.sql`、`031_ide_file.sql`（IDE 文件非知识库）；`internal/handler/business_routes.go`（无 `/knowledge*`）；`web/src/router/index.ts:53-75`；`internal/auth/permissions.go:42-53`；`migrations/` 全量表清单无 KB 表 | 新增 `knowledge_base`（id/name/project_id/description/embedding_model/embedding_dim/chunk_config JSONB/retrieval_config JSONB/status/created_by）、`knowledge_document`（id/kb_id/filename/mime/size/sha256/object_key/status=uploading\|parsing\|chunking\|embedding\|ready\|failed/error/chunk_count）、`knowledge_chunk`（id/doc_id/kb_id/chunk_index/content/heading/page_start/page_end/token_count/metadata JSONB/embedding vector(N)/tsv）；文档原件存 MinIO `knowledge/{project_id}/{kb_id}/{doc_id}/`；提供 KB/文档 CRUD、multipart/预签名上传、删除/重建索引 API；异步 ingestion worker：格式校验→解析文本→按配置切片（字数+overlap、段落/标题、可选模型语义分段）→生成 chunk 记录；前端新增“知识库”页（KB 列表/创建、文档上传进度/失败重试/删除、切片预览）；新增 `knowledge:view/write/admin` 权限与审计 | **P2**（前置 P1：Embedding API） |
| 2.2 向量化（text-embedding）与索引 | 调用 Embedding 模型将切片与查询向量化，写入向量索引（HNSW/IVF），支持增量写入/删除与按模型维度隔离 | **缺失。** 无 `/v1/embeddings` 路由与 Embedding Provider（网关路由仅 Chat/Completions/Models/Triton/批量，`internal/handler/routes.go:265-325`）；`configs/config.yml:123-169` 模型仅 chat/completion/reasoning 能力；`internal/provider/` 无 Embeddings 接口；无 pgvector 扩展/向量表/向量库客户端；前端仅展示 `embedding: '向量'` 能力标签（无后端能力）；`semcache` 名为 SemanticCache 实为 sha256 精确键缓存 | 无 Embedding 模型接入、批量向量化重试/限流/成本计量与维度管理；无向量存储选型与 ANN 索引；无按 `project_id/kb_id/doc_id` 的写入/删除/隔离；无文档/模型切换后的重建索引任务；无切片向量化状态与失败重试 | `internal/handler/routes.go:265-325`；`internal/gateway/gateway.go:380-382,740-760`；`internal/provider/`（仅 registry/breaker/mock）；`configs/config.yml:123-177`；`web/src/views/ModelMarketView.vue:34`、`PlaygroundView.vue:81`；`migrations/002_extensions.sql:1-9`；`internal/gateway/semcache/cache.go:14-18,43-111`；`go.mod` | 先按前一迭代计划新增 `POST /v1/embeddings`（OpenAI 兼容：input 字符串/数组、批量、usage、配额、成本、请求日志；Provider 适配 DashScope compatible-mode/OpenAI/vLLM 等）及模型目录 `embedding` 类型；知识库侧在已有 PostgreSQL 启用 `CREATE EXTENSION IF NOT EXISTS vector`，`knowledge_chunk.embedding vector(N)` 建 HNSW/IVFFlat 索引，`tsv` 建 GIN 索引；ingestion worker 批量调用 embedding（限流/重试/断点幂等）并 upsert 向量；记录 `embedding_model/embedding_dim`，模型变更生成重建索引任务；抽象 `EmbeddingProvider`/`VectorStore` 接口，后续可切 Qdrant/Milvus | **P2** |
| 2.3 知识库管理与权限/页面 | 知识库列表/详情、文档管理、切片预览、检索测试、权限与共享 | **缺失。** 无知识库页面/路由/菜单、无文档列表/切片/检索测试 UI；无 `knowledge:*` 权限；无项目级 ACL/审计；`web/src/views/` 29 个视图中无 Knowledge 相关视图；MinIO 仅训练使用，无文档管理入口 | 无法在控制台管理知识库与文档；无切片数/索引状态/失败原因可观测；无项目/成员隔离与操作审计；无批量上传/导入；无检索测试面板 | `web/src/router/index.ts:53-75`；`web/src/views/`；`internal/auth/permissions.go:16-69`；`web/src/shared/api/endpoints.ts:28-140`（无 KB 接口）；`internal/metrics/metrics.go:124-250`（无 KB 指标） | 新增 `web/src/views/KnowledgeView.vue`（KB 列表/创建/详情/文档上传/切片预览/检索测试）与路由菜单、`apiGet/apiPost` 契约；路由权限 `knowledge:view/write/admin`；审计 `knowledge.create/update/delete/document.upload/delete/reindex`；指标 `kb_documents_total{status}`、`kb_ingest_duration_seconds`、`kb_chunks_total`、`kb_retrieval_latency_seconds`；检索测试直接调用知识库检索接口展示 TopK/分数/来源 | **P2** |

### 3.3 检索策略

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 3.1 纯向量检索 | 对查询做 Embedding，按余弦相似度/内积检索 TopK 切片，支持相似度阈值、元数据过滤、引用返回 | **缺失。** 无检索 API、检索服务、Embedding 调用与向量表；`semcache` 仅按请求体规范 JSON 的 SHA-256 精确匹配（`temperature==0` 非流式），不存在“语义相似”召回；AI 助手联网检索用 DuckDuckGo HTML 关键词搜索，不读取本地文档、不计算向量、无来源切片 | 无 query embedding、向量 TopK、阈值过滤、`kb_id/project_id` 过滤；无分页/引用片段/分数；无检索延迟与命中日志；无检索质量评估集 | `internal/gateway/semcache/cache.go:14-18,43-111,134-141`；`internal/logic/ai_websearch.go:17-20,33-97,132-145`；`internal/handler/routes.go:265-325`；`migrations/` 无向量表 | 实现 `internal/knowledge` 检索服务：`Embed(query)` → pgvector `ORDER BY embedding <=> $1 LIMIT k`（cosine/HNSW）+ 相似度阈值 + SQL 强制 `project_id/kb_id` 过滤；返回 `chunks[{chunk_id,doc_id,content,score,page/offset,metadata}]`；记录 query/latency/hits 日志与指标；提供 `POST /api/v1/knowledge/:id/retrieve` 及检索测试页；先以纯向量作为 MVP（P2 第一阶段） | **P2** |
| 3.2 混合检索（向量+关键词） | 结合语义向量召回与全文/BM25 关键词召回，按 RRF/加权融合排序，兼顾同义词与精确术语 | **缺失。** 无全文索引、无 BM25/FTS、无混合检索与融合排序；`tsvector`/`tsquery` 未用于知识库；无关键词/元数据过滤检索；联网搜索仅外部 HTML 摘要，不能检索上传文档 | 无 PostgreSQL `tsvector`/GIN 索引或外部全文引擎；无 query 分词/停用词/同义词；无向量与关键词召回结果融合（RRF/加权）、去重与截断策略；无混合检索参数可配置与评测 | `migrations/` 无 `tsv`/全文索引；`internal/` 无检索/BM25 代码；`internal/logic/ai_websearch.go:67-97`（仅 HTML 解析） | 在 `knowledge_chunk` 增加 `tsv tsvector` + GIN 索引（或 `pg_trgm` 辅助）；实现 `Retrieve` 双路召回：pgvector 向量 TopN + `websearch_to_tsquery('simple', query)`/BM25 关键词 TopN；用 RRF（如 score=Σ1/(60+rank)）或可配置权重融合，按 `(doc_id, chunk_index)` 去重、应用元数据过滤与 TopK；融合参数写入 KB `retrieval_config`（mode=vector\|hybrid、weights、rrfK、topK、threshold）；返回每路与融合分数便于调试；补检索评测（recall@k、MRR） | **P2** |
| 3.3 重排序（cross-encoder） | 对初检候选调用 cross-encoder rerank 模型进行 query-document 精排，按分数阈值/MMR 去重后取最终上下文 | **缺失。** 无 `/v1/rerank` 路由、无 Rerank Provider/外部 cross-encoder 服务适配、无 rerank 配置/阈值/MMR；网关仅有 Chat 路由（`gateway.go:380-382`）；`go.mod` 无 rerank/推理客户端；模型目录无 `rerank` 能力；AI 助手仅能按 DuckDuckGo 顺序取前 5 条摘要 | 无候选集初检→cross-encoder 精排管线；无 bge-reranker/DashScope rerank 等模型接入、批处理与超时降级；无分数阈值、MMR/多样性、token 预算裁剪；无 rerank 失败时回退到融合排序的策略；无质量/延迟评测 | `internal/handler/routes.go:265-325`；`internal/provider/registry.go`（无 Rerank 接口）；`internal/gateway/gateway.go:369-382`；`configs/config.yml:123-169`；`web/src/views/ModelMarketView.vue:34` 无 rerank 能力标签 | 新增 `POST /v1/rerank`（兼容常见 `{model, query, documents:[...], top_n}` 返回 relevance_score/index）及 `RerankProvider` 适配（DashScope gte-rerank/bge-reranker 本地服务/Cohere 兼容）；知识库检索管线：混合召回 Top50 → 批量调用 rerank（超时/失败降级为原排序并记录 warning）→ 阈值过滤 → MMR 去重 → 按 token 预算拼上下文；KB `retrieval_config` 支持 `rerankEnabled/model/threshold/mmrLambda`；前端检索测试展示初检/精排分数；指标记录 rerank 延迟、调用量、失败率 | **P2** |

### 3.4 数据标注

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 4.1 标注任务与人工标注工作台 | 创建标注任务（分类/NER/问答/偏好等），配置标签 Schema/说明/分配标注员，工作台逐条标注/保存/提交/审核，进度可追踪 | **缺失。** 无 `annotation_project/task/item/label` 等表/模型/API/页面；无标签 Schema、任务分配、标注工作台、审核/仲裁流程；`docs/manual.md:281` 明确平台不做数据标注；`task.labels` 是任务标签 JSONB（`migrations/006_webhook_labels.sql:3-7`），不是样本标注；前后端无标注入口，权限无 `annotation:*` | 无待标注样本数据来源（依赖数据集内容存储）；无标注任务生命周期与并发锁定/草稿保存；无标注员角色/进度/截止时间；无审核、驳回、仲裁与操作审计；无文本/图像/多模态标注组件 | `docs/manual.md:281`；`migrations/006_webhook_labels.sql:3-7`（任务标签非标注）；`internal/handler/business_routes.go`（无 `/annotations*`）；`web/src/views/`（无标注页）；`internal/auth/permissions.go:16-69` | 新增 `annotation_project`（id/name/project_id/dataset_version_id/task_type=classification\|ner\|qa\|preference/label_schema JSONB/guideline/status）、`annotation_task`（id/project_id/assignee/reviewer/status/progress/due_at）、`annotation_item`（id/project_id/item_index/input JSONB/status=unlabeled\|draft\|submitted\|approved\|rejected）、`annotation_record`（item_id/annotator/label JSONB/confidence/comment/status/version）；提供项目/任务/样本 CRUD、分配、领取锁定、草稿/提交、审核/驳回/仲裁 API；前端标注工作台（样本列表、标签选择/实体框选/文本高亮、快捷键、进度、质量提示）；权限 `annotation:view/work/review/manage` 与审计 | **P2**（前置 P1：数据集内容与样本存储） |
| 4.2 模型预标注 | 调用模型对样本做预标注（分类/抽取/生成），输出标签与置信度，低置信度送人工复核，高置信度可批量采纳 | **缺失。** 无预标注任务、模型调用编排、结果回填、置信度阈值或复核队列；网关支持 Chat 透传，但没有“数据集样本 → Prompt → 结构化输出 → 标注草稿”的衔接；无结构化输出 Schema 校验/重试/成本归集到标注任务；`EvaluationsView` 只做批量评测汇总，不回写样本标签 | 无预标注 job 与进度/失败重试；无 Prompt 模板/标签 Schema 约束/JSON 输出校验；无置信度字段与阈值策略；无模型/版本选择与成本/延迟统计；无预标注结果采纳/覆盖审计；无主动学习或抽样策略 | `internal/gateway/gateway.go:648-692,740-760`（可透传 chat）；`internal/logic/governance_logic.go:340-460`（仅评测）；`internal/gateway/eval.go:22-110`；`internal/handler/routes.go:265-325`（无 embedding/prelabel 接口） | 新增 `annotation_prelabel_job`（id/annotation_project_id/model/model_version_id/prompt_template/label_schema/threshold/status/progress/token_cost/error）；worker 异步分批读取样本，调用网关 Chat（structured output/JSON Schema 校验，带并发/限流/重试/超时/成本统计），解析 `{label, confidence, rationale}` 并写入 `annotation_item.prelabel_json`、`prelabel_confidence`；按阈值自动填入草稿或进入复核队列；记录模型/版本/预测与人工修改 diff（用于后续评估）；前端任务向导选择模型、配置阈值、查看预标注进度并批量采纳/逐条复核 | **P2** |
| 4.3 标注质量评估 | 金标集抽检、双标/多人一致性（Kappa/一致性比例）、标注员准确率、返修与验收报告 | **缺失。** 无标注质量规则、抽检/双标/金标/仲裁/返修与质检报表；无标注员绩效与一致性计算；当前只有模型推理评测：临时粘贴 ≤500 条样本（`input`/`expected`）汇总 `passRate/avgScore/avgLatency`，属于模型输出评测，不是标注质量评估，且评测集不持久化/无版本 | 无标注正确率/一致性/召回等 QA 指标；无金标集与随机抽检；无多标冲突处理/仲裁；无质检报告导出；无对预标注模型的准确率评估与阈值调优数据 | `internal/logic/governance_logic.go:340-355`；`internal/gateway/eval.go:22-110`；`web/src/views/EvaluationsView.vue:340-350,426-440`；`migrations/` 无标注质量表 | 新增 `annotation_qa`（id/annotation_project_id/strategy JSONB/golden_item_ids/sample_rate/status/report JSONB）与 `annotation_review`/质量事件记录；实现金标集抽检（按比例随机/分层抽样）、双标任务（同一 item 两名标注员）、一致性指标（Cohen's Kappa / Fleiss Kappa / 一致率 / 分歧项列表）、标注员准确率、预标注模型准确率；分歧项进入仲裁；返修重新提交并保留版本；提供质检报告 API 与前端质量看板（进度、一致性、返修率、标注员排行）；评测集后续可复用 P1 数据集体系变为持久化版本 | **P2** |

### 3.5 数据导出

| 功能项 | 百炼行为 | 当前实现 | 差距 | 代码位置 | 修复方案 | 优先级 |
| --- | --- | --- | --- | --- | --- | --- |
| 5.1 现有归档导出能力（相邻基础） | 数据中心/数据集导出支持把数据与元数据打包下载或推送对象存储，带任务状态与权限校验 | **部分（相邻能力，已可用但对象不是训练数据）。** `/api/v1/exports` 支持 `type=model_version\|experiment_data\|batch`、`format=zip\|tar\|tar.gz`；异步 goroutine（10min 超时、panic 兜底、状态落库）生成 `metadata.json`、`relation_map.json`、`README.md`、复制本地可读权重、按 `experiment-data/<dataVersion>/` 写 `hyperparams.json`/`training_env.json`/`metrics.json`；打印/下载走 `http.ServeFile`；含租户访问校验与导出路径沙箱（防路径穿越/符号链接） | 导出对象是模型权重+实验元数据 JSON，无数据集样本行；`destPath` 只允许 `EXPORT_ROOT_DIR` 本地文件系统子目录（`resolveExportPath` 拒绝逃逸/外部路径），未写 MinIO，不适合多副本共享与大文件；`export_job` 注释虽写 “MinIO S3 URI 或本地路径”（`migrations/028_export_job.sql:7`），实现无 S3 上传；无导出产物 TTL/清理；任务由请求 goroutine 执行，无队列/重启恢复/重试 | `internal/logic/exportlogic.go:35-48,94-190,251-305,323-450,568-698`；`internal/logic/exportarchive.go:15-42`；`internal/handler/exporthandler.go:16-93`；`internal/types/types.go:1029-1053`；`migrations/028_export_job.sql:1-15`；`web/src/views/ExportsView.vue:32-45,132-150`；`web/src/views/ExperimentDataView.vue:103-119` | 保留现有归档导出兼容；将导出对象抽象为可扩展 `type`，后续新增 `dataset_version`；导出执行迁移到统一 worker/队列（基于 `export_job` 状态认领、心跳、重试/恢复），产物可写 MinIO `exports/` bucket 并返回预签名 URL 或代理下载；加生命周期清理、大小/配额限制与失败审计；保持已有路径沙箱与项目访问校验不退化 | **P2**（可靠性/对象存储增强） |
| 5.2 训练格式转换（JSONL/Parquet） | 数据集可按训练框架要求导出为 JSONL/Parquet（字段映射、类型转换、切分 train/val/test、过滤脱敏、多文件分片、压缩） | **缺失。** `normalizeExportFormat` 仅接受 `zip/tar/tar.gz`（其他格式直接 422）；`CreateExportJobReq` 注释与 `ExportsView` 选项均无 JSONL/Parquet；导出逻辑只写元数据 JSON，不读取或转换任何样本数据；`go.mod` 无 parquet/arrow/duckdb 依赖；无导出 schema 映射、split、分片/shard、流式写出；`ExportJob.type` 无 dataset/dataset_version，故无法选择数据集导出 | 无 JSONL/Parquet writer/reader；无字段映射与 schema 校验（训练格式通常为 `messages`/`prompt-completion`/`instruction-input-output` 等）；无行级过滤/脱敏/采样/split；无大文件流式分片（内存与超时风险）；无导出文件清单/校验和/样例预览；无训练任务反向引用导出结果 | `internal/logic/exportarchive.go:15-25`；`internal/logic/exportlogic.go:99-106,379-450,410-420`；`internal/types/types.go:1029-1037`；`web/src/views/ExportsView.vue:132-150`；`go.mod`；`internal/gateway/eval.go`（无数据转换） | 在数据集 P1 落地后新增导出转换器：`ExportJob` 增加 `type=dataset_version`（或独立 `/datasets/:id/versions/:vid/export`）、`format=jsonl\|parquet`、`options`（字段映射、split 比例、shuffle seed、分片行数、压缩、过滤/脱敏规则）；worker 流式读取 MinIO 源版本 → 规范化中间记录 → JSONL 逐行写（gzip 可选）或 Parquet 写多 RowGroup/分片文件（Go 选型需审批 `parquet-go`/Arrow，或复用带 pyarrow 的容器 conversion job）→ 上传 MinIO `exports/dataset/...` → 生成 `manifest.json`（文件列表/行数/sha256/schema）；提供预览前 N 行与下载；**初期先支持 JSONL，Parquet 同阶段或紧随实现** | **P1**（依赖 P1 数据集；Parquet 依赖审批可选容器化实现） |
| 5.3 导出产物存储、下载与生命周期 | 导出产物持久化到对象存储，支持预签名下载、权限/过期控制、任务可追踪与清理 | **缺失/部分。** 产物只写本机导出目录（默认 `os.TempDir()/mini-compute-exports`，可由 `EXPORT_ROOT_DIR` 改），多副本/重启/容器重建后丢失或不可见；下载仅 `GET /exports/:id/download` 单机 `ServeFile`；无预签名 URL、无 TTL 自动清理、无导出大小/并发配额；任务 goroutine 无恢复机制（重启后 running 任务可能永久停留） | 无对象存储持久化与跨副本共享；无下载链接过期/权限二次校验（仅按 `Get` 校验任务归属后直接 ServeFile）；无大文件断点/流式下载与限流；无产物清理与归档策略；无导出指标/审计明细 | `internal/logic/exportlogic.go:35-48,172-189,251-274,276-282,432-450`；`internal/handler/exporthandler.go:72-93`；`migrations/028_export_job.sql:7-9`；`deployments/docker-compose.yml:74-103`（MinIO 已有）；`internal/logic/exportarchive.go:44-135`（归档写本地盘） | 将导出输出改为 MinIO（或本地暂存后上传）并记录 `result_object_key`/`result_sha256`/`result_size`/`expires_at`；下载接口按项目权限签发短时效预签名 URL（或网关流式代理并校验）；worker 队列化导出任务，支持超时重试/重启恢复/取消；增加 `export_job` 指标（状态、耗时、失败率）、导出审计与 TTL 清理任务；大文件导出采用流式写 + 分片/压缩 + 并发限制；保留现有 `/exports/:id/download` 兼容并回退支持本地旧产物 | **P2** |

---

## 4. 关键差距与最小可行改造路线

### 4.1 分阶段计划与验收

| 阶段 | 优先级 | 范围 | 最小改造内容 | 验收标准 |
| --- | --- | --- | --- | --- |
| 阶段 1：数据集 MVP | **P1** | 数据集注册/上传/预览/版本/权限/前端 | 新增 `dataset`、`dataset_version` 表与迁移；Go 实现 MinIO/S3 `ObjectStore`（或经审批的 SDK）及预签名/分片上传/下载；支持 JSONL/CSV/Parquet 上传导入（Parquet 可先经审批库或容器化 pyarrow 转换）；异步 import worker 解析 Schema/行数/统计/前 N 行预览；`GET /datasets`、`POST /datasets`、上传/提交/版本/预览 API；`datasets:view/write/admin` 权限与项目隔离；前端“数据集”列表/新建/上传进度/版本详情/样本预览；训练提交支持选择 `dataset_version` 并注入 `DATASET_BUCKET/DATASET_KEY`（修复 `worker.go:620-647` data_prepare 参数缺失） | 上传 JSONL/CSV/Parquet 成功生成 v1 版本，行数/字段/前 20 行预览正确；非法格式/坏行报错可定位；重复 SHA-256 可提示；不同项目不可见；`experiment_lineage` 可写 `dataset_version → experiment_data`；`go test ./...` + `go build ./...` + 前端 build 通过 |
| 阶段 1B：Embedding/Rerank API（前置） | **P1** | 网关与 Provider | 新增 `POST /v1/embeddings`（OpenAI 兼容、批量、usage/计费/配额/日志）与可选 `/v1/rerank`；Provider 适配；模型目录支持 `embedding`/`rerank` 能力；补契约测试 | `/v1/embeddings` 返回向量与 usage；API Key/项目/模型白名单与限流生效；mock 上游单测通过；供阶段 2 调用 |
| 阶段 1C：数据集清洗 + 格式导出 | **P1/P2** | 清洗（P2）与 JSONL/Parquet 导出（P1） | 数据集导出：`POST /datasets/:id/versions/:vid/export` 或扩展 `/exports` 支持 `dataset_version` + `jsonl/parquet`；流式转换、字段映射、split、分片、manifest；产物写 MinIO；清洗 job/规则/dry-run/新版本（P2） | 导出 JSONL 可被训练脚本按行读取，Parquet 可被 pyarrow/duckdb 校验 schema 与行数一致；原始版本不被覆盖；导出任务可追踪/下载；清洗规则 dry-run 与执行结果正确 |
| 阶段 2：知识库 + 检索 MVP | **P2** | 文档上传→切片→向量化→索引 + 纯向量检索 | 迁移 `knowledge_base/document/chunk`；PG 启用 `pgvector`；MinIO 存文档原件；ingestion worker（解析→字数/段落/标题切片→调用 `/v1/embeddings`→写 `embedding vector(N)` + `tsv` 索引）；KB/文档 CRUD、重建索引、检索 API；前端知识库页/文档状态/切片预览/检索测试 | 上传 TXT/MD/PDF 文档状态最终 Ready，chunk 数与切片可查；纯向量检索 TopK 与相似度分数正确、引用含 doc_id/chunk_id/页码；删除文档级联删除向量；越权项目/KB 被拒绝 |
| 阶段 3：混合检索 + 重排 | **P2** | 混合召回与 cross-encoder | 向量 + PostgreSQL 全文 RRF 融合；接入 `/v1/rerank`（bge-reranker/DashScope 等），阈值/MMR/token 预算；检索测试展示初检/精排分数；检索评测（recall@k/MRR） | 混合检索对精确术语与同义查询均优于单一路；rerank 失败自动降级且记录 warning；检索测试可对比 vector/hybrid/rerank 结果；P95 延迟满足内网目标（如 <500ms，视数据量） |
| 阶段 4：数据标注 | **P2** | 标注任务/工作台/预标注/质检 | `annotation_project/task/item/record/qa` 表；任务/标签 Schema/分配/领取/草稿/提交/审核/仲裁 API；前端标注工作台；预标注 job 调用网关 Chat + JSON Schema 校验 + 置信度阈值/复核；金标抽检/双标/Kappa/返修报告 | 可创建分类/NER/QA 标注任务并分配；标注员保存/提交、审核/驳回流程可用；预标注可批量生成草稿并统计成本；一致性/Kappa/抽检报告导出正确；越权与审计生效 |
| 阶段 5：导出可靠性与对象存储 | **P2** | 导出 worker/MinIO 持久化/生命周期 | 导出任务迁移到 worker 队列（认领/心跳/重试/恢复/取消）；产物上传 MinIO 并记录 object_key/sha256/size/expires_at；预签名下载/权限校验；TTL 清理；指标与审计 | 重启后 running 任务可恢复或重试；多副本下载一致；预签名 URL 过期失效；导出失败可查原因并可重试；旧 `/exports/:id/download` 兼容 |

### 4.2 关键设计边界与复用建议

- **不要扩展 `experiment_data` 成数据集表**：它是实验血缘元数据记录（`data_version=dv-N`），不是数据集内容/版本实体；应新建 `dataset`/`dataset_version`，通过 `experiment_lineage` 增加 `dataset_version → experiment_data` 边并保留旧字段兼容。
- **先补对象存储客户端与权限**：Compose 已有 MinIO 与 `datasets` bucket，但 Go 服务当前只注入训练环境变量、无 S3 客户端/上传/预签名 API；数据集、知识库原件、导出产物都应统一走服务端对象存储封装（bucket/key 校验、大小/MIME 限制、SHA-256、项目前缀隔离），不要继续依赖容器内脚本直连上传。
- **Embedding/Rerank 走统一网关**：复用现有网关的 API Key/配额/限流/成本/日志/熔断体系，补 `/v1/embeddings`、`/v1/rerank` 与 Provider 能力注册；否则知识库/RAG 会另起一套鉴权与计费旁路。
- **向量存储 MVP 首选 pgvector**：项目已有 PostgreSQL，`CREATE EXTENSION vector` + `knowledge_chunk.embedding` + HNSW/IVFFlat + `tsv` GIN 可避免引入 Qdrant/Milvus 新基础设施；后续按规模抽象 `VectorStore` 接口切换。
- **JSONL/Parquet 选型**：Go 标准库可覆盖 CSV/JSONL；Parquet 读写需新增库（如 `parquet-go`/Arrow）或复用带 pyarrow 的容器任务，按项目约束先确认依赖审批；导出先用流式写入 MinIO，避免大文件全量进内存。
- **标注与数据集解耦**：标注项目引用 `dataset_version_id`（不可变快照），标注记录独立版本化；预标注调用网关而非在标注服务内直连厂商，保留模型/版本/成本可追溯。

---

## 5. 开源参考映射

| 能力 | 参考项目 | 可借鉴设计 | 对应本项目改造 |
| --- | --- | --- | --- |
| 数据集上传/预览/版本 | Hugging Face `datasets`、DVC、MLflow Dataset、Label Studio（数据集导入） | 内容寻址/版本快照、格式 loader（JSONL/CSV/Parquet）、Schema/统计、远程 URI 与本地缓存 | 阶段 1：`dataset`/`dataset_version` + MinIO `ObjectStore` + import worker + 预览/版本对比 |
| 数据清洗/导出转换 | DuckDB/httpfs、Apache Arrow、pyarrow、parquet-go、Hugging Face `datasets.map/filter` | 流式读取、列式 Parquet 写入、规则化 filter/map、分片与 schema 校验 | 阶段 1C/5：清洗 job 输出新版本；JSONL/Parquet 流式导出与 manifest |
| 知识库/切片/向量索引 | Dify Knowledge、LlamaIndex、RAGFlow、pgvector、Qdrant、Milvus | 文档解析/切片策略（长度/段落/标题/语义）、混合检索（向量+关键词）、rerank、引用溯源 | 阶段 2/3：`knowledge_*` 表 + pgvector/tsvector + ingestion worker + 检索服务 |
| 检索与重排 | LangChain/LlamaIndex retrievers、RAGFlow、bge-reranker、DashScope Rerank | 向量 TopK + BM25/FTS 融合（RRF）、cross-encoder 精排、阈值/MMR/token 预算 | 阶段 3：`/v1/rerank` + 混合检索管线 + 检索测试/评测 |
| 数据标注与质检 | Label Studio、Argilla、Prodigy、Snorkel | 标签 Schema、标注任务/工作台、预标注与复核队列、金标集/一致性（Kappa）/仲裁、返修审计 | 阶段 4：`annotation_*` 表 + 工作台 + 预标注 job + QA 报告 |
| 导出/对象存储 | MinIO Go SDK、AWS SDK S3、Temporal/worker 队列模式 | 分片上传/预签名 URL、对象生命周期、任务状态机/重试恢复、产物校验和 | 阶段 1/5：`ObjectStore` 封装、worker 化导出任务、MinIO 持久化与 TTL |

---

## 6. 测试现状与验证建议

**当前测试现状（只读核查）：**
- 已有测试聚焦实验元数据与现有归档导出：`internal/logic/experiment_flow_test.go`（`TestExperimentManagementFullFlow` 等）、`experiment_helpers_test.go`（`TestNormalizeExportFormat`、`TestCreateExportArchive`、路径/权重沙箱等）、`internal/store/experiment_test.go`（`TestExperimentDataCRUD`、`TestExportJobCRUD`、`TestExportMetadataJSON`）；网关/前端评测测试存在，但仅覆盖现有能力。
- 无数据集上传/预览/清洗/版本、知识库/切片/Embedding/检索、数据标注相关测试（对应代码不存在）；`go.mod` 无 Parquet/Arrow/向量/对象存储 SDK 依赖，导入这些能力时需补 mock 单测与集成测试。

**改造后建议验证：**
1. 后端：WSL `/home/<deploy-user>/goproject/src/base` 执行 `gofmt`、`go build ./...`、`go vet ./...`、`go test ./...`；前端 `web/` 执行 `npm test`、`vue-tsc --noEmit`（或项目脚本）、`npm run build`。
2. 数据集：依次上传 JSONL/CSV/Parquet 样本（含坏行/空文件/超大文件/重复上传）验证 Schema、统计、预览、错误定位与 SHA-256 去重；验证项目隔离、预签名过期、删除版本与审计；验证 `experiment_data` 绑定 `dataset_version_id` 后血缘边可查。
3. 清洗/导出：dry-run 与执行结果对比；清洗生成新版本不覆盖源版本；JSONL/Parquet 导出后用 Python `pyarrow`/标准库校验文件数、行数、schema、sha256 与源版本一致；MinIO 重连/重启导出任务恢复与 TTL 清理。
4. 知识库/检索（若落地）：上传 Markdown/PDF/TXT → 解析/切片数/Schema 正确 → ingestion 失败重试幂等 → 纯向量/混合检索 TopK 命中目标切片且返回引用 → 删除文档后检索不到 → 跨项目/KB 越权被拒；rerank 超时降级并记录 warning；指标口径正确。
5. 标注（若落地）：创建任务→分配标注员→领取锁定→草稿/提交→审核驳回→返修；预标注 JSON Schema 校验失败重试、阈值分支、成本归集；金标抽检与 Kappa 计算正确；无权限用户 403。
6. 兼容性回归：既有 `/api/v1/experiment-data`、`/api/v1/exports`、`ExperimentDataView`、`ExportsView` 行为与旧测试全部通过；新权限上线前完成角色-权限矩阵迁移与默认角色授权核对。

---

## 7. 结论

当前项目的“数据管理”实质上只是**实验元数据登记/血缘 + 模型与实验归档导出**：`ExperimentDataView`/`ExportsView` 可用，但百炼数据管理 5 项核心能力中：

- **数据集、知识库、检索策略、数据标注：缺失**（相邻能力只有训练容器内的合成 `.npz` 上传、MinIO 桶预留、DuckDuckGo 联网搜索、临时评测样本）；
- **数据导出：部分对齐**（仅模型/实验元数据归档 zip/tar/tar.gz，无 JSONL/Parquet 训练格式转换、无数据集行级导出、产物未落对象存储）。

建议优先按 **P1 数据集 MVP（含 JSONL/CSV/Parquet 上传、预览、版本、权限、MinIO 对象存储）+ P1 Embedding/Rerank API + P1 数据集 JSONL/Parquet 导出** 补齐数据底座，再按 **P2 清洗 → 知识库与切片/向量索引 → 混合检索/Rerank → 数据标注/预标注/质检 → 导出 worker 化与对象存储生命周期** 分阶段推进。本轮为只读源码调试，未修改代码、未执行构建或测试。

---

*报告生成：2026-12-28；仓库留档：`docs/project-audit/DATA_MANAGEMENT_DEBUG_REPORT_2026-12-28.md`。*