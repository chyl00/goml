# 机器学习实验与模型管理模块使用说明

> 版本：0.7.0 · 更新时间：2026-12-29 · 适用读者：研究生 / 算法工程师（无需开发背景）

本模块解决研究生日常实验中的三大核心痛点：**版本迭代混乱、权重难以追溯、变量控制困难**，并补齐**实验数据全链路血缘、反向查询与真实归档导出**能力。

> 事实源分工与删除联动清理约定见 [模型、权重与数据集：单一事实源与删除清理约定](asset-sources.md)：MLflow 管指标与注册状态，MinIO 管物理权重/数据集对象，平台 DB 管权限、版本索引与血缘。

---

## 1. 模块总览

| 子模块 | 解决的痛点 | 核心能力 |
|---|---|---|
| M1 模型版本管理 | 版本混乱、权重散落、消融变量手填易错 | 自动生成唯一 ID 与原子分配的 `vN` 版本、本地权重不可变归档 + SHA256、按批次/迭代/指标/消融组多维筛选、消融组自动基线与变量/指标对比、归档校验/缺失恢复 |
| M2 实验数据全链路关联 | 数据版本混淆、来源与模型关系说不清 | 自动生成 `dv-N` 数据版本、关联模型版本时自动补齐权重/超参数/批次、自动写入 `dataset / model_version / training_job / code → experiment_data` 关系映射、按任意维度反向查询、血缘视图 |
| M3 导出工具集 | 交付时手工拷权重、漏元数据 | 单条/批量导出模型版本、实验数据或混合批次；真实复制可读取权重并打包 `zip / tar / tar.gz`；自动附带 `metadata.json`、`relation_map.json`、超参数/训练环境/指标文件；支持自定义导出子目录与页面下载 |

---

## 2. 快速上手（界面操作）

### 2.1 准备工作：两个目录

后端用两个环境变量控制本地产物落盘位置（不配置时默认在系统临时目录，**重启可能被清理，正式使用建议配置到持久化目录**）：

| 环境变量 | 作用 | 默认值 |
|---|---|---|
| `MODEL_ARCHIVE_DIR` | 模型权重统一归档根目录 | `os.TempDir()/mini-compute-model-archive` |
| `EXPORT_ROOT_DIR` | 导出任务目录、归档包和自定义子目录的根目录 | `os.TempDir()/mini-compute-exports` |

示例（Linux/WSL 启动后端前）：

```bash
export MODEL_ARCHIVE_DIR=/data/ml-platform/model-archive
export EXPORT_ROOT_DIR=/data/ml-platform/exports
```

> 运行后端服务的用户必须对这两个目录有读写权限，且磁盘剩余空间足够存放权重与导出包。
>
> 列表接口在无数据时统一返回 `[]`（不再返回 `data: null`），前端可安全渲染空状态。

### 2.2 M1：注册模型版本与消融对比

进入页面「模型版本」（`/web/model-versions`）。

**第一次注册基线版本：**

1. 点击「注册版本」。
2. 必填 **模型名**（如 `gpr-net`）；**版本号留空**，后端自动生成 `v1`（同一模型后续自动 `v2`、`v3`…）。
3. **版本 ID 留空**即可，后端生成 `mv-时间戳-随机串`。
4. 填写**权重路径**：本地文件路径（如 `/data/ckpts/gpr_v1.pth`）会被自动复制到 `MODEL_ARCHIVE_DIR/gpr-net/v1-<哈希>/` 并记录 SHA256 与文件大小；`s3://`、`http(s)://`、`minio://` 记为外部引用 `external`；文件不存在或留空记为 `missing`（不阻塞注册，后续可点「归档」重试）。**已归档版本不可变**：源文件内容变化后重新归档会被 409 拒绝，需创建新的模型版本。
5. 填写**指标 JSON**（如 `{"accuracy":0.91,"psnr":31.2}`）与**超参数 JSON**（如 `{"lr":0.001,"batch_size":32}`）。
6. 如需做消融实验，填写同一个**消融组**名称（如 `lr-ablation`），并建议填写**实验批次**、**迭代次数**、**实验人**。
7. 点击确定。列表会显示权重归档状态（`archived` 绿色 / `external` 蓝色 / `missing` 橙色）。

