# 阶段 B（Mini ML Platform）技术优化与架构升级方案（v2）

> 基线版本：commit `80eb2df`（TrainingJob CRD + Training Controller + PyTorch DDP + MLflow + MinIO + Pipeline 编排）
> 前提更新：阶段 C P0 已完成多厂商接入（`internal/provider` Registry：百炼 DashScope / 火山方舟 Ark / OpenAI 兼容 / 本地 vLLM / Mock；网关灰度/熔断/成本台账/评测门禁/API Key 治理），阶段 B 可直接复用该 Provider 层做 LLM 评测、托管微调与跨厂商对比。
> 文档定位：面向「AI Infra / ML Platform 工程师」求职的技术升级与包装执行方案
> 环境约束：本机 7.6GB 内存 / 6GB 显存（GTX 1660 SUPER），**只写代码与轻量本地测试，不默认新增常驻容器**；验证优先 `go build`、`go vet`、`httptest`、内存 fake、client-go fake client。

---

## 1. 结论摘要与前提校正

**前提事实核对（相对 v1 方案的变化）**：v1 方案（commit `80eb2df`）撰写时仓库尚无百炼/火山集成；当前阶段 C P0 已落地统一 Provider Registry 与推理网关治理。因此 v1 中 A1「多厂商 LLM 统一接入」已由阶段 C 完成，阶段 B 的优化重心调整为：

1. **把 LLM 评测做成一等 TrainingJob 工作负载**（`workload=llm-eval`），复用阶段 B 状态机/重试/日志/MLflow/MinIO，评测流量走阶段 C 的统一 Provider 网关，实现「本地 vLLM vs 百炼 Qwen vs 火山 Doubao」跨厂商质量/延迟/成本对比；
2. **Prompt 版本管理**（`prompt_template` 表 + 不可变版本 API），评测 Run 可反查 prompt 版本与 hash，补齐 v1 方案 B3 明确要求的「LLM 实验追踪与 Prompt 管理」；
3. **托管微调统一编排**（`engine=local|managed`），百炼/火山精调任务纳入同一 TrainingJob 状态机，产物/接入点回填 MLflow + Model Registry，形成「自建 DDP 与厂商托管微调」双引擎叙事；
4. **数据/模型血缘与 Model Card**（dataset → run → checkpoint → model version → prompt version 关联链 + 血缘查询 API）；
5. **真实模型 GPU 双轨**（host GPU 跑 Qwen 0.5B 级 QLoRA，kind 内继续 CPU DDP 验证调度），消除「玩具模型」质疑；
6. **演示/文档/求职包装闭环**（一键 demo、OpenAPI、ADR、benchmark、混沌报告、简历 STAR）。

**一句话升级主线**：

> 从「自建 DDP 训练 + MLflow 实验追踪」升级为「**自建分布式训练 + 多厂商 LLM 评测/Prompt 治理/托管微调统一编排 + 数据模型血缘 + 成本可观测**」的双引擎 ML 平台，并与阶段 C 推理平台串成「训练 → 注册 → 评测门禁 → 灰度发布」完整 MLOps 闭环。

**优先级结论**：

| 结论 | 内容 |
|---|---|
| 立即执行（P0） | LLM 评测工作负载（复用 Provider 网关）、Prompt 版本管理、血缘与 Model Card、密钥/成本治理补全、Controller fake-client 单测、演示与文档包装 |
| 差异化执行（P1） | 托管微调统一状态机（百炼/火山精调）、host GPU QLoRA 双轨验证、故障注入演练、轻量 Pipeline 增强 |
| 暂缓/不采纳（P2） | kind GPU Device Plugin、全量 Airflow/Kubeflow/Argo 部署、自研大模型预训练/全参微调、RAG/Agent 应用、完整多租户计费 |

---

## 2. 现状基线（commit 80eb2df + 阶段 C P0 未提交改动）

**已具备（阶段 B 自建训练平面）**
- TrainingJob CRD + Training Controller：ConfigMap 训练配置、N×headless Service + N×worker Job、DDP（gloo/nccl）Gang all-or-nothing、失败清理、checkpoint 续训、5s PG↔CRD 对账循环 + `training_job_event` 留痕
- PyTorch 训练项目：YAML 配置化、MinIO 数据集/Checkpoint/模型、断点续训、MLflow 参数/指标/模型记录、自动注册模型版本
- 平台 API：训练提交/查询/取消/重试/SSE 日志、MLflow 实验/Run/对比、Model Registry 注册/版本查询/阶段流转
- B4 Pipeline 编排：`training_pipeline` + `pipeline_step`，数据准备 → 训练 → 评估（val_accuracy 门槛）→ 注册四步顺序驱动
- 基础设施：Compose 集成 MinIO（固定 IP .100）+ MLflow 2.17（PG backend + S3 artifacts）+ 4 个 bucket；PG 状态机 + 事件留痕、Redis 队列/限流（阶段 A 复用）、`training_jobs_by_phase` 指标 + Grafana 面板

**已具备（阶段 C P0，阶段 B 可复用的厂商能力）**
- Provider Registry（`internal/provider`）：百炼/火山/OpenAI 兼容/本地 vLLM/Mock 统一目录，密钥仅 env 解析、API 脱敏、熔断器、Mock 上游（可注入延迟/错误/Token）
- 网关治理：API Key 哈希存储 + 项目/模型白名单 + RPM/TPM/Token 预算配额、灰度/Canary 自动回滚、`inference_usage` 成本台账、`inference_evaluation` 评测表 + MLflow 归档、Model Registry→推理部署血缘（`model_version_ref`/`source_run_id` + Release/Rollback/Deploy/Lineage API）

