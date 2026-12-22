# 阶段 B（Mini ML Platform）技术优化与架构升级方案

> 基线版本：commit `2ee119a`（TrainingJob CRD + Training Controller + PyTorch DDP + MLflow + MinIO）
> 文档定位：面向「AI Infra / ML Platform 工程师」求职的技术升级与包装执行方案

---

## 1. 结论摘要与前提校正

**前提事实核对（重要）**：当前仓库中**尚未包含**百炼（DashScope）、火山引擎方舟（Ark）或其他大模型厂商平台的实际集成代码、配置或密钥管理；现有阶段 B 是纯自建的 PyTorch + MLflow + MinIO 闭环（合成数据集 + MLP 小模型，kind 内 CPU DDP）。

因此本方案把「接入百炼、火山引擎等主流大模型平台」作为 **P0 必补能力**，而不是在已有能力上做增量优化；同时保持自建训练底座的技术深度，避免项目退化为"调 API 的壳"。

**一句话升级主线**：

> 从「自建 DDP 训练 + MLflow 实验追踪」升级为「**自建分布式训练 + 多厂商 LLM 统一接入/评测/托管微调 + Prompt/模型资产治理 + 成本与可靠性可观测**」的双平面 ML 平台。

**优先级结论**：

| 结论 | 内容 |
|---|---|
| 立即执行（P0） | 多厂商 LLM 接入层（百炼/火山 + OpenAI 兼容 + Mock）、LLM 评测任务与 Prompt 版本、密钥与成本治理、可观测补全、演示与项目包装、CI 质量门禁 |
| 差异化执行（P1） | 厂商托管微调任务编排（统一 TrainingJob 状态机）、数据/模型血缘与 Model Card、轻量工作流编排、真实模型/GPU 双轨验证、故障注入演练 |
| 暂缓/不采纳（P2） | kind 内 GPU Device Plugin 改造、完整 Airflow/Kubeflow/Argo 部署、自研大模型预训练、全量多租户计费、RAG/Agent 应用开发 |

---

## 2. 现状基线（commit 2ee119a）

**已具备**
- TrainingJob CRD + Training Controller：ConfigMap 训练配置、N×headless Service + N×worker Job、DDP（gloo/nccl）Gang all-or-nothing、失败清理
- PyTorch 训练项目：YAML 配置化、MinIO 数据集/Checkpoint/模型、断点续训、MLflow 参数/指标/模型记录、自动注册模型版本
- 平台 API：训练提交/查询/取消/重试/SSE 日志、MLflow 实验/Run/对比、Model Registry 注册/版本查询/阶段流转
- 基础设施：Compose 集成 MinIO（固定 IP .100）+ MLflow 2.17（PG backend + S3 artifacts）+ 4 个 bucket
- 运维：PG 状态机 + 事件留痕、Redis 队列/限流（阶段 A 复用）、`training_jobs_by_phase` 指标 + Grafana 第 11 面板、集成测试

**关键缺口（面试官会直接追问）**
1. **无任何大模型厂商平台集成**：与"基于百炼、火山引擎能力"的预期不符，Resume 上不能写多厂商接入
2. 数据/模型是玩具级（合成数据 + MLP），缺少真实 LLM 场景与质量指标
3. 缺少 B3 明确要求的「LLM 实验追踪与 Prompt 管理」；缺少 B4 工作流编排（Airflow / Pipeline）
4. 无 Token/成本/配额/预算治理；无厂商限流、降级、熔断、故障切换
5. 密钥以明文 env/ConfigMap 注入，无脱敏与 Secret 管理；dev 模式无鉴权覆盖演示
6. 无数据/模型血缘（dataset → run → checkpoint → model version → prompt version）
7. 仅在 kind CPU 单机验证；无 GPU 实测、无多节点 DDP、无大规模压测/故障注入证据
8. 缺少 OpenAPI、架构图更新、一键 demo、benchmark 报告、简历量化素材

---

## 3. 双重视角审视

### 3.1 资深面试官视角（技术深度 / 工程可信度）