**注册消融变体：**

- 再次点击「注册版本」，模型名、消融组与基线保持一致（如 `gpr-net` + `lr-ablation`），只修改超参数里的变量（如 `lr` 改为 `0.01`）。
- **消融变量差异留空**：后端自动以组内最早版本为基线，计算 `字段: 旧值 → 新值` 并保存到 `ablationVars`；也可手动填写覆盖。
- 若需要显式指定基线，可在 API 中传 `baselineVersionId`；页面默认使用自动基线。

**筛选与检索：**

- 列表上方支持按模型名、消融组、批次、实验人、归档状态筛选；
- 指标范围筛选需先填指标名（如 `accuracy`）再填最小/最大值；不填指标名只填范围会返回 422 错误并提示；
- 点击「刷新」重新加载最近 200 条；点击行内「归档」会校验已归档权重完整性，并尝试补归档 `missing` 权重或恢复缺失归档（已归档版本内容不可变，源文件变化会提示创建新版本）。

**消融对比：**

- 勾选一个带消融组的版本后点击工具栏「消融对比」，或在行内点击「对比」；
- 弹窗选择消融组后，自动显示基线版本（组内最早版本）及每个版本相对基线的**变量差异**、**指标增量**（当前 − 基线）和变化字段；
- 基线版本自身标记为「基线」，无相对差异。

### 2.3 M2：创建实验数据与查看血缘

进入页面「实验数据」（`/web/experiment-data`）。

**创建实验数据：**

1. 点击「创建实验数据」。
2. **数据 ID 与数据版本可留空**：后端自动生成 `ed-时间戳-随机串` 与 `dv-N`。
3. 填写**来源数据集**与**来源数据集版本**（如 `gpr-degraded` / `v2.1`），便于后续追溯。
4. 填写**关联模型版本 ID**（可先在模型版本列表复制 `id`）。关联成功后：
   - 权重路径留空 → 自动继承模型版本的归档权重路径（无归档则用原始权重路径）；
   - 超参数留空 → 自动继承模型版本的超参数；
   - 训练任务 ID、实验批次、实验人留空 → 自动从模型版本补齐。
5. 按需填写**训练环境 JSON**（如 `{"gpu":"RTX 5090 D","torch":"2.11+cu128"}`）、实验指标、代码版本（commit/tag）、说明。
6. 点击确定。后端自动写入关系映射边：
   - `dataset/<sourceDataset> --derived_from--> experiment_data/<id>`（metadata 带数据集版本与数据版本）
   - `model_version/<modelVersionId> --used_model--> experiment_data/<id>`
   - `training_job/<trainingJobId> --produced_by--> experiment_data/<id>`
   - `code/<codeVersion> --used_code--> experiment_data/<id>`

> 兼容说明：如果关联的 `modelVersionId` 暂时查不到（如历史数据或跨系统导入），记录仍会创建，只是无法自动补齐/嵌套模型信息；后续可通过编辑数据库补全关联。

**多维反向查询：**

列表上方筛选栏支持任意组合：

| 筛选 | 说明 |
|---|---|
| 关键字 | 模糊匹配数据 ID、数据版本、来源数据集、说明、模型版本 ID |
| 数据版本 | 精确匹配 `dv-N` 或历史版本号 |
| 来源数据集 | 模糊匹配（不区分大小写） |
| 模型版本 ID | 精确匹配 |
| 模型名 | 通过关联模型版本反向匹配（如查 `gpr-net` 参与的所有实验数据） |
| 批次 / 实验人 | 精确匹配 |
| 超参数范围 | 先填超参数名（如 `lr`），再填最小/最大数值（仅比较数值型超参数） |
| 指标范围 | 先填指标名（如 `psnr`），再填最小/最大数值（仅比较数值型指标） |