**关键缺口（面试官会直接追问）**
1. **LLM 评测未平台化**：没有 `workload=llm-eval` TrainingJob，评测无法复用状态机/重试/日志/MLflow；跨厂商对比只能手工 curl
2. **无 Prompt 版本管理**：prompt 是散落的字符串，评测结果无法追溯到 prompt 版本/hash，不满足 v1 方案 B3 要求
3. **托管微调未编排**：百炼/火山精调是外部手工操作，与 TrainingJob 状态机割裂，无法讲「统一调度自建与厂商托管」
4. **无血缘链**：dataset → run → checkpoint → model version → prompt version 无关联表/查询 API，「可追溯/可复现」无证据
5. **模型仍是玩具级**：合成数据 + MLP，无真实 LLM 场景质量指标；GPU 未实测（仅 kind CPU）
6. **Controller 缺 fake-client 单测**：Gang 清理/恢复幂等/取消顺序等关键路径无自动化证据
7. **密钥治理不完整**：训练侧密钥仍走明文 env；评测/微调调用厂商的密钥路径未统一收敛到 Provider Registry
8. **包装缺失**：无 OpenAPI、架构图未含双引擎+厂商适配层、无 benchmark/混沌报告、无一键 demo、简历无量化素材

---

## 3. 双重视角审视

### 3.1 资深面试官视角（技术深度 / 工程可信度）

| 维度 | 现状评分（10） | 加分项 | 扣分项 / 追问风险 | 目标分 |
|---|---:|---|---|---|
| 产品设计 | 7.0 | TrainingJob 抽象清晰、双状态机对账幂等、Pipeline 四步编排有主线；阶段 C 已补多厂商供给与治理面 | LLM 评测/Prompt 未产品化；托管微调与自建训练边界未统一；无配额/成本产品化设计；血缘缺失 | 8.8 |
| 技术实现 | 7.5 | CRD + Gang DDP、Checkpoint 续训、MLflow(PG+S3) 集成完整且真机跑通；Provider Registry/熔断/灰度已落地 | Controller 缺 fake-client 单测；评测未走统一网关；托管微调未编排；训练侧密钥明文 | 9.0 |
| 演示亮点 | 6.0 | 单卡→DDP→续训→失败重试→模型注册→流水线闭环可复现；跨厂商评测/灰度/成本已有网关能力 | 玩具模型不震撼；无「评测门禁拦住 bad model」的戏剧性演示；无一键 demo 与量化结果 | 8.8 |
| 项目包装 | 6.0 | README/架构图/测试/API 表较完整；阶段 C 已补治理叙事 | 无量化指标、无 OpenAPI、无 benchmark、无 ADR、无简历 STAR；「百炼/火山集成」目前挂在阶段 C，阶段 B 侧无 LLM 叙事 | 8.8 |

**面试官高频追问清单（必须准备深答）**
1. 为什么用 TrainingJob CRD 而不是直接创建 K8s Job？状态机与 CRD 谁是真相源？如何防脑裂？
2. Gang all-or-nothing 具体怎么实现？一个 worker 挂了其余 worker 怎么清理？重试时如何保证不重复训练？
3. DDP 与 FSDP/TP 的区别？gloo 与 nccl 的差异？为什么本地 kind 用 gloo？多机多卡还需要什么？
4. Checkpoint 保存/恢复如何保证一致性（epoch/optimizer/RNG/分布式 barrier）？
5. MLflow 的 backend store 与 artifact store 分别解决什么？为什么用 PG + S3 而不是本地文件？规模瓶颈在哪？
6. LLM 评测任务如何复用 TrainingJob 状态机？评测流量为什么必须走统一 Provider 网关而不是评测器直连厂商？跨厂商对比如何保证公平（同 prompt 版本、同数据集 checksum、同温度）？
7. Prompt 版本不可变如何保证？评测 Run 如何反查 prompt 版本与 hash？版本回退/废弃如何处理？
8. 托管微调（百炼/火山）与自建训练如何统一状态机？厂商异步任务失败/超时怎么对齐？重复提交如何避免重复扣费？
9. API Key 如何管理？如何防止密钥进入日志、CRD、MLflow 参数、评测产物？
10. 评测/训练数据存在 MinIO，如何做版本、校验和血缘追溯？
11. 评测门禁与阶段 C 灰度发布如何联动？bad model 在哪一层被拦住？
12. 血缘链（dataset→run→checkpoint→model version→prompt version）如何查询与展示？Model Card 内容从哪来？

### 3.2 HR / 招聘决策视角（匹配度 / 简历转化）