| 维度 | 现状评分（10） | 加分项 | 扣分项 / 追问风险 | 目标分 |
|---|---:|---|---|---:|
| 产品设计 | 6.5 | 双状态机对账、幂等、TrainingJob 抽象清晰；训练/评测/模型资产有主线 | 缺少真实用户场景（LLM 评测/微调）；自建与厂商托管边界未定义；无配额/成本产品化设计 | 8.5 |
| 技术实现 | 7.0 | CRD + Controller、Gang 语义、DDP、Checkpoint 续训、MLflow 集成完整且真机跑通 | 无厂商适配层；无 LLM eval/prompt；Controller 缺少 fake-client 单测；无熔断/降级；密钥明文 | 9.0 |
| 演示亮点 | 5.5 | 单卡→DDP→续训→失败重试→模型注册闭环可复现 | 玩具模型不震撼；无多厂商模型对比/成本对比；无一键 demo 与可量化结果 | 8.5 |
| 项目包装 | 5.0 | README/架构图/测试/API 表较完整 | 无量化指标、无 OpenAPI、无 benchmark、无 ADR、无简历 STAR 素材；"百炼/火山"无法自圆其说 | 8.5 |

**面试官高频追问清单（必须准备深答）**
1. 为什么用 TrainingJob CRD 而不是直接创建 K8s Job？状态机与 CRD 谁是真相源？如何防脑裂？
2. Gang all-or-nothing 具体怎么实现？一个 worker 挂了其余 worker 怎么清理？重试时如何保证不重复训练？
3. DDP 与 FSDP/TP 的区别？gloo 与 nccl 的差异？为什么本地 kind 用 gloo？多机多卡还需要什么？
4. Checkpoint 保存/恢复如何保证一致性（epoch/optimizer/RNG/分布式 barrier）？
5. MLflow 的 backend store 与 artifact store 分别解决什么？为什么用 PG + S3 而不是本地文件？规模瓶颈在哪？
6. 多厂商 LLM 网关怎么做模型路由、超时重试、限流、熔断、故障降级？如何做 Token 精确计费与预算控制？
7. Prompt 版本与评测结果如何关联？如何避免评测污染与 judge 偏差？
8. 托管微调（百炼/火山）与自建训练如何统一状态机？厂商异步任务失败/超时怎么对齐？
9. API Key 如何管理？如何防止密钥进入日志、CRD、MLflow 参数？
10. 评测/训练数据存在 MinIO，如何做版本、校验和血缘追溯？

### 3.2 HR / 招聘决策视角（匹配度 / 简历转化）

- **目标岗位**：ML Platform 工程师、AI Infra 工程师（初级/中级）、云原生平台工程师
- **关键词缺口**：当前简历可写 K8s Operator、DDP、MLflow、Model Registry、MinIO；缺少「百炼/火山方舟/OpenAI 兼容网关、LLM 评测、Prompt 管理、Token 成本治理、模型路由/降级、数据血缘」等高匹配关键词
- **HR 关注点**：项目是否"能讲清楚业务价值 + 个人独立完成 + 可量化结果"；当前缺少从 0 到 1 的业务叙事与数据指标
- **风险点**：若声称集成百炼/火山但仓库无实现，背调/深挖会直接失分；必须"先落地、后包装"
- **包装原则**：所有简历数字必须可由仓库脚本/MLflow Run/Grafana 截图复现；区分「自建」与「厂商托管」贡献

---

## 4. 优化建议清单

> 成本刻度：S = 小（单模块改造 + 测试），M = 中（跨层改造 + 联调），L = 大（新子系统 + 外部依赖）
> 优先级：P0 = 本迭代必须完成；P1 = 形成差异化；P2 = 暂缓/不采纳