**血缘视图：**

点击行内「血缘」，弹窗展示：
- 实验数据基础信息（数据版本、来源数据集及版本、批次、训练任务、代码版本、超参数、指标、权重路径）；
- 关联模型版本完整信息（模型名、版本、消融组、权重归档状态与路径、超参数、指标）；
- 关系映射表（`derived_from` / `used_model` / `produced_by` / `used_code` 及元数据）；
- 同模型版本或同批次的关联实验数据列表，便于横向核对。

### 2.4 M3：导出与下载

页面「导出中心」（`/web/exports`）与模型版本/实验数据页的「导出」按钮共用同一套导出任务。

**创建导出：**

- 在模型版本页勾选一个或多个版本 → 选择 `zip/tar/tar.gz` → 点击「批量导出」；
- 在实验数据页勾选 → 点击「批量导出」；
- 或在导出中心点击「创建导出」，手动选择类型并粘贴目标 ID（逗号或换行分隔）：
  - `model_version`：模型版本 ID 列表；
  - `experiment_data`：实验数据 ID 列表；
  - `batch`：模型版本 ID 与实验数据 ID 混合列表。

**执行与下载：**

- 任务创建后状态为 `pending`，后台异步执行并依次变为 `running` → `completed` / `failed`；
- 导出中心在存在 `pending/running` 任务时每 3 秒自动静默刷新；失败任务会在状态列显示 `error` 原因；
- 状态为 `completed` 时点击「下载归档」，浏览器携带登录凭证下载归档文件（文件名 `<导出ID>.<扩展名>`）；
- 支持自定义**存储子目录**（`destPath`）：必须是 `EXPORT_ROOT_DIR` 下的相对路径（如 `batch-1227/gpr`），不允许 `../` 穿越或越界绝对路径；留空则保存在 `EXPORT_ROOT_DIR/<导出ID>/` 下；
- 若填写 `destPath`，归档文件与 `<导出ID>.metadata.json` 会同时复制到该子目录，`resultPath` 指向复制后的归档文件路径。

**导出包目录结构（解压后）：**

```
metadata.json                     # 完整元数据（schemaVersion=2.0）
relation_map.json                 # 实验数据关系映射表（数据版本 ↔ 数据集 ↔ 模型 ↔ 权重 ↔ 超参数 ↔ 批次/人员）
README.md                         # 导出包说明
weights/
  models/<模型名>/<版本>/<权重文件>        # 本地可读取的模型权重（自动复制）
  experiment-data/<数据版本>/<权重文件>    # 实验数据自带且可读取的本地权重
experiment-data/<数据版本>/
  hyperparams.json                # 该版本实验超参数
  training_env.json               # 训练环境
  metrics.json                    # 实验指标
```

**元数据关键字段说明：**

| 字段 | 说明 |
|---|---|
| `schemaVersion` | 元数据版本，当前 `2.0` |
| `type / exportId / targetIds / format / exportedAt` | 导出任务基本信息 |
| `summary` | 导出条目数、模型版本数、实验数据数、未找到的目标 ID 列表 |
| `items[]` | 按目标 ID 顺序排列的导出条目：模型版本或实验数据完整元数据，含 `weightIncluded / weightFile / weightNote` |
| `linkedModelVersions[]` | 实验数据导出时附带去重后的关联模型版本清单 |
| `relationMap[]` | 每份实验数据一行：数据版本、来源数据集及版本、模型版本 ID/模型名/版本、权重路径、超参数、训练环境、指标、批次、训练任务、代码版本、`lineage` 关系列表 |
| `archiveLayout` | 归档内文件布局说明 |

**权重包含规则：**