- **目标岗位**：ML Platform 工程师、AI Infra 工程师（初级/中级）、云原生平台工程师、LLM 应用基础设施工程师
- **高匹配关键词（当前已可写）**：K8s Operator（CRD/Controller）、PyTorch DDP、Gang 调度、Checkpoint 续训、MLflow（PG backend + S3 artifact）、Model Registry、MinIO、Pipeline 编排、Prometheus/Grafana
- **高匹配关键词（升级后补齐）**：LLM 评测任务编排、Prompt 版本管理、多厂商评测对比（百炼 Qwen / 火山 Doubao）、托管微调统一状态机、数据/模型血缘、Model Card、GPU QLoRA 微调、故障注入演练
- **HR 关注点**：项目是否「能讲清业务价值 + 个人主导 + 有量化结果」；当前缺少 LLM 场景叙事与从训练到上线的完整闭环证据
- **风险点**：阶段 C 的厂商集成代码尚未提交，简历表述需等提交后再写「已集成」；阶段 B 侧若无 LLM 评测落地，「百炼/火山」叙事只挂在推理侧，ML Platform 岗位匹配度打折
- **包装原则**：
  - 明确区分「自建训练平面」「厂商托管平面」「统一治理面」三部分贡献
  - 所有 `<实测值>` 必须来自仓库脚本、MLflow Run、Prometheus 查询或真实厂商 smoke 记录
  - 受本机资源限制，强调「代码级设计 + Mock 契约测试 + 可选云 API」验证方式，不虚构大规模压测

---

## 4. 优化建议清单

> 成本刻度：S = 小（单模块改造 + 测试），M = 中（跨层改造 + 联调），L = 大（新子系统 + 外部依赖）
> 优先级：P0 = 本迭代必须完成；P1 = 形成差异化；P2 = 暂缓/不采纳
> 环境约束：不默认新增常驻容器；复用现有 Go 进程/PG/Redis/MinIO/MLflow，外部厂商能力以配置 + env 密钥接入

| 编号 | 优化方向 | 具体措施 | 预期收益 | 成本 | 优先级 | 决策 |
|---|---|---|---|---|---|---|
| A1 | LLM 评测工作负载平台化 | TrainingJob 增加 `workload: train\|llm-eval`；`llm-eval` 由 Controller 创建单 Job 运行评测器，数据集 JSONL 从 MinIO 拉取，调用统一 Provider 网关（内部 HTTP 走 `/v1/chat/completions`）或进程内 Registry；指标（规则分/LLM-judge、TTFT/TPOT、Token、成本、错误率）写 MLflow Run + 结果 JSONL 入 MinIO | LLM 评测复用状态机/重试/日志/MLflow；跨厂商对比公平可复现；补齐 ML Platform 核心叙事 | M | P0 | **采纳** |
| A2 | Prompt 版本管理 | migration `018_prompt_lineage.sql`：`prompt_template`（name、version、template、variables、checksum、created_by，版本不可变）；Prompt API（创建/新版本/列表/查询）；评测任务记录 prompt_version + dataset_checksum + model_alias | 评测结果可追溯到 prompt 版本与 hash；满足 v1 方案 B3 明确要求 | S–M | P0 | **采纳** |
| A3 | 数据/模型血缘与 Model Card | migration 扩展 `dataset_version`（bucket/key/sha256/rows）、`lineage_edge`（run→model_version、job→run、dataset→job、prompt→eval）；`GET /api/v1/models/:name/versions/:version/lineage`、`GET /api/v1/training-jobs/:id/lineage`；注册时生成 Model Card（基础模型、数据版本、指标、成本、限制）存 MinIO | 「可追溯、可复现、可审计」证据；ML Platform 与传统任务平台的本质差异 | M | P0 | **采纳** |
| A4 | 密钥与成本治理补全 | 训练/评测/微调统一收敛到 Provider Registry 密钥解析（env/K8s Secret）；日志/CRD/MLflow params/评测产物全链路脱敏 + 单测断言；评测与微调调用纳入 `inference_usage` 台账；项目预算超限 429 | 消除明文密钥硬伤；训练+推理统一成本视图；安全面试加分 | S–M | P0 | **采纳** |
| A5 | Controller fake-client 单测与质量门禁 | client-go fake clientset/dynamic 验证：单卡资源创建、DDP N worker + headless Service、Gang 失败清理、取消清理顺序、任务恢复幂等、reconcile 幂等；`gofmt -l`、`go vet`、`go test -race ./...`、新增包覆盖率 ≥ 60% | 关键路径自动化证据；防回归；工程严谨度 | M | P0 | **采纳** |
| A6 | 演示与项目包装 | `make demo-b` 一键脚本（kind 可选 + 无容器 Mock 路径：提交训练 → LLM 评测对比 → 注册 → 血缘查询）；更新架构图（双引擎 + 厂商适配层 + 治理面）；`docs/openapi.yaml`；ADR（CRD 选型、Gang 设计、MLflow 架构、Provider 适配层、评测门禁）；benchmark 脚本；简历 STAR 与 12 个追问标准答案 | 直接提升面试转化率与讲解效率 | S–M | P0 | **采纳** |
| B1 | 托管微调统一编排 | TrainingJob spec 增加 `engine: local\|managed`、`provider`、`baseModel`、`datasetS3Uri`、`hyperParams`、`outputModelName`；`internal/llm/finetune` 统一接口 `Submit/Poll/Cancel/DescribeEndpoint`；先 Mock 全状态 + 百炼或火山一家试点；成功回填 Model Registry + MLflow Run（关联 dataset 版本、base model、超参、厂商任务 ID）；幂等防重复扣费 | 强差异化：统一调度自建 DDP 与厂商托管微调；「百炼/火山能力」从推理侧延伸到训练侧 | L | P1 | **采纳（分步）** |
| B2 | host GPU QLoRA 双轨验证 | host Docker `--gpus all` 跑 Qwen 0.5B 级 QLoRA 小样本微调（训练镜像扩展 LoRA recipe），记录显存/吞吐/效果；kind 内继续 CPU DDP 验证调度与状态机；kind GPU Device Plugin 留阶段 D | 消除「玩具项目」质疑；兼顾可复现性 | M | P1 | **部分采纳** |
| B3 | 故障注入与混沌演练 | Mock Provider 注入 429/5xx/超时/慢响应验证评测降级；删除训练 worker Pod / 重启 API / 停 MLflow/MinIO 验证 PG↔CRD 对账恢复、Checkpoint 续训、无孤儿资源；输出 `docs/chaos-report.md` | 「高可用」从口号变成证据 | S–M | P1 | **采纳** |
| B4 | Pipeline 增强与阶段 C 联动 | Pipeline 注册步骤成功后联动阶段 C `DeployModelVersion`（写 `model_version_ref`）；评测步骤产出作为阶段 C canary 门禁输入；Pipeline 支持失败步骤级重试 | 训练→注册→评测→发布全链路闭环叙事 | S–M | P1 | **采纳** |
| C1 | kind GPU Device Plugin / GPU Operator | kind 集群内 GPU 调度与设备插件改造 | 更贴近 GPU 集群 | L | P2 | **暂缓**（阶段 D；当前资源不允许） |
| C2 | 全量部署 Airflow/Kubeflow/Argo | 完整工作流/ML 平台套件 | 生态熟悉 | L | P2 | **不采纳**（7.6GB 内存不允许，仅写对比 ADR） |
| C3 | 自研大模型预训练/全参微调 | 从零训练或 7B 全参微调 | 算法叙事 | L | P2 | **不采纳**（算力不现实，定位平台工程） |
| C4 | RAG / Agent 应用 | 知识库问答、Agent 编排 | 应用层亮点 | M | P2 | **不采纳**（偏离 ML Platform 主线） |
| C5 | 完整多租户计费系统 | 账单、发票、复杂配额 | 商业化展示 | L | P2 | **不采纳**（复用阶段 C 简化 Token 预算与 API 即可） |