| 编号 | 优化方向 | 具体措施 | 预期收益 | 成本 | 优先级 | 决策 |
|---|---|---|---|---|---|---|
| A1 | 多厂商 LLM 统一接入 | Provider Registry + 适配器（百炼 DashScope / 火山方舟 Ark / OpenAI 兼容 / Mock），统一 chat/embedding/stream/usage/错误模型 | 补齐"百炼/火山集成"硬伤；可做模型对比、路由、降级 | M | P0 | **采纳** |
| A2 | LLM 实验追踪与 Prompt 管理 | Prompt 模板表 + 版本 API；`workload=llm-eval` 评测任务；数据集 JSONL 从 MinIO 读取；结果/Token/延迟/成本入 MLflow 并支持对比 | 补齐 B3 要求；形成"评测→选型→注册"产品闭环 | M | P0 | **采纳** |
| A3 | 成本与配额治理 | Token 计量、按 provider/model 计费、项目预算与配额、超限 429、Prometheus 成本/Token/延迟指标 + Grafana 面板 | 面试官最看重的"生产化"证据；可量化降本 | S–M | P0 | **采纳** |
| A4 | 密钥与安全治理 | 厂商密钥仅来自环境变量/K8s Secret；日志/CRD/MLflow 参数全链路脱敏；RBAC 增加 provider/prompt/audit 权限 | 消除明文密钥硬伤；安全面试加分 | S–M | P0 | **采纳** |
| A5 | 演示与项目包装 | `make demo` 一键闭环脚本；OpenAPI 文档；更新架构图与 README；benchmark 脚本；简历/面试 Q&A 素材 | 直接提升面试转化率与讲解效率 | S | P0 | **采纳** |
| A6 | 质量门禁 | Controller fake-client 单测；Provider/Mock 契约测试；E2E 脚本纳入 CI；race/覆盖率门禁 | 体现工程严谨，防回归 | M | P0 | **采纳** |
| B1 | 托管微调任务编排 | TrainingJob 扩展 `engine=local\|managed`；百炼/火山精调任务提交、轮询、状态映射、产物/接入点同步 MLflow + Model Registry | 强差异化：统一调度自建 DDP 与厂商托管微调 | L | P1 | **采纳（分步）** |
| B2 | 工作流编排（B4） | 优先复用现有 Task/TrainingJob 依赖 + 轻量 Pipeline 定义（数据准备→训练→评测→注册）；Airflow 作为可选对比/文档，不默认部署 | 覆盖 B4 交付；避免资源爆炸 | M | P1 | **部分采纳** |
| B3 | 数据/模型血缘治理 | dataset/training_job/run/checkpoint/model_version/prompt_version 关联表 + 血缘查询 API + Model Card | 高阶平台能力；可讲治理与可追溯 | M | P1 | **采纳** |
| B4 | 真实模型与 GPU 双轨 | 保留 kind CPU 小模型演示；增加真实 LLM 评测（百炼/火山）；本机 GTX 1660 6GB 跑 Qwen 小模型 LoRA/QLoRA（host docker `--gpus all`），kind 仅调度验证 | 消除"玩具项目"质疑；兼顾可复现性 | M | P1 | **部分采纳** |
| B5 | 容错与混沌演练 | Provider 5xx/429/超时 failover、熔断；worker/Controller 重启恢复；删除 Pod/断网/MLflow 故障注入脚本与结果记录 | 把"高可用"从口号变成证据 | S–M | P1 | **采纳** |
| B6 | 真实模型服务闭环 | Model Registry → 轻量样例推理（本地 ONNX/厂商 API 别名映射） | 增强"模型可用"叙事 | M | P1 | **暂缓（留给阶段 C）** |
| C1 | kind 内 GPU 调度 | Device Plugin + NVIDIA runtime + kind 重建 | 更贴近 GPU 平台 | L | P2 | **暂缓**（风险/收益比低，阶段 D 做） |
| C2 | 全量部署 Airflow/Kubeflow/Argo | 完整工作流/ML 平台套件 | 生态熟悉 | L | P2 | **不采纳**（资源与主线不符） |
| C3 | 自研大模型预训练/全量微调 | 从零训练或 7B 全参微调 | 算法叙事 | L | P2 | **不采纳**（算力不现实，定位平台工程） |
| C4 | RAG / Agent 应用 | 知识库问答、Agent 编排 | 应用层亮点 | M | P2 | **不采纳**（偏离阶段 B/C 主线） |
| C5 | 完整多租户计费系统 | 账单、发票、复杂配额 | 商业化 | L | P2 | **不采纳**（仅做简化 Token 预算/配额） |

---

## 5. 可行性评估与执行路径

### A1 多厂商 LLM 统一接入层（采纳，P0）

**可行性：高**。百炼与火山方舟均提供 OpenAI 兼容接口，可用同一 OpenAI-compatible 适配器覆盖，再以 provider 配置区分 baseURL、默认模型、计费单价、能力标签；另保留厂商原生适配器扩展点（便于后续托管微调）。无 API Key 时使用内置 Mock Provider 保证离线 CI 与演示可复现。

**执行路径**
1. 新增 `internal/llm`：`Provider` 接口（`Chat`、`ChatStream`、`Embeddings`、`ListModels` + 统一 `Usage`/`Error` 模型），`Registry` 按 provider/model alias 路由
2. 配置扩展 `configs/config.yml`：`llm.providers[]`（name、type、baseUrl、apiKeyEnv、models、单价、超时、权重、enabled）；密钥只从 env/K8s Secret 读取，API 返回脱敏视图
3. 实现适配器：`openai_compatible`（百炼 DashScope compatible-mode、火山方舟 v3、DeepSeek/Moonshot 等）、`mock`（支持延迟/错误/Token 统计注入，用于测试与故障注入）
4. 平台 API：`GET /api/v1/llm/providers`、`GET /api/v1/llm/models`、`POST /api/v1/llm/chat`（可选，用于连通性探活与演示）、`/api/v1/llm/models/:alias` 路由策略
5. 生产化：超时/重试（幂等请求 ID）/按 provider+model 限流/熔断/主备降级；每次调用产出统一事件（provider、model、latency、tokens、cost、finish_reason、error）
6. 单测 + 契约测试：`httptest` 模拟百炼/火山响应；Mock Provider 覆盖 429/5xx/超时；真实调用作为可选 `make smoke-llm`（需要环境变量密钥，不进入 CI 默认路径）