- 优先使用模型版本的**归档路径**（`weightArchivePath`），其次原始 `weightPath`；
- 仅当路径指向导出机本地真实可读文件时才会复制到 `weights/` 并标记 `weightIncluded=true`；
- `s3://` / `http(s)://` / `minio://` 等外部 URI 不会下载，仅保留路径引用与说明；
- 实验数据自身权重不可读时，若关联模型版本权重已包含，则复用模型权重并在 `weightNote` 中注明「复用关联模型版本权重」；
- 同一导出任务中找不到的目标 ID 不会导致失败，会记录在 `missingTargetIds`；但若所有目标都不存在，任务失败并给出原因。

---

## 3. API 接口说明

统一约定：

- Base URL：`http://<host>:8080/api/v1`；
- 请求/响应均为 JSON（下载接口成功时返回二进制流）；
- 鉴权：除登录/注册等公开接口外需携带 `Authorization: Bearer <token>`；
- 成功响应 envelope：`{"code":0,"message":"ok","data":...}`；
- 失败响应 envelope：`{"code":<业务码>,"message":"<可读错误>"}`，常见错误码：`400` 请求体/参数格式错误、`401` 未登录或 token 过期、`404` 资源不存在、`422` 业务参数校验失败（如重复版本、范围非法、导出路径越界、导出未完成）、`500` 服务内部错误。

### 3.1 模型版本管理

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/model-versions` | 注册模型版本（自动 ID/版本/归档/消融差异） |
| GET | `/model-versions` | 多维筛选模型版本列表 |
| GET | `/model-versions/:id` | 模型版本详情（兼容 `?id=`） |
| DELETE | `/model-versions/:id` | 删除平台模型版本（被推理服务或实验数据引用时 409；先删数据库索引，再清理归档权重/基线引用） |
| GET | `/model-versions/compare` | 消融实验组对比（`group` 必填） |
| GET | `/model-versions/ablation-groups` | 消融实验组摘要列表 |
| POST | `/model-versions/:id/archive` | 校验/补归档指定版本权重（已归档版本不可变） |

#### POST `/model-versions`

请求体（除 `modelName` 外均可选）：

```json
{
  "id": "可选，留空自动生成",
  "modelName": "gpr-net",
  "version": "可选，留空按模型自动生成 vN",
  "trainingJobId": "train-001",
  "weightPath": "/data/ckpts/gpr_v1.pth",
  "metrics": {"accuracy": 0.91, "psnr": 31.2},
  "hyperparams": {"lr": 0.001, "batch_size": 32},
  "ablationGroup": "lr-ablation",
  "ablationVars": "可选，留空自动相对基线计算",
  "baselineVersionId": "可选，显式指定基线版本 ID",
  "experimentBatch": "batch-1227",
  "iteration": 120,
  "experimenter": "cyl",
  "description": "baseline"
}
```

行为与响应：
- `data` 为创建后的完整模型版本对象（含 `id / version / weightArchivePath / weightSha256 / weightSize / archiveStatus / baselineVersionId / ablationVars / createdAt` 等）；
- 相同 `id` 重复提交幂等返回既有记录；
- 同一 `modelName + version` 已存在返回 `422`；
- 消融组内第二个及之后的版本自动以组内最早版本为基线，未传 `ablationVars` 时自动计算超参数差异。

#### GET `/model-versions`

查询参数（全部可选）：`modelName`、`ablationGroup`、`experimentBatch`、`experimenter`、`trainingJobId`、`archiveStatus`、`iterationMin`、`iterationMax`、`metricName`、`metricMin`、`metricMax`、`limit`（默认 50，上限 200）、`offset`。

约束：设置 `metricMin/metricMax` 时必须同时提供 `metricName`，且 `min <= max`；设置迭代区间时 `iterationMin <= iterationMax`；否则返回 `422`。指标范围仅匹配 JSON 指标中数值类型字段。

响应 `data`：模型版本数组，按创建时间倒序。

#### GET `/model-versions/compare?group=lr-ablation&limit=100`

响应示例：

```json
{
  "code": 0,
  "data": {
    "group": "lr-ablation",
    "baselineId": "mv-1",
    "baselineVersion": "v1",
    "versions": [{ "id": "mv-1", "modelName": "gpr-net", "version": "v1", "hyperparams": {"lr": 0.001} }],
    "diffs": [{ "field": "lr", "value1": 0.001, "value2": 0.01, "diff": "0.001 → 0.01" }],
    "comparisons": [
      {
        "versionId": "mv-1", "version": "v1", "isBaseline": true,
        "diffs": [], "metricDeltas": {}, "changedMetrics": []
      },
      {
        "versionId": "mv-2", "version": "v2", "isBaseline": false,
        "diffs": [{ "field": "lr", "value1": 0.001, "value2": 0.01, "diff": "0.001 → 0.01" }],
        "metricDeltas": { "psnr": 0.4 }, "changedMetrics": ["psnr"]
      }
    ]
  }
}
```

- `versions` 按创建时间升序；`baselineId/baselineVersion` 为组内最早版本；
- `comparisons` 为每个版本相对基线的超参数差异与数值指标增量（当前 − 基线）；
- `diffs` 保留相邻版本差异，兼容旧调用。

#### GET `/model-versions/ablation-groups?modelName=&limit=50`

响应 `data` 为消融组摘要数组：`group`、`modelName`、`versionCount`、`baselineVersionId`、`latestCreatedAt`。

#### POST `/model-versions/:id/archive`

重新读取该版本原始 `weightPath` 并归档，返回更新后的模型版本对象；版本不存在返回 `404`。

### 3.2 实验数据全链路关联

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/experiment-data` | 创建实验数据记录（自动版本/模型补齐/写入关系映射） |
| GET | `/experiment-data` | 多维反向查询实验数据列表 |
| GET | `/experiment-data/by-model?modelVersionId=` | 按模型版本反向查询 |
| GET | `/experiment-data/:id` | 实验数据详情（兼容 `?id=`，回填嵌套 `modelVersion`） |
| GET | `/experiment-data/:id/lineage` | 实验数据完整血缘与关系视图 |