---

## 5. 可行性评估与执行路径

### A1 LLM 评测工作负载平台化（采纳，P0，可行性：高）

**可行性**：评测不依赖 GPU，7.6GB 内存环境完全可行；Provider Registry 已就绪，评测器只需按模型别名调用统一入口（内部 HTTP 或进程内 `provider.Registry` + `gateway` 路由逻辑），天然获得熔断/降级/成本台账/审计。无厂商密钥时 Mock Provider 保证离线 CI 与演示可复现。

**执行路径**
1. 迁移 `018_prompt_lineage.sql`：`prompt_template`、`dataset_version`、`lineage_edge`（见 A2/A3）
2. TrainingJob spec 增加 `workload: train|llm-eval`（默认 train，向后兼容）；`llm-eval` 时 `workers=1`、`gpu_per_worker=0`
3. Controller 对 `llload=llm-eval` 创建单个评测 Job（复用训练镜像 + 评测入口脚本），挂载 ConfigMap（模型别名、prompt 版本、数据集 S3 URI、温度、max_tokens、样本数上限）
4. 评测器（Go 或 Python）：从 MinIO 拉 JSONL（prompt/expected/rubric），逐样本调用统一 Provider 网关，记录规则分（exact match/关键词/正则）、可选 LLM-judge 分、TTFT/TPOT、prompt/completion tokens、成本、错误；产物（逐样本结果 JSONL + 汇总）写 MinIO
5. 指标写 MLflow Run：params（prompt_version、prompt_hash、dataset_checksum、provider/model、temperature）、metrics（pass_rate、avg/p95 latency、tokens、cost）、artifact（结果 + prompt 快照）
6. 实验对比：复用 `GET /api/v1/experiments/:id/compare`，输出多 Run 对齐的质量/成本/延迟表
7. 与阶段 C 联动：评测汇总可写入 `inference_evaluation` 表并作为 canary 门禁输入

**风险与对策**：评测器直连厂商会绕过治理 → 强制走统一网关/Registry；厂商模型名变化 → 模型目录配置化；评测污染 → 数据集 checksum + prompt 版本固化进 Run params。

### A2 Prompt 版本管理（采纳，P0，可行性：高）

**执行路径**
1. `prompt_template` 表：name、version（自增不可变）、template、variables、checksum（sha256）、created_by、created_at；同一 name 允许多版本，版本内容创建后不可修改（更新 = 新版本）
2. API：`POST /api/v1/prompts`（创建/新版本）、`GET /api/v1/prompts?name=`、`GET /api/v1/prompts/:name/versions/:version`
3. 评测任务必填 `promptVersion`（或按 name 取最新），落 `training_job.prompt_version_id` + 快照 hash；Run params 记录 prompt_hash
4. 单测：版本不可变（更新返回 409 或新版本）、hash 稳定、评测 Run 可反查

### A3 数据/模型血缘与 Model Card（采纳，P0，可行性：中高）

**执行路径**
1. `dataset_version`：bucket、key、sha256、rows、created_by（数据准备步骤产出时登记）
2. `lineage_edge`：edge_type（dataset→job、job→run、run→model_version、prompt→eval_run、job→eval_run）+ 两侧实体引用
3. API：`GET /api/v1/models/:name/versions/:version/lineage` 返回 dataset 版本（sha256）、checkpoint URI、MLflow Run、TrainingJob、Prompt 版本；`GET /api/v1/training-jobs/:id/lineage`
4. Model Card：注册模型版本时生成 JSON/Markdown（基础模型、数据版本、指标、成本、限制说明），存 MinIO + Model Registry description 链接
5. 验收：给定模型版本可一路追溯到数据集 checksum 与 prompt 版本；Model Card 可下载