**风险与对策**：厂商接口/模型名变化 → 配置化模型目录 + 适配器隔离 + 响应解析容错；网络/额度 → Mock 默认可用，真实联调可跳过；密钥泄露 → 只读 env、日志脱敏测试。

### A2 LLM 评测任务与 Prompt 管理（采纳，P0）

**可行性：高**。评测不依赖 GPU，适合当前 7.6GB 内存环境；把 LLM 评测作为 TrainingJob 的 `workload` 类型，复用现有状态机、重试、日志、MLflow 与 MinIO 能力。

**执行路径**
1. 迁移 `015_platform_llm.sql`：`prompt_template`（name、version、template、variables、created_by）、`llm_eval_dataset`（可选，或仅 MinIO 对象引用+checksum）
2. Prompt API：创建/新版本/列表/查询，版本不可变；评测任务记录 `prompt_version` + `dataset_version(checksum)` + `model_alias`
3. 评测任务：TrainingJob spec 增加 `workload: train|llm-eval`；Controller 对 `llm-eval` 创建单个 Job 运行评测器（Go/Python 均可），数据从 MinIO 拉取 JSONL，调用平台统一 LLM 网关/Mock
4. 指标与产物：记录 `exact_match` / 规则分 / 可选 LLM-judge 分、`avg_latency_ms`、`p95_latency_ms`、`prompt_tokens`、`completion_tokens`、`cost`；产物保存每条样本结果 JSONL 与汇总；写入 MLflow Run（params：prompt_version、prompt_hash、dataset_checksum、provider/model、temperature；metrics 同上；artifact：结果与 prompt 快照）
5. 实验对比：复用/扩展 `GET /api/v1/experiments/:id/compare`，输出按 Run 对齐的质量/成本/延迟表；趋势图展示指标历史
6. 模型/配置注册：可将最优 Run 的模型别名或评测配置注册为 Model Version 元数据（为阶段 C 推理路由留接口）

**验收要点**：同一 Prompt 两版本可在 Qwen（百炼）与 Doubao（火山）上完成评测，MLflow 可对比；断网/Mock 下完整跑通；Prompt 版本不可变且可追溯到 Run。

### A3 成本与配额治理（采纳，P0）

**可行性：高**。统一在 Provider 调用出口采集 usage；平台侧维护 `llm_usage` 日志表与 Redis 预算计数器。

**执行路径**
1. 迁移增加 `llm_usage`（request_id、provider、model、prompt_tokens、completion_tokens、latency_ms、cost、project、run_id、created_at）与项目预算配置
2. 计费：模型目录配置单价（元/千 tokens），按响应 usage 计算；Mock Provider 也产生 usage 便于测试；对账误差验证
3. 配额：按项目/时间窗（日/月）预算检查，超限返回 429 并写审计；支持按 provider/model/项目维度限流
4. 指标：`llm_requests_total{provider,model,status}`、`llm_tokens_total{provider,model,type}`、`llm_cost_total`、`llm_latency_seconds`、`llm_fallback_total`；Grafana 新面板（成本、Token、延迟 P95、错误率、降级次数）

### A4 密钥与安全治理（采纳，P0）

**可行性：高**。执行路径：
- 密钥来源：环境变量（`.env` 不入库）/ K8s Secret，不进 CRD spec、ConfigMap、PG 明文、MLflow params；`GET /providers` 仅返回 `sk-***` 脱敏标识
- 统一日志中间件脱敏规则（`Authorization`、`api_key`、Token、Prompt 中敏感字段可配置脱敏）；增加单元测试断言日志不含密钥
- RBAC 扩展：管理员管理 provider/prompt；普通提交者只能使用已授权的 model alias；新增 provider/prompt/eval 操作写 `audit_log`
- 评测输出与 MinIO 对象做基础 PII/敏感词可选过滤（轻量规则即可，不做重型内容安全平台）

### A5 演示与项目包装（采纳，P0）