#### POST `/experiment-data`

请求体（全部可选）：

```json
{
  "id": "可选，留空自动生成",
  "dataVersion": "可选，留空自动生成 dv-N",
  "sourceDataset": "gpr-degraded",
  "sourceDatasetVersion": "v2.1",
  "modelVersionId": "mv-1",
  "weightPath": "可选，留空继承关联模型版本",
  "hyperparams": {"lr": 0.001},
  "trainingEnv": {"gpu": "RTX 5090 D", "torch": "2.11+cu128"},
  "experimenter": "cyl",
  "metrics": {"psnr": 31.2},
  "experimentBatch": "batch-1227",
  "trainingJobId": "train-001",
  "codeVersion": "abc1234",
  "description": "first experiment"
}
```

行为：
- 缺省 ID / dataVersion 自动生成；相同 `id` 重复提交幂等返回既有记录；
- 关联模型版本存在时自动补齐空字段（权重路径优先模型归档路径、超参数、训练任务、批次、实验人）；
- 自动写入 `experiment_lineage` 关系边（同一来源/目标/关系幂等去重）；
- 返回创建后的完整实验数据对象（含嵌套 `modelVersion`）。

#### GET `/experiment-data`

查询参数（全部可选）：`dataVersion`、`sourceDataset`（模糊）、`sourceDatasetVersion`、`modelVersionId`、`modelName`、`experimenter`、`experimentBatch`、`trainingJobId`、`keyword`（多字段模糊）、`hyperparamName` + `hyperparamMin/hyperparamMax`、`metricName` + `metricMin/metricMax`、`limit`、`offset`。

约束：超参数/指标范围必须带对应名称且 `min <= max`，否则 `422`。响应 `data` 为实验数据数组（批量回填 `modelVersion`，避免 N+1）。

示例：