### A4 密钥与成本治理补全（采纳，P0，可行性：高）

**执行路径**
1. 训练/评测/微调的厂商密钥统一走 `provider.resolveKey`（env/K8s Secret），禁止明文进 CRD spec/ConfigMap/PG/MLflow params
2. 日志中间件脱敏规则（Authorization、api_key、Token、评测 prompt 中敏感字段）+ 单测断言日志不含密钥
3. 评测/微调调用纳入 `inference_usage` 台账（复用阶段 C `SaveInferenceUsage`），训练+推理统一成本视图
4. RBAC：管理员管理 provider/prompt；普通提交者只能用已授权 model alias；provider/prompt/eval 操作写 audit_log

### A5 Controller fake-client 单测与质量门禁（采纳，P0，可行性：中高）

**执行路径**
- `internal/k8s` 抽出的资源构建/清理函数用 fake clientset/dynamic 单测：单卡创建、DDP N worker + headless Service、Gang 失败清理、取消清理顺序、恢复幂等、reconcile 幂等
- 评测逻辑单测：Prompt 解析、数据集 checksum、指标聚合、成本计算
- 门禁：`gofmt -l`、`go vet ./...`、`go test -race ./...`、新增包覆盖率 ≥ 60%

### A6 演示与项目包装（采纳，P0，可行性：高）

**执行路径**
1. `scripts/demo-b.sh` / `make demo-b`：无容器 Mock 路径（提交训练 → LLM 评测对比 → 注册 → 血缘查询 → 降级演示）+ 可选 kind 路径
2. 文档：更新 README（双引擎架构图、厂商矩阵、API 表、血缘说明）；`docs/openapi.yaml`；`docs/adr/`（CRD 选型、Gang 设计、MLflow 架构、Provider 适配层、评测门禁）
3. 量化证据：benchmark 脚本输出（提交→调度→运行 p95、DDP 2 worker 吞吐、评测对比表、Token 对账误差、故障切换成功率）
4. 求职素材：简历 3–5 条带占位符的量化 bullet；12 个高频追问标准答案；3 分钟演示脚本

### B1 托管微调统一编排（采纳分步，P1，可行性：中）

**执行路径**
1. TrainingJob spec 增加 `engine: local|managed`、`provider`、`baseModel`、`datasetS3Uri`、`hyperParams`、`outputModelName`；状态机不变
2. `internal/llm/finetune` 统一接口：`Submit/Poll/Cancel/DescribeEndpoint`；先实现 `mock`（全状态注入）与一家真实厂商（百炼或火山其一）
3. 平台 dispatch 对 `engine=managed` 不创建 worker Job，调用厂商提交任务并记录外部 task ID；reconcile 轮询映射状态到 PG/CRD
4. 成功后回填：外部模型/接入点 ID、注册 Model Registry、写 MLflow Run（关联 dataset 版本、base model、超参、厂商任务 ID）；失败退避重试，幂等防重复扣费（先查外部任务状态再决定重提）
5. 验收：Mock E2E 全状态覆盖；真实厂商小样本精调可选完成一次，记录成本上限与证据

### B2 host GPU QLoRA 双轨验证（部分采纳，P1，可行性：中）

- host Docker `--gpus all` 跑 Qwen 0.5B 级 QLoRA 小样本微调（训练镜像扩展 LoRA recipe），记录显存/吞吐/效果；kind 内继续 CPU DDP 验证调度与状态机
- 6GB 显存对 1.5B QLoRA 紧张 → 优先 0.5B + 小 max_length + 梯度累积，先验证流程与指标记录而非模型效果
- kind GPU Device Plugin 留阶段 D

### B3 故障注入与混沌演练（采纳，P1，可行性：中高）

- 评测侧：Mock Provider 注入 429/5xx/超时/慢响应，验证评测降级与 `inference_fallbacks_total`
- 平台侧：删除 worker Pod / 重启 API / 停 MLflow/MinIO，验证 PG↔CRD 对账恢复、Checkpoint 续训、无孤儿 Job/Service/CRD
- 产出 `docs/chaos-report.md`：场景、注入方式、系统表现、恢复指标、改进项

### B4 Pipeline 增强与阶段 C 联动（采纳，P1，可行性：高）

- Pipeline 注册步骤成功后调用阶段 C `DeployModelVersion`（写 `model_version_ref`/`source_run_id`），推理服务详情可返回血缘
- Pipeline 评测步骤产出作为阶段 C canary 门禁输入；Pipeline 支持失败步骤级重试（当前为整条重试）

### C1–C5（暂缓/不采纳）

- **C1 kind GPU**：需重建集群与 WSL NVIDIA runtime 适配，收益低于成本；阶段 D 做
- **C2 全套工作流平台**：内存与复杂度不匹配；只做轻量编排 + 可选说明
- **C3 大模型预训练/全参微调**：本地算力不可行，项目定位平台工程
- **C4 RAG/Agent**：应用层，偏离 ML Platform 主线
- **C5 完整多租户计费**：复用阶段 C 简化 Token 预算与 API

---

## 6. 主流大模型平台能力利用矩阵