**可行性：高**。执行路径：
1. `scripts/demo.sh`（或 Makefile `make demo`）：检查依赖 → 启动 compose → 建桶/数据集 → 提交本地 DDP 训练 → 提交多厂商/ Mock LLM 评测 → 注册模型 → 触发一次 provider 故障降级 → 输出关键 API/MLflow Run/Grafana 地址与预期结果
2. 文档：更新 README（双平面架构图、厂商矩阵、API 表、成本/治理说明）；新增 `docs/openapi.yaml`（由路由/handler 手工维护或生成）；补充 `docs/adr/`（CRD 选型、Gang 设计、MLflow 架构、Provider 网关降级策略）
3. 量化证据：benchmark 脚本输出（提交→调度→运行 p95、DDP 2 worker 吞吐、网关额外延迟、Token 对账误差、故障切换成功率），结果写入 README/benchmark 报告
4. 求职素材：简历 3–4 条带占位符的量化 bullet（见第 9 节）；1 页项目介绍；10 个高频面试题标准答案提纲；3 分钟演示视频脚本

### A6 质量门禁（采纳，P0）

**可行性：中高**。执行路径：
- Controller 单测：`k8s.io/client-go` fake client / fake dynamic 验证：单卡创建资源、DDP N worker + Service、Gang 失败清理、任务恢复幂等、取消清理顺序
- Provider 契约测试：Mock HTTP server 返回厂商风格响应与错误码，验证统一错误映射、重试/降级/成本计算
- E2E：kind + Mock Provider 走通 `提交 → 运行 → MLflow → 注册`，作为 CI 可选 job（或定时/手动触发）
- 门禁：`gofmt -l`、`go vet`、`go test -race ./...`、新增包覆盖率阈值（如 `internal/llm`、新逻辑 ≥ 60%）

### B1 托管微调任务编排（采纳，分步，P1）

**可行性：中**。依赖真实厂商账号/API Key 与额度；厂商精调接口与状态枚举存在差异。采用「统一抽象 + 适配器 + Mock 先行 + 单厂商试点」降低风险。

**执行路径**
1. TrainingJob spec 增加 `engine: local|managed`、`provider`、`baseModel`、`datasetS3Uri`、`hyperParams`、`outputModelName`；状态机不变
2. `internal/llm/finetune` 定义统一接口：`Submit`/`Poll`/`Cancel`/`DescribeModelEndpoint`；先实现 `mock` 与一家真实厂商（百炼或火山其一）
3. 平台 dispatch 对 `engine=managed` 不创建 worker Job，而是调用厂商提交任务并记录外部 task ID；reconcile 轮询并映射状态到 PG/CRD（Pending/Running/Succeeded/Failed/Cancelled）
4. 成功后回填：外部模型/接入点 ID、注册到 Model Registry、写 MLflow Run（关联 dataset 版本、base model、超参、厂商任务 ID）；失败按退避重试（注意幂等，避免重复扣费：先查外部任务状态再决定重提）
5. 验收：Mock E2E 全状态覆盖；真实厂商小样本精调可选完成一次，记录成本上限并截图证据

**不采纳的部分**：不在阶段 B 自建厂商精调 SDK 之外的复杂编排（DAG/多阶段调参），交给 B2 或阶段 C。

### B2 工作流编排（部分采纳，P1）

**可行性：中**。当前主机 7.6GB 内存，完整 Airflow（webserver+ scheduler+metadata DB）会明显挤占资源；项目已有 Task 依赖（`DependsOn`）与 Cron/Template，可复用为轻量 Pipeline 能力。
- 采纳：新增 `Pipeline` 声明（或复用 Task 依赖 + 批量提交脚本）串起「数据准备 → 训练/评测 → 注册」；提供状态聚合与失败重试
- 部分采纳：提供 `deployments/airflow/` 可选 profile（极简 standalone 或仅文档/示例 DAG + KubernetesPodOperator 说明），不在默认 compose 启动
- 不采纳：默认部署 Kubeflow/Argo 全家桶

### B3 血缘与 Model Card（采纳，P1）

**可行性：中**。新增轻量元数据关联，不引入新图数据库：
- 迁移：`dataset_version`（bucket/key/sha256/rows/created_by）、`lineage_edge` 或直接在 run 标签/表中建立 `training_job → run → model_version` 关联
- API：`GET /api/v1/models/:name/versions/:version/lineage` 返回 dataset/checkpoint/run/training_job/prompt_version；`GET /api/v1/training-jobs/:id/lineage`
- Model Card：注册时生成 JSON/Markdown（基础模型、数据版本、指标、成本、限制说明），存 MinIO + 附件链接
- 收益：可讲"可追溯、可复现、可审计"，是 ML Platform 与传统任务平台的本质差异