```bash
# 按模型名反向查实验
curl -H "Authorization: Bearer $TOKEN" \
  'http://localhost:8080/api/v1/experiment-data?modelName=gpr-net'

# 按超参数 lr ∈ [0.001, 0.01] 查实验
curl -H "Authorization: Bearer $TOKEN" \
  'http://localhost:8080/api/v1/experiment-data?hyperparamName=lr&hyperparamMin=0.001&hyperparamMax=0.01'
```

#### GET `/experiment-data/:id/lineage`

响应 `data` 结构：

```json
{
  "experimentData": { "id": "ed-1", "dataVersion": "dv-1", "...": "..." },
  "modelVersion": { "id": "mv-1", "modelName": "gpr-net", "version": "v1", "...": "..." },
  "relations": [
    { "id": 1, "sourceType": "dataset", "sourceId": "gpr-degraded", "targetType": "experiment_data", "targetId": "ed-1",
      "relation": "derived_from", "metadata": { "datasetVersion": "v2.1" }, "createdAt": "..." }
  ],
  "relatedData": [ { "id": "ed-2", "dataVersion": "dv-2", "experimentBatch": "batch-1227", "...": "..." } ]
}
```

`relations` 为指向该实验数据的关系映射边；`relatedData` 为同模型版本或同批次的关联实验数据（去重、排除自身）。

### 3.3 导出工具集

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/exports` | 创建导出任务（异步打包） |
| GET | `/exports` | 导出任务列表（按创建时间倒序） |
| GET | `/exports/:id` | 导出任务详情（兼容 `?id=`） |
| GET | `/exports/:id/download` | 下载已完成的导出归档（二进制流） |

#### POST `/exports`

请求体：

```json
{
  "id": "可选，[A-Za-z0-9_-]{1,64}，留空自动生成",
  "type": "model_version | experiment_data | batch",
  "targetIds": ["mv-1", "mv-2"],
  "format": "zip | tar | tar.gz（默认 zip，tgz 归一为 tar.gz）",
  "destPath": "可选，EXPORT_ROOT_DIR 下的相对子目录，如 batch-1227/gpr"
}
```

校验：
- `type` 非法、`targetIds` 为空、超过 200 个目标、`format` 不支持、`id` 不合法、`destPath` 越界（`..` 或导出根目录之外的绝对路径）均返回 `422`；
- 创建成功返回 `201` 与任务对象（初始状态 `pending`），后台 goroutine 异步执行并更新状态。

#### GET `/exports/:id/download`

- 仅当任务状态为 `completed` 且结果文件存在、位于 `EXPORT_ROOT_DIR` 内时可下载；
- 未完成返回 `422`；任务或归档文件不存在返回 `404`；
- 成功响应头：`Content-Type: application/octet-stream`、`Content-Disposition: attachment; filename="<导出ID>.<扩展名>"`、`X-Content-Type-Options: nosniff`，响应体为归档文件二进制。

curl 下载示例：

```bash
curl -H "Authorization: Bearer $TOKEN" -OJ \
  'http://localhost:8080/api/v1/exports/export-001/download'