| 平台/协议 | 可发挥的平台特性 | 阶段 B 落地方式 | 验证/证据 |
|---|---|---|---|
| **阿里云百炼 / DashScope** | OpenAI 兼容推理接口、Qwen 全系模型（文本/视觉/Embedding）、模型精调/微调任务、模型部署接入点、流式输出、按 Token 计费、上下文缓存 | LLM 评测主 Provider（Qwen 系列跨厂商对比）；托管微调试点（`engine=managed` + `provider=bailian`）；Embedding 用于语义缓存实验（阶段 C） | Mock 契约测试 + 可选真实 smoke（记录模型、时间、usage、成本） |
| **火山引擎方舟 / Ark** | OpenAI 兼容 v3 接口、Doubao 系列模型、精调任务与推理接入点、批量/流式推理、独立计费 | 第二评测 Provider（Doubao 对比 Qwen）；主备降级与 A/B；托管微调第二试点 | 同上；故障注入（429/5xx）验证 fallback 与熔断 |
| 其他 OpenAI 兼容平台（DeepSeek/智谱/Moonshot 等） | 相同协议、不同模型与价格 | 仅需增加 providers/models 配置项即可纳入评测与路由 | 配置驱动测试，不写死厂商代码 |
| 本地 PyTorch（现有） | DDP/Gang、Checkpoint 续训、自定义训练 | 保留为 `engine=local` 训练平面，与 LLM 评测/托管微调统一到 TrainingJob 状态机 | 现有端到端验证 + 后续 benchmark/混沌报告 |
| 本地 vLLM（阶段 C） | 私有化推理、Prefix Cache | 评测的「本地基线」Provider；训练产出的模型经 Model Registry → 推理部署闭环 | 阶段 C 已实现闭环 |
| 现有平台底座（PG/Redis/Prometheus/MLflow/MinIO） | 状态机、限流、指标、模型版本与实验追踪 | 复用阶段 A/B 已有组件，评测/血缘/Model Card 均落 PG + MinIO + MLflow | 复用已有测试与面板，不引入新数据库/重型组件 |

**设计原则**：平台不绑定单一厂商 SDK；核心域模型（TrainingJob / Run / ModelVersion / Prompt / Dataset / Lineage）自主可控，厂商能力通过 Provider Registry/适配器接入，做到「换厂商不改核心编排、加模型只改配置」。

---

## 7. 分阶段落地时间表（里程碑门禁）

> 以批次与出口门禁表示顺序，不绑定日历工期；每批可独立提交、评审与演示；遵守「只写代码、不默认启动容器」约束。

| 批次 | 主题 | 关键交付 | 出口验收门禁（Gate） |
|---|---|---|---|
| M0 | 前提纠偏 + 包装基线 | 本方案评审；README 双引擎架构更新；demo 脚本骨架；ADR 草稿 | 文档不再声称未实现的托管微调/血缘；现有阶段 B 测试可编译；演示 Mock 路径可跑 |
| M1 | 评测 + Prompt + 血缘 | A1 LLM 评测工作负载；A2 Prompt 版本管理；A3 血缘与 Model Card；A4 密钥/成本补全；A5 fake-client 单测 | Mock 评测 E2E 通过（提交→评测→MLflow→产物）；Prompt 版本不可变且 Run 可反查；血缘 API 可从模型版本追溯到数据集；密钥扫描无明文；`go test -race ./...` 通过 |
| M2 | 差异化能力 | B1 托管微调适配（Mock + 1 家试点）；B2 host GPU QLoRA 演示；B3 故障注入与混沌报告；B4 Pipeline 联动阶段 C | 托管微调 Mock 全状态覆盖（真实试点可选）；血缘/Model Card 可追溯；混沌演练全部恢复且无孤儿资源；Pipeline 注册后推理服务可查到血缘 |
| M3 | 求职闭环定稿 | A6 OpenAPI/架构图/ADR/benchmark/演示脚本；简历 STAR 与 12 个追问标准答案；模拟面试 | 一条命令跑完整闭环；benchmark/演示证据齐全；3 轮模拟面试能讲清 12 个追问；简历所有数字可复现 |

---

## 8. 验收标准

### 8.1 功能验收

| 能力 | 验收标准（可执行判定） |
|---|---|
| LLM 评测工作负载（A1） | 提交 `workload=llm-eval` 任务 → 状态 Pending→Running→Succeeded；评测走统一 Provider 网关（断言不直连厂商）；MLflow 记录质量/延迟/Token/成本指标与结果 artifact；同一评测集可对比本地 vLLM 与百炼/火山（Mock/真实） |
| Prompt 管理（A2） | Prompt 创建/新版本/查询；版本内容不可变（更新产生新版本）；评测 Run 能反查 prompt 版本与 hash |
| 血缘与 Model Card（A3） | 给定模型版本可查询 dataset 版本（sha256）、checkpoint URI、MLflow Run、TrainingJob、Prompt 版本；Model Card 可下载；血缘 API 覆盖 dataset→job→run→model_version→prompt |
| 密钥与成本（A4） | 日志/CRD/ConfigMap/MLflow params/API 响应中无明文密钥（自动化扫描断言）；评测/微调调用纳入 `inference_usage` 台账；预算超限 429 并写审计 |
| Controller 单测（A5） | fake-client 覆盖单卡创建、DDP N worker、Gang 失败清理、取消清理顺序、恢复幂等；`gofmt -l` 为空、`go vet` 通过、`go test -race ./...` 通过；新增包覆盖率 ≥ 60% |
| 托管微调（P1） | Mock 全状态覆盖；真实试点任务在 PG/CRD/MLflow/Model Registry 中可见完整关联；重复提交幂等不重复扣费 |
| GPU 双轨（P1） | host GPU QLoRA 微调记录显存/吞吐/效果；kind 内 CPU DDP 调度与状态机验证不受影响 |
| 故障恢复（P1） | 删除 worker/重启 API/停 MLflow/MinIO/Provider 超时等场景全部按预期收敛，无孤儿 Job/Service/CRD，训练可从 Checkpoint 续训 |
| 阶段 A/C 不回归 | 阶段 A 任务状态机/限流/Cron/Sensor/审计测试通过；阶段 C 推理网关/Provider/评测门禁测试通过 |