### B4 真实模型与 GPU 双轨（部分采纳，P1）

**可行性：中**。
- 采纳：评测/对比使用真实 Qwen（百炼）与 Doubao（火山）；本机 GTX 1660 6GB 用 host Docker `--gpus all` 跑 Qwen 0.5B/1.5B 级 QLoRA/LoRA 小样本微调验证（不放进 kind，避免设备插件改造）；kind 内继续 CPU DDP 验证调度与状态机
- 暂缓：kind GPU Device Plugin / 多机 NCCL；放到阶段 D（GPU 调度平台）统一完成，当前在文档中说明边界
- 风险：6GB 显存对 1.5B QLoRA 仍紧张 → 优先 0.5B 模型 + 小 max_length + 梯度累积，先验证流程与指标记录而非模型效果

### B5 容错与混沌演练（采纳，P1）

**可行性：中**。执行路径：
- Provider 侧：Mock 注入 429/500/超时/慢响应，验证重试、退避、熔断、主备切换与 `llm_fallback_total`
- 平台侧：训练中删除 worker Pod / 杀死 Controller / 重启 API / 停 MLflow/MinIO，验证 PG↔CRD 对账恢复、Checkpoint 续训、无孤儿资源
- 产出 `docs/chaos-report.md` 或 benchmark 报告章节：场景、注入方式、系统表现、恢复指标

### B6 模型服务闭环（暂缓，留给阶段 C）

不在阶段 B 引入 vLLM/KServe 推理部署，避免范围膨胀；仅保留 Model Registry 到推理路由的元数据接口与模型别名映射。

### C1–C5（暂缓/不采纳）

- C1 kind GPU：需重建集群与 WSL NVIDIA runtime 适配，收益低于成本；阶段 D 再做
- C2 全套工作流平台：内存与复杂度不匹配；只做轻量编排 + 可选说明
- C3 大模型预训练/全参微调：本地算力不可行，项目定位是平台工程而非算法研究
- C4 RAG/Agent：属于应用层，偏离 ML Platform / 推理平台主线
- C5 完整多租户计费：只保留简化 Token 预算与配额即可满足面试叙事

---

## 6. 主流大模型平台能力利用矩阵

| 平台/协议 | 可发挥的平台特性 | 平台落地方式 | 备注 |
|---|---|---|---|
| 阿里云百炼 / DashScope | OpenAI 兼容推理接口、Qwen 文本/Embedding 模型、模型精调与部署任务、流式输出、按量计费 | 作为默认主 Provider：评测对比、Embedding 检索实验、托管微调试点、Token 成本核算 | 接口与模型名以官方最新文档为准，配置化模型目录 |
| 火山引擎方舟 / Ark | OpenAI 兼容 v3 接口、Doubao 系列模型、精调任务与推理接入点、批量/流式推理、独立计费 | 作为第二 Provider：跨厂商质量/延迟/成本对比、主备降级、托管微调第二试点 | 通过统一适配层隔离差异 |
| 其他 OpenAI 兼容平台（DeepSeek、Moonshot、智谱等） | 相同协议、不同模型与价格 | 仅需增加 provider 配置项即可纳入路由/评测 | 不写死厂商代码 |
| 本地 OpenAI 兼容服务（Ollama/vLLM，阶段 C） | 私有化、可离线 | 预留 provider type=`local-openai`，阶段 C 接 vLLM | 阶段 B 仅 Mock/可选 |
| 自建 PyTorch（现有） | DDP/Gang、Checkpoint 续训、自定义训练 | 保留为 `engine=local` 训练平面，与 LLM 评测/托管微调统一到 TrainingJob 状态机 | 现有核心资产 |

**设计原则**：平台不绑定单一厂商 SDK；核心域模型（TrainingJob / Run / ModelVersion / Prompt / Provider / Usage）自主可控，厂商能力通过适配器接入，便于演示"多厂商对比 + 故障切换 + 成本治理"。

---

## 7. 分阶段落地时间表（里程碑门禁）

> 以批次与出口门禁表示先后顺序，不绑定日历工期；每批完成后可独立演示与提交。