```

---

## 4. 数据模型

| 表 | 用途 | 关键字段 |
|---|---|---|
| `model_version` | 模型版本 | `id PK`, `model_name`, `version`（UNIQUE 联合）, `training_job_id`, `weight_path`, `weight_archive_path`, `weight_sha256`, `weight_size`, `archive_status`, `metrics`, `hyperparams`, `ablation_group`, `ablation_vars`, `baseline_version_id`, `experiment_batch`, `iteration`, `experimenter`, `description`, `created_at` |
| `experiment_data` | 实验数据关联 | `id PK`, `data_version`, `source_dataset`, `source_dataset_version`, `model_version_id`, `weight_path`, `hyperparams`, `training_env`, `experimenter`, `metrics`, `experiment_batch`, `training_job_id`, `code_version`, `description`, `created_at` |
| `experiment_lineage` | 实验关系映射边 | `id BIGSERIAL PK`, `source_type`, `source_id`, `target_type`, `target_id`, `relation`, `metadata JSONB`, `created_at`；唯一约束 `(source_type, source_id, target_type, target_id, relation)` |
| `export_job` | 导出任务 | `id PK`, `type`, `target_ids JSONB`, `format`, `dest_path`, `status`, `result_path`, `error`, `created_at`, `updated_at` |

迁移文件：`migrations/026_model_version.sql`、`027_experiment_data.sql`、`028_export_job.sql`、`039_experiment_management.sql`（向后兼容，使用 `ADD COLUMN IF NOT EXISTS` / `CREATE TABLE IF NOT EXISTS`）。

---

## 5. 架构与数据流

```
POST /api/v1/model-versions
  ──> handler.ModelVersionCreateHandler
  ──> logic.ModelVersionLogic.Create
        ├─ 生成 ID / 自动 vN（store.NextModelVersionNumber）
        ├─ 消融组：查基线（store.GetAblationBaseline）+ 自动计算 ablationVars
        ├─ archiveModelWeight：复制本地权重到 MODEL_ARCHIVE_DIR + SHA256
        └─ store.CreateModelVersion（model_version）

GET /api/v1/model-versions（筛选/消融组/对比）
  ──> ModelVersionListHandler / AblationGroupsHandler / CompareHandler
  ──> ModelVersionLogic.ListFiltered / ListAblationGroups / CompareAblationGroup
  ──> store.ListModelVersionsFiltered / ListAblationGroups / ListModelVersionsByAblationGroup
  ──> 输出相对基线的 diffs + metricDeltas

POST /api/v1/experiment-data
  ──> ExperimentDataCreateHandler
  ──> ExperimentDataLogic.Create
        ├─ 自动生成 ID / dv-N（store.NextExperimentDataNumber）
        ├─ 关联模型版本：补齐权重路径/超参数/批次/人员
        ├─ store.CreateExperimentData（experiment_data）
        └─ store.CreateExperimentLineage（dataset/model_version/training_job/code 关系边）

GET /api/v1/experiment-data/:id/lineage
  ──> ExperimentDataLineageHandler
  ──> ExperimentDataLogic.Lineage
        ├─ Get + enrich（嵌套 modelVersion）
        ├─ store.ListExperimentLineage（关系边）
        └─ 同模型/同批次 relatedData

POST /api/v1/exports
  ──> ExportCreateHandler
  ──> ExportLogic.Create（校验 → store.SaveExportJob → 异步 executeExport）
        ├─ collectExportBundle：批量取模型版本/实验数据/关系边
        ├─ copyWeightIntoStaging：复制本地可读权重到打包暂存目录
        ├─ 生成 metadata.json / relation_map.json / README.md / hyperparams 等
        ├─ createExportArchive：zip / tar / tar.gz
        └─ 可选复制到 destPath → 更新 export_job（completed/failed + resultPath）

GET /api/v1/exports/:id/download
  ──> ExportDownloadHandler
  ──> ExportLogic.DownloadPath（状态/路径越界/文件存在校验）→ http.ServeFile
```

分层约束：`handler → logic → store → model`，`types` 仅承载请求/响应契约，`util` 为叶子包。

---

## 6. 常见问题与边界说明

1. **为什么权重状态是 `missing`？**
   本地权重路径在运行后端的那台机器上不存在（常见于路径写的是个人电脑路径而非服务器路径）。确认文件已放到后端可访问路径后，点击行内「归档」即可刷新；也可重新注册新版本。

2. **为什么导出包里没有权重文件，只有路径？**
   导出只会复制导出机本地可读文件。`s3://`、`http(s)://`、`minio://` 等外部 URI 仅记录引用；查看 `metadata.json` 的 `weightIncluded/weightNote` 可确认原因。若权重归档目录迁移了，请确认 `weightArchivePath` 指向的文件仍存在（或让源文件保持与登记 SHA256 一致后重新归档恢复）；源文件内容变化时需登记新的模型版本。