### 8.2 非功能验收（建议目标）

- 评测编排额外开销（不含模型推理）：评测任务提交→启动 p95 ≤ 30s（kind 内）；评测器自身开销 p95 ≤ 20ms（本地 Mock 压测）
- 评测对比公平：同一评测集、同一 prompt 版本、同一温度下跨厂商对比，checksum 可复现
- Token 对账：Mock 场景 100% 精确；真实厂商与响应 usage 对齐，无漏记/重复计费
- 资源清理：取消/失败/超时后关联资源清理完成时间 ≤ 2 个 reconcile tick
- 测试：新增包关键路径单测覆盖 ≥ 60%；`go test -race ./...` 通过；CI 含 gofmt/vet/test/build
- 安全：密钥零泄露；敏感请求日志脱敏用例通过；越权/过期 Key 100% 拒绝

### 8.3 演示与求职验收

- `make demo-b` 一条命令可复现：提交训练 → LLM 评测跨厂商对比 → 注册模型 → 血缘查询 → 故障降级演示（无容器 Mock 路径必须可用）
- 演示材料：更新架构图（双引擎 + 厂商适配层 + 治理面）、README、OpenAPI、ADR、benchmark/混沌报告、3 分钟演示脚本
- 面试材料：12 个高频追问的 2 分钟结构化回答；简历每条 bullet 均附「可复现证据路径」（代码路径/测试命令/MLflow Run/Prometheus 查询）

---

## 9. 效果验证方法

### 9.1 自动化验证
1. **单元测试**：Prompt 版本不可变与 hash、数据集 checksum、评测指标聚合、成本计算、Controller fake-client 调谐（Gang 清理/恢复幂等/取消顺序）
2. **契约测试**：`httptest` 模拟百炼/火山评测响应（成功/429/5xx/超时/畸形），断言统一 usage/错误映射、降级触发、熔断状态机
3. **集成测试**：PG/MinIO/MLflow 真容器 + Mock Provider 完整流程（提交评测 → MLflow Run → 产物 → 血缘查询）；无容器环境用单元测试与内存 fake 覆盖
4. **E2E**：kind 集群跑 `train` 与 `llm-eval` 两类 TrainingJob（Mock），断言 MLflow Run、Model Registry、MinIO 对象与血缘 API
5. **门禁**：`gofmt -l`、`go vet ./...`、`go test -race ./...`、覆盖率报告纳入 CI

### 9.2 真实厂商验证（可选、受凭证与预算保护）
- 环境变量注入百炼/火山密钥，执行 `make smoke-b`：各跑一次 chat + 一次小规模评测（限制 max_tokens/样本数），验证真实 usage、错误码、流式与延迟
- 保留证据：MLflow Run ID、对比表截图、Token/成本记录；文档注明运行的模型/时间/数据版本
- 托管微调试点：小样本精调一次，记录成本上限与完整关联链路

### 9.3 故障注入与混沌验证
- 注入矩阵：Provider 429/500/超时/慢响应；MLflow 不可用；MinIO 不可用；删除训练 Pod；重启服务；删除 CRD/资源
- 判定：状态机最终一致、无孤儿资源、重试不重复计费、降级指标递增、恢复后业务继续、告警/日志可定位；输出 `docs/chaos-report.md`

### 9.4 性能与成本验证
- 评测编排压测：固定下游延迟（Mock Provider 注入）下测量评测器额外开销 p50/p95、QPS
- 调度性能：提交→Pod 启动→终态各阶段耗时分布（基于事件时间戳）
- 成本对账：`inference_usage` 汇总 vs 模型单价×usage；预算拦截测试；Grafana 面板与 API 汇总一致

### 9.5 求职效果验证（人工）
- **模拟面试**：围绕 3.1 节 12 个追问做 3 轮演练，能画出数据流/状态机/失败路径/血缘链
- **项目包装评审**：按「业务问题→方案选型→实现细节→量化结果→不足与演进」核对简历与项目页；确保无夸大
- **可复现评审**：面试前从干净环境按 README 跑通 `make demo-b` 与测试命令

---

## 10. 风险清单与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| 本机内存/显存有限且不再启动新容器 | 无法默认运行多套重型组件/多模型 | 升级以 Go 代码/配置/单进程/内存 fake 为主；重型组件仅写 ADR 与可选配置；真实验证使用已有单容器栈或 Mock |
| 无百炼/火山 API Key 或额度不足 | 真实评测/微调联调受阻 | Mock Provider 作为默认与 CI 路径；真实调用作为可选 smoke 并设成本上限；代码与方案仍完整 |
| 厂商 API/SDK/模型名/价格变化 | 适配器失效/成本算错 | 模型目录与价格配置化；适配器隔离；契约测试与启动探活；版本变更记录 |
| 评测器绕过网关直连厂商 | 治理旁路、成本漏记 | 评测强制走统一 Provider 网关/Registry；契约测试断言调用来源 |
| 托管微调状态映射复杂 | 状态不一致/重复扣费 | 统一抽象 + 适配器 + Mock 先行；幂等先查外部任务状态再决定重提；单厂商试点降低风险 |
| 6GB GPU 无法验证大模型微调 | 性能/规模演示不足 | 聚焦 0.5B 级 QLoRA 可落地项；多卡/全参微调作为设计与 ADR，不伪造数据 |
| 范围膨胀 | 核心亮点被稀释 | 严格按 P0→P1 门禁推进；默认关闭可选特性；每个特性必须有验收与回滚开关 |
| 包装与实现不一致 | 面试/背调风险 | 明确区分「已实现/规划中」；简历数字白名单管理；所有数据可复现；阶段 C 代码提交后再写「已集成」 |