| 批次 | 主题 | 关键交付 | 出口验收门禁（Gate） |
|---|---|---|---|
| M0 | 现状纠偏 + 包装基线 | 本方案评审；OpenAPI 初版；一键 demo 脚本骨架；README 双平面架构更新；简历素材草稿 | 3 分钟 demo 可跑通现有闭环；所有材料对齐「已实现/规划中」表述，无虚假集成声明 |
| M1 | 多厂商接入 + 评测 + 治理 | A1 Provider 网关与 Mock；A2 Prompt 版本 + LLM 评测任务 + MLflow 对比；A3 Token/成本/配额 + Grafana；A4 密钥与脱敏；A6 单测/契约测试 | Mock E2E 通过；可选真实百炼/火山各 1 次评测 Run 成功；密钥泄露扫描通过；CI 全绿 |
| M2 | 差异化能力 | B1 托管微调适配（Mock + 1 家试点）；B3 血缘/Model Card；B4 host GPU 小模型微调演示；B5 故障注入脚本与报告 | 托管微调状态机 Mock 全状态通过（真实试点可选）；血缘 API 可从模型版本追溯到数据集；混沌演练全部恢复且无孤儿资源 |
| M3 | 工作流与求职闭环 | B2 轻量 Pipeline（数据→训练/评测→注册）；真实厂商对比数据与 benchmark；开放 API 文档/架构图/演示视频脚本；面试 Q&A 与简历定稿 | 一条命令跑完整 Pipeline；benchmark/演示证据齐全；3 轮模拟面试能讲清 10 个追问；简历所有数字可复现 |

---

## 8. 验收标准

### 8.1 功能验收

| 能力 | 验收标准（可执行判定） |
|---|---|
| Provider 网关 | 配置中同时存在 `bailian`、`volcengine_ark`（真实或 Mock）；`GET /providers` 脱敏展示；chat/embedding 调用返回统一 usage；Mock 下 429/5xx 触发重试与降级 |
| Prompt 管理 | Prompt 创建/新版本/查询；版本内容不可变；评测 Run 能反查 prompt 版本与 hash |
| LLM 评测 | 提交 `workload=llm-eval` 任务 → 状态 Pending→Running→Succeeded；MLflow 记录质量/延迟/Token/成本指标与结果 artifact；`compare` 返回多 Run 对齐表 |
| 成本与配额 | 每次调用写 `llm_usage`；成本与厂商 usage 误差在容差内（Mock 断言精确相等）；超预算返回 429 并写审计；Grafana 展示成本/Token/延迟/降级 |
| 密钥安全 | 日志/CRD/ConfigMap/MLflow params/API 响应中无明文密钥（自动化扫描断言）；支持从 K8s Secret 注入 |
| 托管微调（P1） | Mock 全状态覆盖；真实试点任务可在 PG/CRD/MLflow/Model Registry 中看到完整关联；重复提交幂等不重复扣费 |
| 血缘（P1） | 给定模型版本可查询 dataset 版本（sha256）、checkpoint URI、MLflow Run、TrainingJob、Prompt 版本；Model Card 可下载 |
| 故障恢复 | 删除 worker/重启 API/停 MLflow/MinIO/Provider 超时等场景全部按预期收敛，无孤儿 Job/Service/CRD，训练可从 Checkpoint 续训 |
| 阶段 A 不回归 | 原有任务 8 态状态机、并发限流、Cron/Template、审计、监控测试全部通过 |

### 8.2 非功能验收（建议目标）

- 网关自身额外开销（不含厂商耗时）p95 ≤ 20ms（本地 Mock 压测）
- Provider 主故障时降级成功率 100%（故障注入用例），熔断与恢复行为符合配置
- Token 对账：Mock 场景 100% 精确；真实厂商与响应 usage 对齐，无漏记/重复计费
- 资源清理：取消/失败/超时后关联 ReplicaSet/Pod/Service/ConfigMap/CRD 清理完成时间符合对账周期（≤ 2 个 reconcile tick）
- 测试：新增包关键路径单测覆盖 ≥ 60%；`go test -race ./...` 通过；CI 含 gofmt/vet/test/build
- 安全：密钥零泄露；敏感请求日志脱敏用例通过

### 8.3 演示与求职验收

- `make demo` 一条命令可复现：自建 DDP 训练 → MLflow/Model Registry → 多厂商/双模型 LLM 评测对比 → 成本/降级演示 → Grafana 面板
- 演示材料：更新架构图（双平面 + 厂商适配层 + 治理面）、README、OpenAPI、benchmark/混沌报告、3 分钟演示脚本
- 面试材料：10 个高频追问的 2 分钟标准回答；简历每条 bullet 均附"可复现证据路径"

---

## 9. 效果验证方法