3. **自定义 `destPath` 怎么填？**
   填 `EXPORT_ROOT_DIR` 下的相对路径，如 `batch-1227/gpr-net`；不要填 `/tmp/...` 或包含 `..`，会被安全校验拒绝（422）。如果确实需要导出到别处，请修改 `EXPORT_ROOT_DIR` 或通过下载归档后自行保存。

4. **导出任务一直在 `pending/running`？**
   导出为进程内异步任务。服务重启时未完成的 `pending/running` 任务不会自动续跑（数据库中会保留旧状态），需要重新创建导出任务；`failed` 任务会展示具体错误原因。大批量权重导出耗时较长，请耐心等待页面自动刷新。

5. **为什么查询指标/超参数范围没有结果？**
   范围筛选仅匹配 JSON 中数值类型字段，且必须先填字段名；如果字段存成字符串（如 `"0.9"`），不会被命中。请确保注册时 JSON 中写数值而非字符串。

6. **消融基线可以改吗？**
   系统默认以组内最早创建的版本为基线；如需显式指定，可在创建版本 API 中传 `baselineVersionId`。对比接口始终按组内最早版本计算基线对比，`baselineVersionId` 字段保存了各版本记录的基线关系，便于追溯。

7. **数据/模型版本可以删除或修改吗？**
   数据集版本为追加式不可变快照，版本号由原子计数器分配（并发上传不会抢占同一版本号），`latestVersion` 只向更大版本推进；删除整个数据集时会清理 MinIO 对象前缀，但若仍有进行中的训练作业或实验数据版本引用会返回 409 拦截。
   平台模型版本自动版本号同样原子分配；支持 `DELETE /api/v1/model-versions/:id`：仍被推理服务或实验数据引用时返回 409；删除成功后清理 `MODEL_ARCHIVE_DIR` 内的归档权重、消融基线与版本记录（归档权重先校验完整性/不可变，数据库删除成功后再清理物理文件），不会删除 MLflow Run/Registry 记录或外部 s3/http 权重对象。
   实验数据版本 `dataVersion` 全局唯一（显式重复返回 409，自动 `dv-N` 并发安全）；来源填平台数据集 ID 时校验版本存在且状态为 `ready`，留空自动回填数据集最新版本。完整约定见 [asset-sources.md](asset-sources.md)。

8. **迁移与测试**
   - 迁移在后端启动时按文件名自动执行（`migrations/*.sql`）；
   - 本机无 Docker 时 store 集成测试会自动跳过，逻辑层纯函数测试（归档、差异、打包格式、导出路径安全等）会正常运行；
   - 前端类型检查与测试：在 `web/` 下执行 `./node_modules/.bin/vue-tsc -b && ./node_modules/.bin/vitest run && ./node_modules/.bin/vite build`；
   - 后端检查：`go build ./... && go vet ./internal/... && go test -race ./internal/... && go test ./tests/...`，架构门禁：`make arch-check`。

---

## 7. 变更摘要（相对旧版）

- 新增迁移 `039_experiment_management.sql`：模型版本归档/批次/迭代/基线字段、实验数据批次/训练任务/代码版本/数据集版本字段、`experiment_lineage` 关系表；
- 模型版本：自动 ID 与 `vN` 版本、本地权重归档 + SHA256、消融组自动基线与自动变量差异、自动指标增量、消融组摘要接口、重新归档接口；
- 实验数据：自动 ID 与 `dv-N`、关联模型自动补齐、自动写入关系映射边、多维筛选、嵌套模型版本回填、血缘接口；
- 导出：真实复制本地权重与打包 `zip/tar/tar.gz`、元数据/关系映射/超参数/环境/指标/README 生成、自定义导出子目录、下载接口、路径越界防护；
- 前端：三个页面升级筛选、行内操作、批量导出、消融对比弹窗、血缘弹窗、导出自动刷新与下载；
- 文档：本说明更新为 0.6.0。