---

## 11. 简历与面试包装要点（模板）

> 以下 `<实测值>` 必须在对应批次实跑后填入，禁止编造；阶段 C 厂商集成代码提交前，阶段 B 侧表述为「已设计统一多厂商适配层并完成 Mock 契约验证」。

**简历要点模板（STAR/动作+结果）**
- 设计并实现 Mini ML Platform：基于 K8s Operator（TrainingJob CRD + Controller）支持单卡与 DDP Gang 分布式训练，覆盖提交/重试/取消/断点续训全状态机，对账收敛 `<实测值>` 个任务无孤儿资源
- 集成 MLflow（PostgreSQL backend + MinIO artifact store）实现实验追踪与 Model Registry，自动记录参数/指标/产物并管理模型版本生命周期
- 构建多厂商 LLM 评测与 Prompt 治理层：兼容百炼 DashScope、火山方舟 Ark 与 OpenAI 协议，Prompt 版本不可变、评测任务复用 TrainingJob 状态机，跨厂商质量/延迟/成本对比通过 `<实测值>` 个用例验证
- 建立数据/模型血缘与 Model Card：dataset→run→checkpoint→model version→prompt version 全链路可追溯；Token 配额/预算与密钥安全治理，全链路日志脱敏
- 统一编排自建 DDP 与厂商托管微调（Mock 全状态 + 真实试点），打通「训练 → 注册 → 评测门禁 → 灰度发布」MLOps 闭环；交付 OpenAPI、架构图、一键 demo 与 benchmark 报告

**面试叙述主线（3 分钟）**
1. 业务背景与痛点：训练/评测/模型资产分散，厂商 API 各异、成本不可控；自建训练能沉淀资产但容量/模型选择有限，厂商托管强但锁定与合规风险
2. 总体架构：双引擎（自建 DDP + 厂商托管微调）统一 TrainingJob 状态机；Provider Registry 屏蔽百炼/火山差异；MLflow/MinIO/PG 沉淀实验、产物与血缘；阶段 C 推理平台承接发布
3. 关键技术决策：为什么自建 CRD/Controller 与统一状态机；为什么评测必须走统一网关；为什么 Prompt 版本不可变；为什么血缘用关联表而非图数据库；为什么重试先查外部状态防重复扣费
4. 量化结果：可靠性/延迟/吞吐/成本/测试覆盖率/混沌恢复（全部引用实测证据）
5. 反思与边界：6GB 本地显存限制、kind GPU 留阶段 D、语义缓存一致性风险、下一步多租户治理

**高频追问答案提纲（至少准备 12 个）**
- CRD/Controller 真相源：PG 存业务元数据与 API 状态，CRD 是集群侧期望；Controller level-triggered 收敛、reconcile 幂等；Generation/ObservedGeneration 与 status 回写防冲突
- Gang all-or-nothing：N×worker Job + headless Service，DDP init 阶段互相发现；任一 worker 失败 → 平台清理全部 Job/Service/ConfigMap，重试从 checkpoint 续训保证不重复
- DDP vs FSDP/TP：DDP 复制完整模型梯度 all-reduce；FSDP 分片参数/梯度/优化器；TP 切算子；gloo 是 CPU 传输后端、nccl 是 GPU；本地 kind 无 GPU 用 gloo
- Checkpoint 一致性：固定 epoch/step 保存 model/optimizer/RNG state分布式 barrier 后统一写 MinIO，恢复时严格校验 step
- MLflow 架构：backend store（PG）存实验/Run/参数/指标元数据，artifact store（MinIO/S3）存模型与产物；分离使元数据可查询、产物可寻址、可横向扩展
- 评测平台化：`workload=llm-eval` 复用状态机/重试/日志；评测流量走统一 Provider 网关获得熔断/降级/成本台账/审计；同 prompt 版本 + 数据集 checksum 保证跨厂商公平
- Prompt 版本：不可变版本 + checksum，Run params 固化 hash，评测结果可复现可回退
- 托管微调统一：`engine=managed` 不创建 worker Job，厂商任务 ID 落 PG，reconcile 轮询映射状态；成功回填 Model Registry + MLflow Run；幂等先查外部状态防重复扣费
- 密钥安全：仅 env/K8s Secret，日志/CRD/MLflow params/API 全链路脱敏，单测断言零泄露
- 血缘：关联表 + 查询 API 覆盖 dataset→job→run→model_version→prompt；Model Card 汇总基础模型/数据版本/指标/成本/限制
- 评测门禁与发布联动：评测 pass_rate/延迟/成本作为阶段 C canary 门禁输入，不达标阻止推进；线上 SLO 与离线质量双门禁
- 容量估算：由目标 QPS/评测样本数、平均 token、模型单价估算预算；GPU 微调按显存（参数+梯度+优化器+激活）估算可训规模