### 9.1 自动化验证
1. **单元测试**：Provider 响应解析、usage/成本计算、重试/降级、配额、脱敏、Controller fake-client 调谐
2. **契约测试**：`httptest` 模拟百炼/火山成功/限流/5xx/流式/畸形响应
3. **集成测试**：PG/Redis/MinIO/MLflow 真容器 + Mock Provider 完整 API 流程
4. **E2E**：kind 集群跑 `train` 与 `llm-eval` 两类 TrainingJob（Mock），断言 MLflow Run、Model Registry、MinIO 对象与血缘 API

### 9.2 真实厂商验证（可选、受凭证与预算保护）
- 环境变量注入百炼/火山密钥，执行 `make smoke-llm`：各跑一次 chat + 一次小规模评测（限制 max_tokens/样本数），验证真实 usage、错误码、流式与延迟
- 保留证据：MLflow Run ID、对比表截图、Token/成本记录；在文档中注明运行的模型/时间/数据版本

### 9.3 故障注入与混沌验证
- 注入矩阵：Provider 429/500/超时/慢响应；MLflow 不可用；MinIO 不可用；删除训练 Pod；重启服务；删除 CRD/资源
- 判定：状态机最终一致、无孤儿资源、重试不重复计费、降级指标递增、恢复后业务继续、告警/日志可定位

### 9.4 性能与成本验证
- 网关压测：固定下游延迟下的 QPS / p50 / p95 / 错误率；对比直连厂商的额外开销
- 调度性能：提交→Pod 启动→终态各阶段耗时分布（基于事件时间戳）
- 成本对账：`llm_usage` 汇总 vs 模型单价×usage；预算拦截测试；Grafana 面板与 API 汇总一致

### 9.5 求职效果验证（人工）
- **模拟面试**：围绕第 3.1 节 10 个追问做 3 轮演练，能画出数据流/状态机/失败路径
- **项目包装评审**：按"业务问题→方案选型→实现细节→量化结果→不足与演进"核对简历与项目页；确保无夸大
- **可复现评审**：面试前从干净环境按 README 跑通 `make demo` 与测试命令

---

## 10. 风险清单与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| 无真实厂商 API Key/额度不足 | A1/B1 真实联调受阻 | Mock Provider 作为默认与 CI 路径；真实调用作为可选 smoke；方案与代码仍完整 |
| 厂商 API/SDK 变更 | 适配器失效 | 配置化模型目录 + 适配器隔离 + 契约测试 + 文档记录探测步骤 |
| 内存不足（7.6GB） | Airflow/MLflow/多服务争抢 | 不默认部署 Airflow；限制训练并发与资源 requests/limits；评测用轻量任务 |
| GPU 仅 6GB | 无法本地大模型微调 | 优先小模型 QLoRA + 厂商托管微调；GPU 调度留阶段 D |
| 范围膨胀 | 核心亮点被稀释 | 按 P0→P1 门禁推进；暂缓推理服务/RAG/全套工作流平台 |
| 包装与实现不一致 | 面试背调风险 | 所有简历数字与功能必须有脚本/Run/文档证据；明确区分已实现与规划 |

---

## 11. 简历与面试包装要点（模板）

> 以下 `<实测值>` 必须在 M1–M3 实测后填入，禁止编造。

- 设计并实现 Mini ML Platform：基于 K8s Operator（TrainingJob CRD + Controller）支持单卡与 DDP Gang 分布式训练，覆盖提交/重试/取消/断点续训全状态机，对账收敛 `<实测值>` 个任务无孤儿资源
- 集成 MLflow（PostgreSQL backend + MinIO artifact store）实现实验追踪与 Model Registry，自动记录参数/指标/产物并管理模型版本生命周期
- 构建多厂商 LLM 统一接入与评测层，兼容百炼 DashScope、火山方舟 Ark 与 OpenAI 协议，支持 Prompt 版本、多样本评测对比、Token 成本核算与主备降级，网关额外开销 p95 `<实测值>` ms
- 建立 Token 配额/预算与密钥安全治理，全链路日志脱敏；通过 `<实测值>` 个单测/契约/E2E 用例与故障注入演练
- 交付 OpenAPI、架构图、一键 demo 与 benchmark 报告，端到端闭环可 3 分钟演示复现

**面试叙述主线（STAR）**：现状痛点（训练/评测/模型资产分散、厂商 API 各异、成本不可控）→ 方案（双平面 + 统一状态机 + 厂商适配层 + 治理面）→ 实现（CRD/Controller、DDP、MLflow、MinIO、Provider 网关、降级/配额）→ 量化结果（可靠性/成本/延迟/测试）→ 反思（当前边界：单节点 GPU/阶段 C 推理路线）。
