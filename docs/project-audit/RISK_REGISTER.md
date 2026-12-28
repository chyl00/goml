# 风险登记册（RISK_REGISTER）

- 审计基线：`/home/<deploy-user>/goproject/src/base`，`HEAD e4ffe35`，2026-12-28
- 排序：按严重程度 P0 → P1 → P2 → P3；同级别按对核心链路/安全的影响与修复紧迫度排序。
- 统计：**P0 = 4，P1 = 12，P2 = 14，P3 = 3，合计 33 项**（其中标注“需进一步验证=是”的条目属于有源码线索但需运行/测试确认的风险，不写成既成 Bug）。
- 评级定义沿用任务口径：
  - **P0**：可能导致数据丢失、严重安全问题、系统无法启动或核心功能不可用；
  - **P1**：核心业务逻辑错误、关键功能失效、严重数据一致性问题；
  - **P2**：模块耦合、接口不统一、重复代码、异常处理不足等；
  - **P3**：命名、注释、格式、非关键性能/体验优化等。

---

## P0（4 项）

### P0-01 前端嵌入构建链断裂：干净检出无法 `go build` / 镜像构建失败

- **问题编号**：P0-01
- **严重程度**：P0
- **文件路径**：`web/embed.go:11`、`.gitignore:8`、`.dockerignore:5`、`Makefile:49-51`、`.github/workflows/ci.yml:36-37,87-101,114-118`、`deployments/Dockerfile:1-14`
- **相关函数/类**：`web.FS`（`//go:embed all:dist`）、`DistFS`、Makefile `build` target、CI `backend-lint`/`docker-build`/`deploy` job
- **具体问题**：`web/embed.go` 强制嵌入 `web/dist`，但 `.gitignore` 与 `.dockerignore` 均排除 `web/dist`；Makefile `build` 先 `go build` 再构建前端，CI `backend-lint` 与 `deploy` job 在未执行 `npm ci && npm run build` 的干净检出上直接 `go build ./cmd/server`；`deployments/Dockerfile` 也没有 Node 构建阶段（且 `golang:1.25` 与 `go.mod` 的 `go 1.26.0` 不一致）。结果：干净检出执行 `make build`、CI `go build`、`docker build -f deployments/Dockerfile` 均因 `no matching files for pattern all:dist` 失败。
- **产生原因**：引入 SPA 嵌入时只补了本地构建顺序约定（注释），未同步修改 Makefile/CI/Dockerfile，也未把前端构建作为 Go 编译的前置依赖或使用独立前端 builder 阶段。
- **可能影响的功能**：CI 全部后续 job、Docker 镜像构建、生产发布、新成员本地搭建。
- **修复建议**：确定唯一构建入口（建议 Makefile/脚本）：`npm ci && npm run build` → `go build`；CI 所有需要编译 Go 的 job 先 `actions/setup-node` + 构建前端（或共享 artifact）；`Dockerfile` 改多阶段（node builder + dist copy 到 Go builder），调整 `.dockerignore` 允许构建上下文包含 `web/src` 且不依赖本地 `web/dist`；统一 Go 版本到 1.26；将 `make build` 顺序修正并加入干净检出冒烟检查。
- **修复风险**：低-中；需处理 Docker 构建上下文变大与 `.dockerignore` 精确排除 `node_modules/dist`，避免把本地构建产物误打入镜像；可能增加 CI 时长。
- **是否需要进一步验证**：是（在干净 clone/CI 环境执行 `docker build -f deployments/Dockerfile .`、`make build` 与 `go build ./cmd/server` 验证）。

### P0-02 运行时镜像与发布流水线断裂，且硬编码已下线旧主机与 SSH 弱校验

- **问题编号**：P0-02
- **严重程度**：P0
- **文件路径**：`deployments/Dockerfile.runtime`、`deployments/docker-compose.prod.yml`、`.github/workflows/ci.yml:87-143`、`Makefile:57-63`
- **相关函数/类**：CI `docker-build` job、`deploy` job、Makefile `deploy` target
- **具体问题**：
  1. `Dockerfile.runtime` 只 `COPY bin/server /server`，但 CI `docker-build` job 在独立 runner 上 checkout 后未构建 `bin/server`（`backend-lint` 所在 job 的产物不会保留），`docker build` 必失败。
  2. `deploy` job 未 `setup-go`/`setup-node`/`npm ci`，先 `go build` 后 `npx vite build`（顺序错误且缺前端依赖），rsync 排除 `web/dist`，远端 `docker compose ... --build server` 只复用刚构建的 `bin/server`。
  3. `deploy` job 与 Makefile 硬编码旧主机 `<prod-host>`（已送修停用）、私钥路径 `~/.ssh/id_ed25519xd`；CI 使用 `ssh-keyscan` + `StrictHostKeyChecking=no`，健康检查也固定旧 IP `http://<prod-host>:8088/...`。
- **产生原因**：构建产物假设本地预构建 `bin/server`；发布脚本长期未随服务器迁移更新；CI 多 job 共享产物缺失；安全校验为省事关闭。
- **可能影响的功能**：镜像发布、自动部署、线上服务可达性、部署链路安全性（MITM/错误主机）。
- **修复建议**：`Dockerfile.runtime` 改为多阶段自行构建（或 CI 用 artifact 传递 `bin/server` 并在 build 前显式检查）；`deploy` 改为依赖统一 build job artifact、补齐 setup-node/go；服务器地址/用户/端口/key 改为 GitHub environment/secrets 变量（新主机 `<dev-host>`）；移除 `StrictHostKeyChecking=no`，用固定 `known_hosts` 或 SSH host key 校验；健康检查 URL 同步参数化；Makefile deploy 读取环境变量并给出废弃警告或删除。
- **修复风险**：中；涉及 CI/CD 环境与远端主机变更，需先在测试环境验证部署流程；修改 secrets 名称需同步仓库配置。
- **是否需要进一步验证**：是（在 CI 或本地干净目录分别执行 Dockerfile.runtime 构建、artifact 传递与部署 dry-run；确认当前生产主机/SSH key 配置）。

### P0-03 默认部署配置（Compose / Helm）无法通过启动校验，Helm 缺少网关配置与依赖注入

- **问题编号**：P0-03
- **严重程度**：P0
- **文件路径**：`internal/config/config.go:475-510`、`configs/config.yml:24,64-78`、`deployments/docker-compose.yml`、`helm/templates/configmap.yaml`、`helm/templates/server-deployment.yaml:25-75`、`helm/templates/secret.yaml`、`helm/values.yaml`、`internal/bootstrap/bootstrap.go:122-130`
- **相关函数/类**：`config.Load` 校验、`config.Config` 默认值、Helm ConfigMap/Deployment/Secret 模板、Compose server service
- **具体问题**：
  1. `config.Load` 拒绝空/默认 `auth.secret`（`dev-secret-change-in-production`）并拒绝空 `gateway.apiKeys`。`deployments/docker-compose.yml` 未注入 `AUTH_SECRET`，而 `configs/config.yml` 使用被拒绝的默认 secret → 开发 Compose 启动即失败。
  2. 根 `helm/` ConfigMap 未包含 `gateway` 段（无 `apiKeys`），`server-deployment.yaml` 也未注入 `GATEWAY_API_KEYS`；默认值下 `gateway.apiKeys` 为空触发校验失败。`helm` 默认 `AUTH_SECRET` 为空，Secret 也为空 → 同样启动失败；`server.extraEnv` 在 Deployment 模板中未渲染，无法通过 values 扩展环境变量。
  3. `bootstrap.go:122-130` 仍保留 `if cfg.Auth.Secret == ""` dev 模式分支并打日志，但校验已先行拒绝，属于不可达/误导性死代码；`configs/config.yml` 注释“空字符串=dev 模式免鉴权”与实现冲突。
  4. 默认 `docker-compose.yml` 未配置 K8s 且 `SCHEDULER_SIMULATE=false`（config.yml 默认），任务/训练/流水线核心链路不会执行（详见 P1-08）。
- **产生原因**：配置安全校验加固后未同步更新部署模板/Compose/文档；两套 Helm Chart 并存且配置模板遗漏新配置段（gateway）；`extraEnv` 设计了 values 但未在 Deployment 使用。
- **可能影响的功能**：本地开发 Compose 启动、Helm 安装启动、生产发布、部署文档可信度。
- **修复建议**：同步更新所有部署模板：Compose/Helm 必须显式注入 `AUTH_SECRET`、`GATEWAY_API_KEYS`（Helm values 用 required 或文档强制 `--set`），ConfigMap 增加 `gateway` 完整配置并渲染 `extraEnv`；清理不可达 dev 分支/注释或提供明确的 `env=dev` 显式开关；对 Compose 开发模式设置 `SCHEDULER_SIMULATE=true` 或提供本地模拟 worker；删除/合并旧 Helm Chart；增加 `docker compose config`/`helm template | kubeconform` + 配置加载单测（默认模板必须能通过启动校验）。
- **修复风险**：中；涉及默认 values 与密钥管理方式变更，需避免把真实密钥提交进模板；Compose 开发模式是否启用模拟器需产品确认。
- **是否需要进一步验证**：是（用 `docker compose -f deployments/docker-compose.yml config` + 启动 server 容器、`helm template + 实际部署` 验证；确认 `config.Load` 对模板渲染后的 YAML 校验通过）。

### P0-04 模型权重/实验数据路径可读任意本地文件，并通过导出接口带出（任意文件读取/泄漏）

- **问题编号**：P0-04
- **严重程度**：P0（严重安全问题）
- **文件路径**：`internal/logic/modelversionlogic.go:64,99`、`internal/logic/experiment_helpers.go:57-131`、`internal/logic/experimentdatalogic.go`（WeightPath 字段持久化）、`internal/logic/exportlogic.go:263-279,459-484`
- **相关函数/类**：`ModelVersionLogic.Create`、`archiveModelWeight`、`copyFileAndHash`、`ExperimentDataLogic.Create`、`ExportLogic.doExport`、`copyWeightIntoStaging`
- **具体问题**：`archiveModelWeight` 对 `weightPath` 仅做字符串处理后 `filepath.Abs` + `os.Stat`/`os.Open` 并复制到归档目录，支持 `file://` 前缀，未限制在权重根目录内、未拒绝符号链接逃逸、未校验文件后缀；`ModelVersionLogic.Create` 将结果（归档路径、SHA256、大小、状态）返回；`ExperimentData.Create` 也接受任意可写 `WeightPath`；`ExportLogic.doExport` 在导出时对 `WeightArchivePath`/`WeightPath` 直接 `os.Open` 复制到 zip，下载接口返回。任何具备 `submit` 角色的登录用户（或仅需创建一个带路径的模型版本/实验数据再创建导出）即可读取服务进程可读的任意文件（如 `/configs/config.yml`、挂载的 kubeconfig/ServiceAccount token、其他用户文件），属于认证后任意文件读取漏洞。
- **产生原因**：为兼容本地模型归档设计，直接把用户输入的本地文件路径当作可信数据，没有统一的对象存储/路径沙箱抽象；归档、实验数据、导出三处各自处理路径且都未校验根目录约束。
- **可能影响的功能**：模型版本管理、实验数据分析、导出工具集，以及宿主机/容器内任意敏感文件（凭据、配置、其他租户数据）；可间接导致横向越权/集群凭据泄漏。
- **修复建议**：
  1. 统一引入 `weightStore` 抽象，仅允许配置的根目录（如 `MODEL_WEIGHT_ROOT`）内文件或受控对象存储 URI；对任何本地路径执行 `filepath.EvalSymlinks` + `filepath.Rel(root, target)` 校验不逃逸，拒绝 `file://`、绝对路径、`..`、符号链接；
  2. 限制扩展名与最大大小，校验为普通文件（拒绝目录/设备/管道）；
  3. `archiveModelWeight` 与 `doExport` 只允许读取归档目录或对象存储，不允许再次读取用户任意路径；归档产物统一使用对象存储或带 PVC 的共享存储；
  4. 对既有数据做迁移/清洗，把可读路径迁移到归档；对 `WeightPath` 字段做审计；
  5. 用单测/集成测试覆盖 `file:///etc/passwd`、绝对路径、`../../`、符号链接、超限文件。
- **修复风险**：中-高；会改变模型版本/实验数据的权重输入契约，需要前后端/API 文档同步；已有记录中直接引用本地路径的需迁移或改为显式上传流程；误拦合法本地路径可能影响现有实验流程。
- **是否需要进一步验证**：是（在测试环境用 `submit` 账号调用 `POST /api/v1/model-versions` 指定 `/etc/passwd` 验证返回 SHA/归档路径，再创建导出并下载确认；确认容器可读文件范围与权限）。

---

## P1（12 项）

### P1-01 核心业务资源缺少归属/项目隔离校验（IDOR / 多租户隔离名不副实）

- **问题编号**：P1-01
- **严重程度**：P1
- **文件路径**：`internal/logic/authz.go`、`internal/logic/tasklogic.go`、`traininglogic.go`、`inferencelogic.go`、`modelversionlogic.go`、`experimentdatalogic.go`、`exportlogic.go`、`pipelinelogic.go`、`internal/handler/taskhandler.go`、`traininghandler.go`、`inferencehandler.go`、`exporthandler.go`、`modelversionhandler.go`、`experimentdatahandler.go`
- **相关函数/类**：`requireProjectAccessByName`/`actorIdentity`（`authz.go`，只被 workspace/repo/project/governance 使用）；`TaskLogic.GetTask/ListTasks/CancelTask`；`TrainingLogic.*`；`InferenceLogic.*`；`ModelVersionLogic.*`；`ExperimentDataLogic.*`；`ExportLogic.*`
- **具体问题**：路由层只做 RBAC 角色校验（`viewer/submit/admin`），业务层绝大多数资源没有 owner/project 过滤：任意 `viewer` 可查看全部任务/训练/推理/模型版本/实验数据/导出/日志（日志可能包含其他用户代码/数据线索），任意 `submit` 可按 ID 取消/修改/删除/归档/导出他人创建的资源；只有 workspace/repository/project/API key/usage 等少数模块调用了 `authz.go`。`projects` 表与“多租户命名空间隔离”路由只覆盖少量治理资源，未覆盖核心实验资源。
- **产生原因**：平台早期按单团队共享资源设计，后续增加 `projects`/角色但未统一在 logic 层注入 actor 并做资源归属过滤；RBAC 只回答“能否调用”，没回答“能否操作该对象”。
- **可能影响的功能**：任务、训练、流水线、推理服务、模型版本、实验数据、导出、日志/SSE、AI/IDE（部分已保护）等所有核心资源的数据隔离与越权风险。
- **修复建议**：在 `ServiceContext`/logic 构造处注入认证身份（claims）；为所有资源表补 `project_id/owner` 字段（或通过 workspace/project 关联）并统一 `authorize(actor, resource)` 辅助；handler 从 JWT 取 actor 只读传入，禁止请求体指定；列表查询在 SQL 层按 project/owner 过滤；管理员全局视角显式授权；批量列出/日志下载/导出下载都要校验；补跨用户越权测试矩阵。
- **修复风险**：高；涉及数据库迁移、API 兼容（旧资源归属回填策略、默认项目）、前端可见性变化；需分模块灰度并保留管理员兼容。
- **是否需要进一步验证**：是（在测试环境创建 `viewer`/`submit` A、B 两账号，逐一验证 B 访问 A 的任务/训练/推理/模型/实验/导出/日志 ID；本轮基于源码判定无校验，尚未动态复现）。

### P1-02 `submitter`/创建人等身份字段直接取自请求体，可伪造并绕过配额与归属记录

- **问题编号**：P1-02
- **严重程度**：P1
- **文件路径**：`internal/types/types.go`（`SubmitReq.Submitter` 注释“缺省时从 JWT 取”）、`internal/logic/tasklogic.go:94,106,133`、`internal/logic/traininglogic.go:85,132,163`、`internal/logic/pipelinelogic.go`、`internal/logic/inferencelogic.go:95,606`、`internal/handler/taskhandler.go`、`traininghandler.go` 等
- **相关函数/类**：`TaskLogic.Submit`、`TrainingLogic.Submit`、`PipelineLogic.Submit`、`InferenceLogic.Submit`、各 handler
- **具体问题**：任务/训练/流水线/推理服务创建时把请求体 `req.Submitter`（或类似 `Creator/Operator`）直接写入模型；handler 未从 JWT claims 取值覆盖，也没有“缺省从 JWT 取”的实现。全仓 `auth.FromContext`/`claims.Subject` 使用极少（仅 IDE/收藏/项目治理等）。攻击者可把 `submitter` 设为他人或留空：一是历史/审计归属错误；二是 `checkQuota` 按 submitter 查询 `cfg.Quota.SubmitQuota` map，留空或换名即可绕过配额（若未配置空键配额）。同时与 P1-01 叠加，资源归属无可靠身份基础。
- **产生原因**：DTO 设计把显示/归属字段暴露给客户端，logic 未区分“业务字段”与“认证身份”；缺少统一身份上下文注入。
- **可能影响的功能**：任务提交配额、审计追踪、训练/推理/任务归属展示与后续权限判断。
- **修复建议**：handler 中间件把 claims 注入 context，logic 统一从 context 取 `actor`；请求体中的 submitter 字段仅作兼容只读或删除，服务端强制覆盖（或拒绝不一致）；配额键改用规范化 actor ID/项目 ID；补 API 契约测试（伪造 submitter 应被忽略/拒绝）。
- **修复风险**：中；旧客户端可能依赖传 submitter，需要前端/文档同步；空 submitter 历史数据需回填策略。
- **是否需要进一步验证**：是（动态调用 `POST /tasks` 带任意 submitter 观察返回与 DB 记录；验证配额绕过；源码层面已确认无赋值逻辑）。

### P1-03 依赖/Blocked 任务状态推进与队列派发脱节，任务可永久卡 Running 且依赖链隐式忙轮询

- **问题编号**：P1-03
- **严重程度**：P1
- **文件路径**：`internal/store/task.go:506-571`（`WakeDependents` 549-555 行附近）、`internal/scheduler/scheduler.go:404-428`（`wakeBlocked` 422-426 行）、`internal/worker/worker.go:248-263`（`requeueStalledTasks`）、`internal/worker/worker.go:723-792`（`dispatchOne` 及 `requeueLater`）
- **相关函数/类**：`pgStore.WakeDependents`、`scheduler.wakeBlocked`、`worker.requeueStalledTasks`、`worker.dispatchOne`、`worker.requeueLater`
- **具体问题**：`WakeDependents` 对无并发组的 Blocked 任务直接 `UPDATE task SET phase='Running'`，无 `Queue.Push`；`scheduler.wakeBlocked` 同样直接 `Blocked→Running`（有并发组时 AcquireSlot+Transition 也不推队列）。任务变为 Running 后能否被下发，依赖此前 `dispatchOne` 处理 Blocked 时注册的 `time.AfterFunc(...500ms, requeueLater)` 链；`requeueStalledTasks` 只扫描 `Pending/Queued` 且 `job_name` 为空的前 50 条，不扫描 `Blocked` 或 `Running`。因此一旦 Redis 消息丢失、Redis 不可用、进程重启、或者任务先被置 Running 后首次消息已消费完，该任务将永久停留在 Running 且 `job_name` 为空，K8s 无对应 Job。另一方面，每个 Blocked 任务每 500ms 被 `requeueLater` 重新入队，形成持续轮询与 Redis 压力。
- **产生原因**：任务状态迁移（store/scheduler）与派发信号（queue）没有统一出口；依赖唤醒逻辑在两处重复实现；兜底扫描条件设计不完整，过度依赖“消息永不丢”的假设。
- **可能影响的功能**：DAG 依赖任务、带/不带并发组的阻塞任务、调度可靠性、任务完成率与队列/Redis 负载。
- **修复建议**：抽取统一的任务状态机服务/方法：任何 `Blocked→Running`（及 Queued→Running）都必须同点完成 DB CAS + 释放/占用名额 + `Queue.Push`（或写 outbox 由派发器消费）；合并 `WakeDependents` 与 `wakeBlocked` 两套逻辑；扩展 `requeueStalledTasks` 扫描 `Running/Blocked` 且 `job_name` 为空的任务并重新入队（加退避/上限），保留幂等下发；移除 500ms `requeueLater` 忙轮询，改为依赖状态变更事件或更长的指数退避；补 fake queue/worker 测试。
- **修复风险**：中；涉及状态机与队列语义，需要仔细处理名额释放与重复派发幂等；需测试 K8s 与无 K8s 两种模式。
- **是否需要进一步验证**：是（构造依赖任务 + 清空 Redis/重启 worker/阻塞 `dispatchOne` 场景验证任务是否卡死；当前源码逻辑已可确认路径存在）。

### P1-04 `dispatchOne` 下发 CRD 失败时泄漏 PG 并发名额且任务卡死 Running

- **问题编号**：P1-04
- **严重程度**：P1
- **文件路径**：`internal/worker/worker.go:746-790`（特别是 783-788 行）、`internal/scheduler/scheduler.go:384-397`、`internal/store/task.go:385-413`
- **相关函数/类**：`worker.dispatchOne`、`scheduler.wakeQueued`、`pgStore.AcquireSlot/ReleaseSlot`、`k8s.Client.SubmitCRD`
- **具体问题**：带 `ConcurrencyGroup` 的任务由 scheduler `wakeQueued` 先 `AcquireSlot`（PG `concurrency_counter` 计数）再 `Transition(Queued→Running)`；随后 `dispatchOne` 收到队列消息，`kc.SubmitCRD` 失败时只执行 `lim.Release`（Redis 限流）并打印日志后 `return`，既没有把任务重新入队，也没有调用 `store.ReleaseSlot` 释放已占用的 PG 并发名额。任务状态保持 `Running` 且 `job_name` 为空，而 `requeueStalledTasks` 只扫描 Pending/Queued → 该任务永久卡 Running，该并发组 PG 名额永久泄漏（后续同组任务可能无法被调度）；Redis limiter 已释放但 PG 未释放造成两套限流状态不一致。
- **产生原因**：Redis 限流器与 PG 并发计数器双轨限额，失败回滚路径只处理了 Redis 一侧；`dispatchOne` 把“下发给 K8s”视为不可失败步骤；`requeueStalledTasks` 兜底范围不足。
- **可能影响的功能**：并发组任务调度、训练/计算任务执行、组配额统计与容量利用率。
- **修复建议**：`dispatchOne` 中 `SubmitCRD` 失败时记录明确事件/指标，释放 Redis limiter 后根据任务当前 phase 做补偿：若任务处于 Running 且尚未绑定 job，则重新入队（带退避）或通过状态 CAS 回退为 Queued 并释放 PG 名额（注意与 scheduler 竞争）；统一 PG 与 Redis 的限额真相源（或让 PG 名额由 worker 在确认派发后占用）；扩展 `requeueStalledTasks` 扫描 Running 无 job 的任务；用 fake K8s client 失败注入单测。
- **修复风险**：中；补偿逻辑若与 scheduler 并发操作同一任务需 CAS/事务防竞态；要避免回退 Queued 后丢失优先级/等待时长。
- **是否需要进一步验证**：是（fake K8s 返回错误 + 并发组任务端到端测试，检查 task phase、job_name、`concurrency_counter` 与 Redis limiter 计数；源码路径已确认）。

### P1-05 Redis 不可用时派发完全停摆，限流/配额 fail-open，且 bootstrap 日志虚假声称 direct-k8s 降级

- **问题编号**：P1-05
- **严重程度**：P1
- **文件路径**：`internal/worker/worker.go:108-122`、`internal/bootstrap/bootstrap.go:105-116`、`internal/limiter/limiter.go:35-50`、`internal/ratelimit/ratelimit.go:100-125`
- **相关函数/类**：`worker.Start`、`bootstrap.Run`、`limiter.Acquire/Release`、`ratelimit.RateLimiter.Allow`
- **具体问题**：
  1. `worker.Start` 只在 `d.K8s != nil && d.RedisAvailable` 时启动 `runDispatchWorker`；若启动时 Redis 不可用但 K8s 可用，dispatch worker 永不启动。bootstrap 日志写着 `"redis unavailable (queue disabled, submit degrades to direct k8s)"`，但全仓无 direct-k8s 降级实现（提交只是 `Queue.Push` 失败打日志）。
  2. 此时 scheduler 仍会运行：它不依赖 Redis，可把 Queued 任务 `AcquireSlot`（PG）并 Transition 为 Running；无 worker 消费下发 → 任务永久 Running、JobName 为空、PG 名额泄漏；Pending 任务无任何派发者。
  3. 限流器 `limiter.Acquire` 在 `cli==nil` 时返回 `true,nil`；`ratelimit` 在 nil/Redis 错误时 fail-open 放行；安全/容量控制失效。
  4. 运行时 Redis 短暂故障后即使恢复，`RedisAvailable` 是启动时快照还是动态状态需验证（启动字段），worker 不会自动恢复派发（待验证）。
- **产生原因**：Redis 被同时用作消息队列、并发限流、缓存、事件总线；降级策略只停留在日志/注释，没有实现数据库队列或 K8s 直接派发兜底；启动容错选择“继续启动”但核心链路不完整。
- **可能影响的功能**：所有依赖队列的计算任务提交/派发、限流与配额保护、服务在 Redis 故障下的可用性/安全性。
- **修复建议**：二选一明确策略：生产环境 Redis 连接失败应 fail-fast 启动失败（避免“半死”运行），或实现真正的降级：用 PG 表/Outbox 作为任务队列并让 worker 从 PG 拉取；至少让 `runDispatchWorker` 不依赖 Redis（例如从 PG 扫描待派发任务），或 Redis 故障时拒绝提交任务（返回 503）而不是落库后无人处理；修正误导日志；limiter/rate limiter 改为 fail-closed 或明确可配置并在故障时告警；增加 Redis 断开/恢复集成测试。
- **修复风险**：中-高；若选择 fail-fast 会改变当前“Redis 挂了也能启动”的行为；PG 队列改造涉及 schema/派发协议。
- **是否需要进一步验证**：是（启动时关闭 Redis、K8s 可用场景验证任务提交/调度/派发状态；Redis 恢复后行为；检查 limiter/ratelimit 测试是否覆盖 fail-open）。

### P1-06 数组作业存在部分失败不可恢复、`Resources` 丢失与并发幂等竞态

- **问题编号**：P1-06
- **严重程度**：P1
- **文件路径**：`internal/logic/tasklogic.go:79-127`、`internal/store/task.go:117-170,639-678`
- **相关函数/类**：`TaskLogic.Submit`（数组分支）、`pgStore.SubmitArray`、`pgStore.Submit`
- **具体问题**：
  1. `Submit` 数组分支预检只调用 `Store.Get` 检查 `baseID + "-0"` 是否存在；`SubmitArray` 逐条 `INSERT`，中途失败直接 `return out, err`，已创建的子任务不回滚；客户端收到 500 重试时因 `base-0` 已存在，`Submit` 返回 200（返回第一个任务），其余缺失索引永远不会被补建，形成“部分存在但永不完整”的数组作业。
  2. 数组分支构造 `model.Task` 时未赋 `Resources: req.Resources`（单任务分支 130-138 行有赋值）；`SubmitArray` 虽复制 `t.Resources`，实际得到 nil → 数组任务的 GPU/CPU 资源声明永久丢失。
  3. 单任务 `Store.Submit` 使用 `ON CONFLICT (id) DO NOTHING` 但 logic 不检查是否插入成功，仍执行 `Queue.Push` 并返回 201；两个并发同 ID 请求都可能入队、都返回成功（队列重复消息）。
- **产生原因**：数组提交没有事务/批量 upsert 设计；幂等判断只看首项；数组 DTO 构造字段漏复制；`Submit` 接口未返回 `RowsAffected/created` 信息。
- **可能影响的功能**：超参搜索/数组任务、并行实验、任务资源配额与调度、提交幂等性。
- **修复建议**：`SubmitArray` 改用单事务批量插入（全部成功或全部回滚）+ 幂等 upsert（冲突索引逐条对齐/汇报已存在）；幂等重试检查全部索引：缺失的补建、已存在的返回状态；数组分支补齐所有字段（可直接复用单任务 `buildTask` 函数避免漏字段）；`Submit` 返回 `(inserted bool, err)`，仅在首次插入成功时入队/记指标，重复请求直接返回既有任务；补并发同 ID 与中途 DB 失败的单测。
- **修复风险**：低-中；数组返回语义（返回首个任务）保持兼容；事务批量插入需控制单次数组大小上限。
- **是否需要进一步验证**：是（用 fake/真实 store 模拟第 N 条插入失败后重试，验证子任务是否补齐；并发同 ID 提交观察入队次数；检查数组任务 Resources 在 DB/CRD 中是否为空）。

### P1-07 训练任务取消时 K8s 清理失败仍置终态，缺少取消对账导致资源泄漏

- **问题编号**：P1-07
- **严重程度**：P1
- **文件路径**：`internal/logic/traininglogic.go:279-306`、`internal/worker/worker.go` 训练对账/派发循环（约 340-470 行）、`internal/store/training.go`
- **相关函数/类**：`TrainingLogic.CancelTrainingJob`、`TrainingLogic.RetryTrainingJob`、`worker.runTrainingDispatchLoop`、`worker.runTrainingReconcileLoop`、`TrainingStore.RequestCancelTrainingJob`
- **具体问题**：`CancelTrainingJob` 先置 `cancel_requested=true`，然后若 K8s 可用调用 `DeleteTrainingJobResources`；失败只 `log.Printf`，随后仍调用 `UpdateTrainingJobStatus(... Cancelled)` 把任务置终态。代码注释（287-292 行）声称“对账循环按 cancel_requested 扫描未清理的取消任务”，但 `runTrainingReconcileLoop` 仅处理 `ListInFlightTrainingJobs` 的 Pending/Running 任务，终态任务被跳过，全仓没有扫描 `cancel_requested` 的训练对账逻辑（按 grep 证据）。此外 `runTrainingDispatchLoop` 先 `ListPendingTrainingJobs` 再创建 CRD，若取消发生在两步之间，仍可能为已取消任务创建 CRD，而后续对账跳过终态，留下孤儿资源。结果：平台显示 Cancelled，但集群中 TrainingJob CRD/Job/Pod 仍在运行并占用 GPU。
- **产生原因**：状态字段 `cancel_requested` 设计了对账机制但未实现对账查询；取消流程把“标记取消成功”与“资源清理成功”耦合为一步，且忽略清理错误。
- **可能影响的功能**：训练任务取消、GPU 资源回收、计费/配额、集群稳定性；重试路径（`RetryTrainingJob` 同样仅 log 清理错误）。
- **修复建议**：实现独立的取消对账/清理循环：扫描 `cancel_requested=true` 且资源未清理标记的任务（新增 `cleanup_done`/`cleanup_error` 字段），重试删除 K8s 资源，成功后才置 Cancelled（或置 `Cancelling` 中间态）；删除失败时保留状态并告警，不直接置 Cancelled；`dispatchOne`/训练派发在创建 CRD 前再次检查 `cancel_requested`，创建后若发现已取消立即清理；`RetryTrainingJob` 清理失败应中止重试或走同一对账；补 fake K8s 失败/竞态单测。
- **修复风险**：中；新增状态/字段需迁移与前端展示兼容；需处理“取消后清理成功”和“用户重试”的竞态。
- **是否需要进一步验证**：是（stub DeleteTrainingJobResources 返回错误调用取消，检查任务状态与 CRD 是否残留；模拟 dispatch 与 cancel 并发；源码已确认注释与实现不一致）。

### P1-08 无 K8s（及默认 Compose）模式核心功能残缺：取消不生效、Pending 不执行、训练/流水线不派发

- **问题编号**：P1-08
- **严重程度**：P1
- **文件路径**：`internal/worker/worker.go:78-128,207-303,490-512`、`internal/scheduler/scheduler.go:430-456`、`internal/logic/tasklogic.go:252-267`、`internal/store/task.go:319-335`、`deployments/docker-compose.yml`、`configs/config.yml`
- **相关函数/类**：`worker.Start`、`scheduler.simulate`、`TaskLogic.CancelTask`、`processCancelRequests`
- **具体问题**：
  1. `processCancelRequests` 只在 `worker.Start` 的 `if d.K8s != nil` 分支内由 `runReconcileLoop` 调用；无 K8s 时 `CancelTask` 仅置 `cancel_requested=true`，无任何循环消费，任务永不转为 Cancelled。
  2. 无 K8s 时 dispatch worker 不启动；单任务无依赖无并发组初始 `Pending`，scheduler 的 tick 只处理 `Queued`/`Blocked`/`Running`（simulate 只扫描 Running），Pending 任务永远不执行；即使 `scheduler.simulate=true`，只对已经 Running 的任务生效，Pending/Queued（若无调度）也无法自动进入模拟执行（Queued 可由 scheduler wakeQueued→Running 后被 simulate 完成，但 Pending 不会）。
  3. 训练派发/对账、流水线循环、推理派发均只在 `K8s != nil` 分支启动；无集群模式下训练任务永远 Pending、Pipeline 永远 Pending、InferenceService 不进入 CRD/健康探测（external 后端的探测循环 `runInferenceExternalLoop` 也只在 `K8s == nil` 分支？需进一步验证代码分支，见待验证）。
  4. 默认 `configs/config.yml` `scheduler.simulate: false`，`docker-compose.yml` 未覆盖为 true；README/Compose 开发体验与核心链路不可用。
- **产生原因**：模拟模式（阶段 2 学习用）与真实 K8s 模式两套逻辑混在 worker/scheduler 内，启动条件按 K8s 是否存在分叉，未为无集群模式补齐任务/取消/训练/流水线模拟执行器。
- **可能影响的功能**：本地开发/演示模式、无 K8s 部署、任务取消、训练与流水线全流程。
- **修复建议**：明确产品模式：若需要无集群演示/开发模式，抽象 `Executor` 接口（K8sExecutor / SimulatedExecutor），让调度/派发/取消/训练/流水线/推理生命周期均走统一接口；simulate 模式需覆盖 Pending/Queued/Blocked→Running→终态，且 `cancel_requested` 直接终态化；若不支持无 K8s 模式，则在启动配置中显式拒绝/报错并更新 Compose/文档，避免静默卡死。将取消消费逻辑移出 K8s 条件分支（无 K8s 直接本地终态化）。
- **修复风险**：中；涉及执行器抽象与多模式行为定义；需避免 simulate 与真实 K8s 同时启用（P1-11）。
- **是否需要进一步验证**：是（无 K8s 启动服务，提交任务/训练/流水线/取消，观察状态；核对 `runInferenceExternalLoop` 启动条件精确行号）。

### P1-09 异步导出/批量推理缺少 recover、持久化恢复与超时状态保护；产物落本地临时盘不共享

- **问题编号**：P1-09
- **严重程度**：P1
- **文件路径**：`internal/logic/exportlogic.go:34-47,147-160,198-217,237-360`、`internal/logic/batchinferencelogic.go:68-114`、`internal/logic/exportlogic.go` 下载逻辑
- **相关函数/类**：`ExportLogic.Create/executeExport/doExport/DownloadPath`、`InferenceLogic.BatchInference/runBatch`、`Store.CompleteBatchInference`
- **具体问题**：
  1. `ExportLogic.Create` 启动 `go func(){ ctx,cancel := context.WithTimeout(baseCtx,10m); l.executeExport(ctx,&job) }()`；无 `defer recover`（goroutine 内 panic 会终止整个 Go 进程）；任务状态仅存 PG，没有启动恢复扫描，进程重启/崩溃后 running/pending 导出永远无法完成。
  2. `executeExport` 在 `doExport` 失败后仍使用同一个 `ctx` 调用 `SaveExportJob`；若失败原因正是 10 分钟超时，ctx 已取消，最终状态写不进 DB，任务卡在 `running`。
  3. `BatchInference` 同样 `go l.runBatch(...)` 无 recover；`runBatch` 10 分钟 ctx 用于逐条调用和最后 `CompleteBatchInference`，超过 10 分钟后落库失败，batch 卡 pending/running；无重启恢复；每项串行执行，大 batch 超时概率高。
  4. 导出/归档默认目录在 `os.TempDir()`（`MODEL_ARCHIVE_DIR`/`EXPORT_ROOT_DIR` 可覆盖但 Helm/Compose 未配置共享 PVC），多副本部署或 Pod 重启后文件不可见，`GET /exports/:id/download` 可能 404。
- **产生原因**：用“请求内启动 goroutine + 内存状态”模拟异步任务，没有 worker/队列/恢复机制；超时 ctx 复用到状态持久化；产物存储未纳入部署存储设计。
- **可能影响的功能**：导出工具集、批量推理、模型归档下载、多副本/重启场景下的任务可靠性。
- **修复建议**：把导出/批量推理改为持久化任务 + 后台 worker 轮询执行（加租约/幂等领取），或在启动时扫描 pending/running 任务重新入队；所有 goroutine 加 `defer recover` 并记录失败状态；状态保存使用独立的短超时 `context.Background()` 而非任务执行 ctx；批量推理改为并发池+单条超时+总时长可控/分片；归档/导出产物使用对象存储（MinIO）或共享 PVC，并在部署模板中配置卷与目录；为导出和 batch 补失败注入、超时、重启恢复测试。
- **修复风险**：中；涉及新增 worker/存储依赖与部署卷配置；清理历史残留任务需迁移。
- **是否需要进一步验证**：是（构造 >10 分钟/取消/panic/重启场景验证状态机；确认默认部署是否配置 `MODEL_ARCHIVE_DIR`/`EXPORT_ROOT_DIR` 及 PVC）。

### P1-10 外部推理服务 endpoint 缺少 SSRF 防护（服务端可探测/转发内网）

- **问题编号**：P1-10
- **严重程度**：P1
- **文件路径**：`internal/logic/inferencelogic.go`（Submit 校验约 85-110 行、Update 约 260-330 行）、`internal/k8s/inference_controller.go:112-130`、`internal/gateway/gateway.go` external 路由
- **相关函数/类**：`InferenceLogic.Submit`、`InferenceLogic.Update`、`reconcileExternalInference`、`probeHTTP`、Gateway 路由转发
- **具体问题**：`backend=external` 时 `endpoint` 只校验非空和 `http://`/`https://` 前缀，未限制主机名/解析 IP；K8s inference controller 每 3 秒对 `endpoint+healthPath` 调用 `probeHTTP`（1.5s 超时），网关 `/v1/chat/completions` 会把请求体转发到该 endpoint。任何 `submit` 用户可创建 `http://169.254.169.254`、`http://127.0.0.1:xxx`、`http://kubernetes.default.svc`、内网管理端点等服务，进行内网服务存在性/端口探测或经网关读取响应（SSRF）。
- **产生原因**：功能设计支持“宿主机 GPU 上的真实 vLLM”等本地端点，为方便部署允许任意 URL，未加网络边界/权限限制；复用了相同校验给普通 submit 角色。
- **可能影响的功能**：推理服务创建/更新、网关转发、集群网络与云元数据安全；可被用于攻击内网控制面。
- **修复建议**：对 `external` 后端 endpoint 做严格校验：仅允许管理员配置外，普通用户禁用 external；允许列表域名/IP、禁止回环/私网/链路本地/未指定/多播/元数据地址；在真正发起 HTTP 请求时（自定义 DialContext）重新解析并校验目标 IP、禁止重定向；健康探测与网关转发共用安全 Transport；DNS rebinding 防护可通过固定解析结果连接实现；补单测/集成测试（内网 IP、`localhost`、IPv6 回环、重定向到内网）。
- **修复风险**：中；可能限制合法本地宿主机 vLLM 场景，需要配置允许的宿主机地址/网段（例如通过管理员标签或 allowlist）。
- **是否需要进一步验证**：是（测试环境用 `submit` 账号创建指向 `http://127.0.0.1:<内部端口>` 的 external 服务，观察状态与网关转发；源码已确认无校验）。

### P1-11 Helm 默认 `configmap.simulate: true`，真实 K8s 任务会被模拟器随机判完成/失败

- **问题编号**：P1-11
- **严重程度**：P1
- **文件路径**：`helm/values.yaml:98`、`helm/templates/configmap.yaml`（config.yml 的 scheduler.simulate 渲染）、`configs/config.yml`（默认 false 且注释生产必须 false）、`internal/scheduler/scheduler.go:431-456`、`internal/bootstrap/bootstrap.go`（scheduler 总是启动）
- **相关函数/类**：Helm values/configmap、`scheduler.simulate`、`scheduler.tick`
- **具体问题**：`helm/values.yaml` 默认设置 `configmap.simulate: true`，Helm 安装的 server ConfigMap 把 `scheduler.simulate` 配成 `"true"`（string）；而 scheduler 在 K8s 模式下也始终启动（`worker.Start` 无条件启动 scheduler），`simulate` 每 500ms 将 `updated_at` 超过 2 秒的 Running 任务按 90%/10% 随机置 Succeeded/Failed，完全不管真实 K8s Job 是否仍在运行。默认 Helm 部署只要启动成功，真实计算任务会在约 2 秒后被平台错误标记终态，导致结果丢失/错误成功，同时 K8s Job 继续运行成为孤儿或产生不一致。
- **产生原因**：Helm values 为教学/演示默认值，未与生产默认对齐；`simulate` 与真实 K8s 控制器是两条并行状态写入路径，没有互斥校验；配置校验未阻止生产环境 `simulate=true`。
- **可能影响的功能**：所有通过 Helm 部署的任务提交/执行/结果状态；实验数据真实性。
- **修复建议**：将 `helm/values.yaml` 的 `configmap.simulate` 默认改为 `false`；在 `config.Validate` 或启动时如果 K8s 可用且 `scheduler.simulate=true` 则拒绝启动/输出 fatal/warning 并暴露健康状态；将 simulate 作为显式 dev 模式（与 K8s 互斥）；更新 Helm 注释/文档；增加 helm 模板断言测试。
- **修复风险**：低；若有人依赖 Helm 演示模式需显式开启模拟；需检查 `string "true"` 是否能被 viper 正确反序列化为 bool（若不能会在启动时报错，同样需修复模板去掉多余引号）。
- **是否需要进一步验证**：是（`helm template` 查看 ConfigMap 渲染结果并启动 server 验证 scheduler.simulate 值；在 K8s 集成环境运行真实任务观察 2s 后的模拟完成行为）。

### P1-12 调度器固定 LIMIT 100 且列表按 `created_at DESC`，高负载下任务永久饥饿/跨组队头阻塞

- **问题编号**：P1-12
- **严重程度**：P1
- **文件路径**：`internal/scheduler/scheduler.go:277,314,343,369,405,435`（各 list 调用）、`internal/store/task.go:183-228`（`ORDER BY created_at DESC LIMIT`）、`internal/worker/worker.go:248-263,343,928+`
- **相关函数/类**：`wakeQueued`、`wakeGang`、`wakeBlocked`、`preempt`、`simulate`、`pgStore.List/ListFiltered`、`requeueStalledTasks`、训练/推理派发 list
- **具体问题**：scheduler 每轮只拉取 `List(phase, 100, 0)`：`wakeQueued`、`wakeGang`、`wakeBlocked`、`preempt`、`simulate` 全部仅看**全局最新 100 条**（store 按 `created_at DESC` 排序），优先级排序只在页内做（`sortByPriority`）。若某满并发组有 100+ 个较新的 Queued 任务占满第一页，其他组更早/更晚的 Queued 任务位于页外，永远不会被调度（跨组队头阻塞）；老任务排在后面持续饿死；Blocked/Running 同样受影响。`requeueStalledTasks` 只取 50 条 Pending/Queued；训练派发只取 20 条、推理派发 200 条且无分页，超出部分永远不处理。
- **产生原因**：调度扫描使用简单 `List + 内存排序`，未按优先级/等待时间排序、未分页或按组查询；数据库层缺少适合调度的部分索引；worker 循环用固定小 limit 轮询。
- **可能影响的功能**：多并发组任务调度公平性、大规模队列积压、任务启动延迟、SLA。
- **修复建议**：将调度查询下沉为 SQL：按 `priority DESC, created_at ASC` 分页/游标遍历，或按 `concurrency_group` 分组查询/数据库 `FOR UPDATE SKIP LOCKED` 选取可调度任务；移除全局 LIMIT 100 假设，至少循环分页直到无数据或每轮预算用尽；为 `(phase, concurrency_group, priority, created_at)` 增加索引；统一 worker 派发/训练/推理列表分页；写基准测试验证 1000+ 任务公平性。
- **修复风险**：中；SQL/索引改动和调度顺序变化会影响既有任务优先级/公平性预期；需评测数据库负载。
- **是否需要进一步验证**：是（构造 101+ 个 Queued 任务分属不同并发组，观察第 101 个是否被调度；检查 `sortByPriority` 与状态查询；本轮基于源码逻辑确认）。

---

## P2（14 项）

### P2-01 后台循环无主从选举/租约，多副本重复触发 Cron/Sensor/Pipeline/派发

- **问题编号**：P2-01
- **严重程度**：P2（扩容高风险）
- **文件路径**：`internal/bootstrap/bootstrap.go`（每个副本调用 `worker.Start`）、`internal/worker/worker.go`（全部循环）、`internal/scheduler/scheduler.go`（每个副本启动 scheduler）、`helm/values.yaml` / HPA（如启用）
- **相关函数/类**：`worker.Start`、`runPipelineLoop`、`runTrainingDispatchLoop`、`runInferenceDispatchLoop`、`FireCronJob`、`checkSensors`、`scheduler`
- **具体问题**：所有 server 副本都会启动 scheduler 与 worker 全部后台循环，没有 leader election、PostgreSQL advisory lock、分布式租约或工作队列认领。Cron/Sensor 在多个副本各自触发（任务 ID 含秒级时间戳，可能同秒冲突/重复入队），Pipeline `drivePipeline` 读-改-写无租约可被并发推进并重复调用 MLflow `CreateRun`（无幂等键），训练/推理 CRD 派发重复创建/更新；当前 Helm 默认副本数 1 使问题未暴露，但 Chart/部署支持扩容，一旦多副本就会触发。
- **产生原因**：后台任务按单实例进程内循环设计，未引入分布式协调；`ListActivePipelines` 等无领取机制，状态推进非 CAS。
- **可能影响的功能**：Cron、Sensor、Pipeline、训练/推理派发、调度在水平扩容下的正确性。
- **修复建议**：为后台循环引入 leader election（K8s Lease/ConfigMap）或 PG advisory lock，单副本执行调度/触发/流水线推进；或把循环改成“DB 任务领取（`FOR UPDATE SKIP LOCKED` + 租约超时）”可多副本安全执行；Pipeline 状态推进用 CAS/事务；Cron/Sensor 触发用幂等键（计划时间窗口）；明确 Helm 副本数约束与 HPA 说明，补多副本集成测试。
- **修复风险**：中；引入 leader 机制需处理脑裂/租约续期；测试环境需模拟多副本。
- **是否需要进一步验证**：是（启动两个 server 实例观察同一 Cron/Pipeline/Training 是否重复创建；检查 `runInferenceExternalLoop`/Cron 触发 ID 生成逻辑）。

### P2-02 依赖不存在的上游任务时永久 Blocked，无超时/失败/告警

- **问题编号**：P2-02
- **严重程度**：P2
- **文件路径**：`internal/store/task.go:573-597`、`internal/scheduler/scheduler.go:404-428`
- **相关函数/类**：`pgStore.CheckDeps`、`scheduler.wakeBlocked`
- **具体问题**：`CheckDeps` 对每个依赖 ID 查询上游任务，若查询返回 `ErrNotFound` 时走 `return false, nil`（把缺失当成“依赖尚未 Succeeded”而非错误），依赖永远无法满足，下游任务永远 Blocked；没有超时失败、告警或事件，用户只能看到长期 Blocked。若上游任务被 `cleanupTerminal` 清理（终态 TTL 过期删除）而下依赖仍存在，也会触发同样问题（需进一步验证清理顺序/事件）。
- **产生原因**：依赖检查仅区分“满足/未满足”，未区分“上游不存在/已被清理”；缺少依赖失败传播策略（fail-fast 或超时策略）。
- **可能影响的功能**：DAG 任务提交错误、上游被清理后的下游任务、任务可观测性。
- **修复建议**：`CheckDeps` 对不存在的依赖返回明确错误/缺失依赖列表；提交时校验依赖 ID 存在或允许“等待未来任务”需有超时策略；下游在超时后转 Failed/BlockedExpired 并写事件；`cleanupTerminal` 删除上游前检查未完成下游或保留元数据；补单测覆盖不存在依赖、被清理依赖。
- **修复风险**：低-中；语义从“永久等”改为“失败/超时”需产品确认；历史 Blocked 数据需人工/脚本处理。
- **是否需要进一步验证**：是（提交 DependsOn 不存在 ID 的任务，观察状态与事件；检查 terminal cleanup 与依赖任务交互）。

### P2-03 配额检查 O(N) 全表分页扫描 + TOCTOU + 只统计 Running

- **问题编号**：P2-03
- **严重程度**：P2
- **文件路径**：`internal/logic/tasklogic.go:161-183`
- **相关函数/类**：`TaskLogic.checkQuota`
- **具体问题**：`checkQuota` 每页 `util.MaxListLimit` 循环遍历最多 offset 1,000,000 的所有 Running 任务，内存中按 `submitter` 计数；任务量大时每次提交都全表扫描，性能差。预检与 `Store.Submit` 插入之间没有原子配额扣减，可并发超限；只统计 Running，不限制 Pending/Queued 堆积（用户可无限提交等待）；`submitter` 来自请求体可绕过（P1-02）。
- **产生原因**：缺少针对 submitter+phase 的 SQL 计数字段/索引和原子配额计数；需求只按 Running 简单实现。
- **可能影响的功能**：任务提交延迟、数据库负载、配额公平/防滥用。
- **修复建议**：增加 `(submitter, phase)` 索引并用 `SELECT COUNT(*)` 或在事务中原子维护 quota counter（含 Pending+Queued+Running 或按策略）；提交事务内做配额检查/扣减；配额 key 使用 JWT actor；异步清理/过期释放；压测验证。
- **修复风险**：低-中；配额口径变化（是否计 Queued）会影响用户行为，需要产品确认。
- **是否需要进一步验证**：是（压测 10k Running 任务提交耗时；并发提交验证超额；源码已确认扫描逻辑）。

### P2-04 队列消息重复与派发无数据库原子认领，存在重复派发/令牌泄漏竞态

- **问题编号**：P2-04
- **严重程度**：P2
- **文件路径**：`internal/worker/worker.go:248-263,713-792`、`internal/logic/tasklogic.go:144-149`、`internal/queue/queue.go`
- **相关函数/类**：`requeueLater`、`requeueStalledTasks`、`dispatchOne`、`Queue.Push/Pop`
- **具体问题**：同一 task ID 可能被多次入队（requeueLater 每 500ms、requeueStalledTasks 每 10s 重扫、重复提交/并发 submitter 双入队）；`dispatchOne` 只读任务后判断 phase/JobName，再 `limiter.Acquire`、`SubmitCRD`、`SetJobName`，没有数据库原子 claim（如 `UPDATE ... SET dispatch_owner WHERE job_name IS NULL RETURNING`）或租约。两个消费者可同时通过判断，各自 `Acquire` Redis 令牌，随后 `SubmitCRD` 一方成功另一方失败释放一个令牌；若 K8s `SubmitCRD` 幂等返回已有 name（`exists` 检查通过），则第二个消费者也走成功路径并调用 `SetJobName`，导致多占一个 Redis 并发令牌且重复执行副作用。`queue.Pop` 消息出队即丢，无 ack/重试/死信。
- **产生原因**：队列只做通知不做所有权控制；消费端依赖最终一致的 DB 读；`requeueLater` 是为弥补 P1-03 的权宜方案。
- **可能影响的功能**：并发限流计数准确性、K8s CRD/Job 创建次数、任务派发幂等性。
- **修复建议**：引入 DB 原子认领（CAS `job_name IS NULL` + `dispatch_lease_until`）或在 Redis 用 `SETNX` 任务锁（带 TTL/续期）；消费前校验任务 phase/job 状态；统一入队出口避免重复入队；改用可靠队列（Redis Streams/BRPOPLPUSH 处理中列表 + ack）或 PG 队列；补并发 dispatch 单测。
- **修复风险**：中；租约过期/续期处理不当可能造成双派发或任务阻塞；需要故障恢复设计。
- **是否需要进一步验证**：是（同 ID 多条消息并发消费，统计 SubmitCRD 调用次数与 limiter 计数；`SubmitCRD` 并发 AlreadyExists 路径单测）。

### P2-05 密码找回生产不可用且 `devResetToken` 有账户接管风险；登录限流仅单副本内存态

- **问题编号**：P2-05
- **严重程度**：P2
- **文件路径**：`internal/logic/userlogic.go:176-203`（ForgotPassword/ResetPassword）、`internal/handler/authhandler.go`、`internal/handler/authratelimit.go`、`internal/config/config.go`（`auth.devResetToken`）
- **相关函数/类**：`UserLogic.ForgotPassword`、`UserLogic.ResetPassword`、`loginRateLimiter`、`ForgotPasswordHandler`/`ResetPasswordHandler`
- **具体问题**：
  1. 生产模式（`devResetToken=false`）下 `ForgotPassword` 生成重置 token 后无任何邮件/短信/管理通道投递，token 不返回给用户 → 找回密码功能实际不可用；
  2. 若运维开启 `devResetToken=true`，接口直接把 reset token 返回在 HTTP 响应中，任何人知道/枚举用户名即可请求重置并改密，构成账户接管；配置校验未阻止生产环境开启；
  3. 登录/找回密码限流使用进程内 map（`authratelimit.go`），多副本各自计数，可绕过；重启清零；验证码/锁定状态不共享；
  4. `ResetPassword` 先用掉 token 再更新密码（若 DB 更新失败 token 已失效），用户需重新申请（边界缺陷）。
- **产生原因**：缺少邮件服务集成；“开发便捷开关”与安全默认冲突；限流未用 Redis 共享存储。
- **可能影响的功能**：账户安全、密码找回可用性、登录防暴力破解。
- **修复建议**：接入邮件/企业通知通道后移除 devResetToken 或仅在 `env=dev` 且绑定 localhost 时允许并强告警；生产启动校验禁止 `devResetToken=true`；登录/找回限流改用 Redis（或共享 DB）并保留进程内快速路径；重置 token 更新密码成功后原子消费（事务）；补安全测试。
- **修复风险**：低-中；需要邮件基础设施/配置；限流改 Redis 需处理 Redis 故障策略（不能与 fail-open 冲突）。
- **是否需要进一步验证**：是（验证生产模式 forgot 响应与日志、devResetToken 开关行为、多副本登录限流绕过；源码路径已确认）。

### P2-06 实验数据血缘边写入失败被忽略，幂等重试不补齐血缘

- **问题编号**：P2-06
- **严重程度**：P2
- **文件路径**：`internal/logic/experimentdatalogic.go`（Create/enrich/血缘写边，约 1-180 行）
- **相关函数/类**：`ExperimentDataLogic.Create`、`AddExperimentLineageEdges`/store 对应方法
- **具体问题**：`Create` 先写 ExperimentData，再写血缘边；边写入失败仅 `log.Printf` 继续返回成功；注释称“重试创建会幂等补齐”，但函数开头对同 ID 已存在直接 `return existing, enrichOne(existing)`，不会重新构建缺失的 lineage 边。结果：实验数据记录存在但关系映射缺失，反查/导出关系图不完整且无法自愈。
- **产生原因**：数据与关系写入未放同一事务；幂等早退路径跳过修复逻辑；错误只日志不返回。
- **可能影响的功能**：实验数据全链路关联、按模型/超参反查、导出元数据/关系图完整性。
- **修复建议**：将 ExperimentData 与 lineage edges 放入同一 PostgreSQL 事务（或失败返回错误让调用方重试）；幂等路径检测已有记录并幂等 upsert/补齐边；增加一致性巡检（孤儿/缺边修复任务）；补失败注入测试。
- **修复风险**：低；需要事务化 store 方法，可能涉及接口签名调整。
- **是否需要进一步验证**：是（fake store 让边插入失败后重试，检查边是否补齐；源码早退逻辑已确认）。

### P2-07 推理服务 Update 校验弱于 Submit，且模型名变更缓存失效不完整

- **问题编号**：P2-07
- **严重程度**：P2
- **文件路径**：`internal/logic/inferencelogic.go`（Submit 约 85-140 行、Update 约 260-350 行、Scale 约 400+ 行）、`internal/gateway/gateway.go`（路由缓存失效 `InvalidateModelCache`）
- **相关函数/类**：`InferenceLogic.Submit`、`Update`、`Scale`、`Gateway.InvalidateModelCache`
- **具体问题**：`Submit` 校验 nodePort 范围（30000-32767）、serviceType 仅 NodePort/ClusterIP、副本上限 100、external 必须提供 endpoint；`Update` 直接接受请求字段更新 DB，缺少同等 nodePort/type/副本上限校验（可以写入非法 nodePort 或超大 min/max replicas；K8s CRD 更新失败后 worker 每轮 log，无用户可见错误）；模型名修改时只对新 `req.ModelName` 做缓存失效（旧 `svc.ModelName` 路由缓存可能残留到 TTL 过期，需进一步复核精确行）。`Scale` 的边界校验完整性待复核。
- **产生原因**：Submit/Update 两套手写校验未抽取共享校验函数；异步 CRD 同步使 DB 校验成为唯一防线，但 Update 遗漏。
- **可能影响的功能**：推理服务更新/扩缩容、K8s CRD 一致性、模型路由正确性。
- **修复建议**：抽取统一的 `validateInferenceServiceSpec` 供 Submit/Update/Scale 共用；Update 先校验后落库，CRD 更新失败需回滚状态或明确 `Degraded` 错误提示；模型名变化时同时失效旧模型与新模型缓存；补 handler/logic 表单测试。
- **修复风险**：低。
- **是否需要进一步验证**：是（Update 传非法 nodePort/type/副本验证是否接受；模型改名后网关旧路由行为；核对 Scale 实现）。

### P2-08 Webhook 回调未接线且 URL 校验存在 DNS rebinding；EventBus 无消费者、无 Outbox

- **问题编号**：P2-08
- **严重程度**：P2
- **文件路径**：`internal/webhook/webhook.go`、`internal/logic/tasklogic.go:405-413`、`internal/eventbus/eventbus.go`、`internal/store/task.go` 事件发布点、`internal/k8s/crd_types.go:52`
- **相关函数/类**：`webhook.ValidateURL`、`webhook.Send`、`TaskLogic.FireWebhook`、`eventbus.Publisher.Publish`
- **具体问题**：
  1. `FireWebhook` 在整个仓库没有调用方（grep 仅定义/自身）；K8s 内部 controller 也未使用 `TaskSpec.WebhookURL`（grep 仅字段定义/注释）；因此用户提交的 `callbackUrl` 从未收到终态回调，功能名存实亡。
  2. `ValidateURL` 在提交/发送前解析域名并校验公网 IP，但 `Send` 真正发请求时由默认 `http.Transport` 再次解析 DNS，攻击者可利用 DNS rebinding（TTL 极短域名：校验时公网、请求时 127.0.0.1/内网）绕过 SSRF 防护；虽然禁用了重定向。
  3. `eventbus.Publish` 仅 best-effort Redis Pub/Sub，发布失败静默；状态数据库更新与事件发布不在同事务/无 Outbox；全仓无 `Subscribe` 消费者，事件总线形同虚设。
- **产生原因**：事件/回调作为“第一梯队”功能加了包和字段但未接入状态机；安全校验只做解析时校验未绑定连接时 IP；事件总线未配套消费者/Outbox。
- **可能影响的功能**：任务终态通知、事件驱动集成、Webhook 模板；潜在 SSRF 内网访问（若未来接线）。
- **修复建议**：在任务到达终态的同一事务写入 outbox（或 `task_event` 已存在可作为 outbox）后由后台 dispatcher 可靠投递 webhook（带签名、重试、超时、退避、失败记录），在 worker 终态路径调用；`Send` 使用自定义 `DialContext` 解析并校验 IP/禁止重定向到内网、禁用代理环境变量；明确 EventBus 去留：要么实现消费者+Outbox 投递，要么删除该包与依赖避免误导；补回调端到端测试。
- **修复风险**：中；接线后 webhook 会成为真实网络出口，必须先完成 SSRF 加固；带外投递需要签名密钥/重试策略。
- **是否需要进一步验证**：是（提交带 callbackUrl 任务观察是否收到请求；构造 DNS rebinding 测试或审查 Transport；核对 worker/controller 是否确实未调用 Send）。

### P2-09 多项“已声明能力”仅表面实现或未接入：Clusters、Queues、Sensors、gRPC/proto/gen

- **问题编号**：P2-09
- **严重程度**：P2
- **文件路径**：`internal/handler/routes.go:59-61`、`internal/logic/*` cluster 相关、`internal/store/queue.go?`/`interfaces.go`、`internal/scheduler/scheduler.go` Sensor 代码、`proto/**`、`gen/**`、`internal/grpcx/*`、`docs/`
- **相关函数/类**：Clusters CRUD handlers/logic/store、Queue/Sensor store 方法、`scheduler.checkSensors/fireSensor`、`grpcx`、`gen` 服务
- **具体问题**：
  1. **多集群**：仅 `POST/GET/DELETE /api/v1/clusters` 做 PG CRUD；`scheduler`/`worker`/`k8s` 没有任何 cluster 选择/路由逻辑，任务/训练/推理永远下发到启动时配置的单一 K8s namespace。
  2. **层级队列**：存在 queue store CRUD 方法，但没有对外路由/handler；任务 `QueueID` 字段未参与调度约束/优先级计算。
  3. **Sensor**：`scheduler` 有 `checkSensors`/`fireSensor`（直接读 store 表并 HTTP 探测/提交任务），但没有 API 创建/管理 Sensor，外部无法正常使用；多副本会重复探测触发。
  4. **gRPC**：`proto/` 8 个 proto、8 个 service、136 个 RPC、`gen/` 8 个 Go 文件；`internal/grpcx` 具备客户端/服务端/重试/健康检查并有单测，但生产代码 `grep base/gen` 零引用，`grpcx` 也只被测试引用。所有 gRPC 接口均未作为服务运行。
  5. **EventBus/Webhook 见 P2-08**；旧 Helm Chart `deployments/helm/mini-ml-platform/` 与根 `helm/` 并存且模板不一致（旧 Chart 探针是 `/metrics`、`extraEnv` 无渲染等），部署入口二义。
- **产生原因**：先铺功能/接口/代码资产以覆盖“对标大厂”清单，但缺少端到端接线与验收；gRPC 拆分与微服务化停留在生成代码阶段。
- **可能影响的功能**：用户/评审对功能完成度预期、运维部署选择、后续微服务化方向。
- **修复建议**：冻结并标注未完成能力：Clusters/Queues/Sensors 在 UI/API 文档中移除或隐藏，补全 API+调度语义后再发布；gRPC 项目决定：要么在 README/路线图明确“预留未启用”并停止扩展，要么在真实微服务拆分时启用并补服务注册发现/配置；删除重复旧 Helm Chart，只保留一套并加 CI 模板校验；清理无用 `gen`/`grpcx` 或加编译引用检查。
- **修复风险**：低-中；删除/隐藏功能可能影响既有演示流程，需产品确认；删除 proto/gen 前确认无外部使用者。
- **是否需要进一步验证**：是（`grep` 已确认生产零引用；Clusters 可通过提交任务并修改 cluster 表验证无效果；Queues/Sensors 路由表确认缺失）。

### P2-10 CI 测试覆盖缺口：漏跑已存在测试包、16 个包零测试、E2E/Lighthouse/protoc 门禁缺失

- **问题编号**：P2-10
- **严重程度**：P2
- **文件路径**：`.github/workflows/ci.yml`（backend-test 包列表、backend-lint、web test、proto-check）、`Makefile:6-12`、`web/package.json`、`web/e2e-ui/`
- **相关函数/类**：CI jobs、Makefile `test-unit`/`test-integration`/`test-api`、Vitest/Playwright/Lighthouse 脚本
- **具体问题**：
  1. CI `backend-test` 只列 13 个包（`util, model, config, auth, cron, tracing, mapping, handler, logic, k8s, swagger, grpcx, store`），漏跑有测试的 `cache, gateway, limiter, provider, ratelimit`；Makefile `test-unit` 同样漏。
  2. 16 个 internal 包无任何单测：`bootstrap, constants, cron, errcode, eventbus, metrics, migration, mlflow, queue, redisx, scheduler, svc, tracing, types, webhook, worker`（其中 `cron` 甚至被列入 Makefile test-unit 但无测试文件）；调度器/派发/队列/事件/回调等高风险逻辑零单测。
  3. 前端 CI 只跑 `vue-tsc`、`vitest`（且 backend-lint 前未构建 dist 的 P0-01 另计）；`web/e2e-ui`（Playwright/Lighthouse）未接入 CI，Lighthouse ≥90、多浏览器兼容、可访问性目标无法持续验证。
  4. CI 无 `protoc`，proto-check 在 `command -v protoc` 为假时只警告跳过；OpenAPI 生成物漂移虽有 `-check`，但 proto 契约未真正门禁。
  5. `tests/integration`/`test-api.sh` 未在 CI 运行；store testcontainers 测试依赖 runner Docker（无显式 docker 服务/健康检查），稳定性待验证。
- **产生原因**：CI 列表按旧包维护未及时更新；新增 core 模块未补测试；性能/无障碍验收停留在本地脚本。
- **可能影响的功能**：回归防护（尤其调度/派发/训练/导出/网关核心逻辑）、发布信心、后续重构安全性。
- **修复建议**：CI 改为 `go test -race ./...`（或显式覆盖所有包），store 集成测试在明确 Docker 环境运行；为 scheduler/worker/queue/eventbus/webhook 等补核心单测/假时钟/假 K8s/假 Redis 测试；将 Playwright E2E 与 Lighthouse 检查纳入 CI（或夜间门禁）并设阈值；CI 安装 protoc 并执行 `make proto-check`；运行 `make arch-check` 与重复扫描作为门禁并逐步收紧白名单。
- **修复风险**：低；补测试与 CI 时长增加；集成测试需 Docker 环境。
- **是否需要进一步验证**：是（查看 CI 实际运行日志/本地 `go test ./...` 结果；本轮仅做静态清单核对）。

### P2-11 配置、部署与文档漂移：开发默认密钥、Go 版本不一致、双 Helm Chart、探针/镜像标签、过时 README/死分支

- **问题编号**：P2-11
- **严重程度**：P2
- **文件路径**：`configs/config.yml`、`deployments/Dockerfile`、`go.mod`、`helm/Chart.yaml`、`helm/values.yaml`、`helm/templates/server-deployment.yaml:64-73`、`deployments/helm/mini-ml-platform/*`、`README.md:284-291`、`internal/bootstrap/bootstrap.go:122-130`、`docs/project-audit/*`（旧）
- **相关函数/类**：配置默认值、Helm 模板/探针、Docker 基础镜像、README 启动说明
- **具体问题**：
  1. `configs/config.yml` 提交开发默认值：`gateway.apiKeys: [sk-mini-inference-dev]`（公开已知 Key，`Submitter` 校验不拒绝）、`db.password: postgres`、`minioadmin` 等；`helm/values.yaml` 也默认 `DB_PASSWORD: postgres`/`AUTH_SECRET: ""`；若直接使用 config.yml 启动（如 dev compose 配置了已知 key），网关静态 Key 可被仓库外人员使用（低门槛未授权推理消费）。
  2. `deployments/Dockerfile:3` 使用 `golang:1.25` 而 `go.mod` 要求 `go 1.26.0`；构建依赖自动下载 toolchain 或失败。
  3. Helm Chart 版本 `0.4.0`（`helm/Chart.yaml:5-6`）与镜像默认 tag `0.1.0`（`helm/values.yaml:12`）不一致；`helm/templates/server-deployment.yaml:64-73` 用 `/metrics` 作为存活/就绪探针（监控端点非健康检查）；`helm` 与 `deployments/helm/mini-ml-platform/` 两套 Chart 并存；旧 Chart `migrate-job` 与新版不一致（旧发现已修复部分，但入口二义）。
  4. README 仍写 `cd deployments/web`（实际在 `web/`），快速开始 `go run ./cmd/server` 未提及必须设置 `AUTH_SECRET`/`GATEWAY_API_KEYS` 才能通过校验（与 P0-03 冲突）；`bootstrap.go:122-130` 保留不可达 dev 分支与 `configs/config.yml`“空字符串=dev模式”注释矛盾。
  5. 旧 `docs/project-audit`（2026-12-26）曾写 `cmd/server/main.go` 1102 行、`deployments/web`、33 迁移、6 proto、前端无测试等过时信息（本轮已覆盖，但其他 `docs/` 多轮文档混杂，需标记版本）。
- **产生原因**：配置/文档未随安全加固和重构同步；两套部署资产并行演进；缺少配置 schema 校验与部署模板测试。
- **可能影响的功能**：安全基线（默认密钥）、构建/部署一致性、运维健康判断、新人上手。
- **修复建议**：清理提交的默认敏感值，示例配置使用占位符并要求环境变量；启动校验可增加对已知开发 Key 的拒绝；统一 Go 版本（Dockerfile 与 go.mod）；删除旧 Helm Chart，统一探针为 `/healthz`（或提供专用 readiness/liveness 路由）；对 Chart version/image tag 做关联校验；更新 README/注释并删除不可达分支（或实现显式 dev 模式）；文档加生成日期与事实源引用。
- **修复风险**：低；需同步更新部署 values 与文档。
- **是否需要进一步验证**：是（检查 `configs/config.yml` 在 compose/Helm 渲染后的实际值；运行 helm template 与 README 步骤验证；旧 Chart 是否仍被引用需确认）。

### P2-12 架构分层违规与接口膨胀：Store 依赖 HTTP DTO/运行时断言、Logic 依赖 Gateway、Gateway 依赖 Store、158 方法/20 any

- **问题编号**：P2-12
- **严重程度**：P2
- **文件路径**：`internal/store/interfaces.go`（158 方法/20 any）、`internal/store/task.go`（`CreateTemplate` 类型断言）、`internal/gateway/security.go:95`、`internal/logic/{aiassistlogic,batchinferencelogic,playgroundlogic}.go`、`internal/types/types.go`（引用 `internal/mlflow`）、`internal/svc/servicecontext.go`
- **相关函数/类**：`Store` 接口、`CreateTemplate`、`Gateway.PlaygroundCall*`、`ServiceContext`
- **具体问题**：详见 `DEPENDENCY_MAP.md` §3 与 `CODE_QUALITY_AUDIT.md` §2.1：存储层 import HTTP `types` 并运行时断言 `*types.TemplateReq`；logic 包直接调用网关具体实现；gateway 为哨兵错误 import 具体 store；DTO 引用 MLflow 客户端模型；Store 接口 158 方法/20 处 `any`，`ServiceContext` 宽依赖。虽无 Go 包级循环依赖，但概念层回指严重，是 P1-03/P1-04/P1-12 等状态机分散的结构性根因，测试替代成本高。
- **产生原因**：演进中不断把新领域方法塞进同一个 Store/ServiceContext；为图便跨层直接调用；缺少接口边界与依赖倒置约束（architecture 门禁白名单未覆盖）。
- **可能影响的功能**：全部业务模块的可维护性/可测试性、重构影响面、编译期安全（`any` 断言）。
- **修复建议**：按领域拆分 Store 接口（`TaskStore/TrainingStore/ExperimentStore/IDEStore/...`）并逐步消除 `any`；把 `types` 从 store 移除，store 只接收 `model`/领域输入；将模板创建改为显式结构体参数；在 logic 与 gateway 间抽取 `InferenceService` 接口（由 gateway 实现）并置于中立包，或让 gateway 依赖 logic 的用例层；gateway 使用 `errors.Is(err, store.ErrNotFound)` 改为注入 sentinel/接口错误；把 `types` 中 MLflow 类型替换为本地 DTO 映射；逐步收窄 `ServiceContext` 为构造依赖。先加架构门禁禁止 `store → types`、`logic → gateway`、`types → mlflow`。
- **修复风险**：高；跨包重构影响面广，必须现有测试保护并分模块推进（建议先拆接口/消除类型断言，再移动依赖）。
- **是否需要进一步验证**：否（源码/依赖清单已确认；具体重构范围需实施前评估）。

### P2-13 前端大组件、构建体积、请求健壮性与安全基线问题

- **问题编号**：P2-13
- **严重程度**：P2
- **文件路径**：`web/src/views/IdeView.vue`（1904 行）、`web/src/views/ReposView.vue`（830 行）、`web/vite.config.ts`、`web/src/shared/api/client.ts`、`web/src/stores/auth.ts`、`web/src/shared/components/ide/CodeEditor.vue`、全部 `.vue`（86 处内联 style）
- **相关函数/类**：`client.request`、`authStore`、CodeEditor/manualChunks、IdeView/ReposView
- **具体问题**：
  1. 巨型单文件组件（`IdeView` 1904 行、`ReposView` 830 行），逻辑/模板/样式高度耦合，维护与测试困难；`web/src` 中 86 处内联 `style="..."` 阻碍统一样式与响应式/无障碍审查。
  2. Vite 将 CodeMirror chunk 打成 702.56 kB（gzip 246.86 kB），超过 500 kB 告警阈值；虽然路由懒加载使首屏不加载 IDE chunk，但 IDE 页面加载/低端设备仍受影响；可按语言/功能进一步拆分动态 import。
  3. API 客户端 fetch 无超时与 AbortController，慢请求/断网可能长期挂起；非 JSON 错误响应处理粗糙；`downloadFile` 点击后立即 `URL.revokeObjectURL`，Safari 等浏览器存在下载失败风险；`fetchMe` 网络失败时角色为空可能导致路由守卫误跳 403。
  4. JWT 存 localStorage，无 HttpOnly/Secure Cookie 方案；安全响应头（CSP 等）本轮未在代码中检索到明确配置（标注待验证）。
  5. E2E/Lighthouse/无障碍（WCAG 键盘/屏幕阅读器）未纳入 CI，无法证明前轮的性能/兼容性目标持续成立。
- **产生原因**：快速迭代以页面为单位堆叠功能；性能优化只做了路由懒加载；缺少前端架构约束（组件行数/内联样式/请求封装规范）与门禁。
- **可能影响的功能**：IDE/仓库页面体验与可维护性、首屏/路由性能、弱网/异常恢复、安全基线。
- **修复建议**：拆分 `IdeView`/`ReposView` 为容器 + 子组件 + composables（按文件树、编辑器、版本管理、实验运行、AI 助手分拆）；抽离 AI 并内联样式到设计 token/class；CodeMirror 按需动态导入语言包，精简单元 chunk；API client 增加超时（AbortSignal.timeout/控制器）、统一错误模型与重试；延后 revokeObjectURL 或使用 `<a download>`；评估改用 HttpOnly Cookie/短期 token 方案并加安全头；将 Playwright 核心流程 + axe/Lighthouse 接入 CI。
- **修复风险**：中；大组件拆分/状态迁移需回归 E2E；拆 chunk 可能引入加载状态处理；Cookie 认证改造影响后端。
- **是否需要进一步验证**：是（Lighthouse/E2E/axe 重新检测；跨浏览器下载测试；grep 安全头确认；当前结果引用前轮基线 + 静态统计）。

### P2-14 请求解析/错误响应/鉴权细节不一致与死代码

- **问题编号**：P2-14
- **严重程度**：P2
- **文件路径**：`internal/handler/taskhandler.go:28-36`、`internal/handler/jsonbody.go`、`internal/handler/templategalleryhandler.go`、`internal/handler/quickstarthandler.go`、`internal/logic/tasklogic.go:209,225-235`、`internal/logic/tasklogic_test.go:10-28`、`internal/gateway/gateway.go:170-225`、`internal/gateway/security.go:93-113`、`internal/auth/auth.go`、`internal/errcode/errcode.go`
- **相关函数/类**：`TaskSubmitHandler`、`decodeJSONBody`、`parseLabelFilter`、`matchLabels`、`ModelsHandler`、`lookupAPIKeyByCache`、`auth.Parse`、`TokenVersion`
- **具体问题**：
  1. 解析方式不统一：task 提交用 `httpx.Parse`，IDE/导出等用自研 `decodeJSONBody`（1MB 限制、`DisallowUnknownFields` 等语义不同）；`templategalleryhandler.go`/`quickstarthandler.go` 对 `httpx.Parse` 错误 `_ =` 忽略（畸形 query 静默使用零值）；`decodeJSONBody` 只 Decode 第一个 JSON 值，不检查尾随垃圾数据；不同 handler 返回 400/422/500 语义不一致（`errcode` 将校验错误映射 422，部分内置库返回 400/405 非 envelope 格式）。
  2. 错误信息泄漏：`TaskSubmitHandler` 500 时直接 `WriteError(..., err.Error())`，可能暴露 SQL/内部错误；其他 handler 大多用固定 defaultMsg，风格不统一。
  3. 死代码/语义漂移：`matchLabels` 仅 `tasklogic_test.go` 使用，生产 `ListTasks` 已改用 `parseLabelFilter`；`parseLabelFilter` 对畸形（无 `=`）filter 项静默忽略，若全部畸形则退化为无过滤返回全部任务（旧 BUG-7 语义变化）。
  4. 网关：`ModelsHandler` 调 `g.authenticate` 丢弃返回 Identity（`_, status, msg`），未按 API Key `AllowedModels` 过滤返回模型列表；`lookupAPIKeyByCache` 对 DB 非 `ErrNotFound` 错误返回 false → 上游统一 401 `invalid api key`（DB 故障误报）；`InvalidateAPIKeyCache` 只清本进程缓存，多副本吊销存在缓存 TTL 延迟。
  5. 认证：`auth.Parse` 仅校验 HMAC 家族，未固定 `HS256`（接受 HS384/HS512）；JWT 无 issuer/audience/刷新/吊销列表（`TokenVersion` 查库可以吊销，但每次请求一次 DB 查询）；`/auth/login` 在 `authSvc == nil || !UserStore.Available()` 时返回 200 + `constants.DevToken`（生产配置校验后通常不触发，但 UserStore 降级/测试注入时行为误导）。
- **产生原因**：不同时期/模块由不同实现拼接；公共解析/鉴权工具未统一；旧测试未同步清理；缺少契约测试覆盖非 envelope 错误、授权范围和畸形输入。
- **可能影响的功能**：API 稳定性与契约一致性、错误可诊断性、网关模型列表权限、认证健壮性。
- **修复建议**：统一请求解析工具（推荐全部使用带限制/严格错误/统一 400/422 语义的 `decodeJSONBody` 或全部用 go-zero 并统一错误映射）；禁止忽略解析错误；500 只返回统一文案并记录内部错误 ID；删除 `matchLabels` 或改测试覆盖 `parseLabelFilter` 并拒绝畸形 filter；`ModelsHandler` 用返回的 Identity 过滤 AllowedModels；API Key DB 错误映射 503；吊销缓存用 Redis Pub/Sub 广播或缩短 TTL；JWT 固定 HS256 + 校验 issuer/audience；补契约测试。
- **修复风险**：低-中；严格解析可能拒绝旧客户端携带未知字段/尾随数据的请求，需要兼容/灰度；JWT 收紧需评估现有 token。
- **是否需要进一步验证**：是（调用 templategallery/quickstart 畸形参数、task submit 触发内部错误观察响应、网关模型列表与 Key allowedModels 对比、auth.Parse 传 HS384 token 验证；源码已确认大部分）。

---

## P3（3 项）

### P3-01 源控与遗留资产混乱：200 条未提交变更、`web/legacy` 7 个跟踪文件、旧文档与多轮报告混杂

- **问题编号**：P3-01
- **严重程度**：P3
- **文件路径**：仓库根 `git status --porcelain`（200 条）、`web/legacy/`（7 个 tracked 文件）、`docs/**`（多轮报告/旧审计/方案）、根目录 `server`（旧二进制）、`ITERATION_LOG.md` 等
- **相关函数/类**：无（工程资产/版本管理）
- **具体问题**：大量未提交/未跟踪变更使发布与审计基线不稳定；旧前端 `web/legacy` 仍被跟踪；`docs/` 混杂多轮中文/英文报告与旧审计，读者难辨最新事实源；旧审计文档曾含过时事实；工作区可能有临时/历史二进制（`server` 56MB，需确认是否 track/ignore）。
- **产生原因**：迭代中缺少提交边界与文档归档规范；历史迁移未清理。
- **可能影响的功能**：团队协作、回溯、发布可复现性、审计可信度。
- **修复建议**：按功能分批提交/整理 PR，禁止巨型工作区；清理/归档 `web/legacy`（确认无引用后删除或移到 archive）；`docs/` 建立索引并明确当前有效文档（本轮 `docs/project-audit/2026-12-28` 可作为基线）；将临时二进制加入 `.gitignore`/移除；每个迭代更新 `ITERATION_LOG.md`。
- **修复风险**：低；删除遗留文件前需确认无外部引用。
- **是否需要进一步验证**：是（确认 `server` 是否被跟踪、`web/legacy` 是否还有构建/导入引用）。

### P3-02 小边界与前端体验问题：密码重置事务顺序、下载 URL 立即 revoke、SSE 分片、登录降级占位 Token 等

- **问题编号**：P3-02
- **严重程度**：P3
- **文件路径**：`internal/logic/userlogic.go`、`internal/handler/taskhandler.go:350-374`、`web/src/shared/api/client.ts`、`web/src/stores/auth.ts`、`web/src/shared/composables/useSSEStream.ts`
- **相关函数/类**：`ResetPassword`、`sseFrameWriter.Write`、`downloadFile`、`fetchMe`、`useSSEStream`
- **具体问题**：
  1. `ResetPassword` 先标记 token 已用再更新密码，若更新失败 token 浪费（需重申请）；可在同一事务中更新密码+消费 token。
  2. SSE `sseFrameWriter.Write` 对每个 Write chunk 直接按 `\n` 切分，跨 chunk 的日志行会被拆成两条 SSE 事件；日志可读性略受影响（K8s log stream 4KB 分块可能正好落在行中）。
  3. 前端 `downloadFile` 在 `a.click()` 后立即 `URL.revokeObjectURL`，部分浏览器（尤其 Safari）可能尚未开始下载就失效；应 `setTimeout` 延迟 revoke。
  4. 路由守卫 `fetchMe()` 网络失败/非 401 时返回为空，权限路由可能直接跳 `/403` 而非提示重试/离线状态；`client.request` 忽略 HTTP `res.ok`，仅看 `code`，非 JSON 错误响应（405/413/502）错误提示不友好。
  5. `LoginHandler` 在 `authSvc == nil || !UserStore.Available()` 时返回 `constants.DevToken` 占位 token（真实 JWT 中间件启用时不可用，行为误导；需确认 `Available()` 何时为 false）。
  6. `TaskLogic.ListTasks` 对 `limit/offset` 字符串解析错误被忽略（`strconv.Atoi` 错误丢弃 → 默认值），无显式 400；`sortByPriority` 等实现仅在页内排序。
- **产生原因**：细节未覆盖；缺少跨浏览器/弱网测试。
- **可能影响的功能**：密码重置、SSE 日志展示、导出下载、未授权/离线体验、错误提示。
- **修复建议**：重置密码事务化；SSE 增加行缓冲跨 chunk 拼接；延迟 revoke；API client 统一 `res.ok`/超时/错误提示；清理/限制 dev 占位 token 分支；参数解析严格返回 400；SSE 使用标准事件 id/retry。
- **修复风险**：低。
- **是否需要进一步验证**：是（浏览器实测下载/断网/长日志行拆分；检查 `UserStore.Available()` 实现）。

### P3-03 重复代码与测试基线待复核（`model/inference` ↔ `types`、`parseObject` 等）；既有门禁白名单覆盖有限

- **问题编号**：P3-03
- **严重程度**：P3
- **文件路径**：`internal/model/inference.go:118` ↔ `internal/types/types.go:598`（前轮重复扫描 23 行）、前端 `parseObject` 三处（前轮基线，需复核具体文件）、`scripts/architecture/check_architecture.py` 白名单、`scripts/architecture/duplicate_scan.py`、`web/src/shared/utils/json.ts`
- **相关函数/类**：模型/类型结构定义、`parseObject`、架构门禁脚本
- **具体问题**：模型层与 HTTP 类型层存在重复字段结构块（约 23 行重复基线）易产生双份维护；前端 `parseObject` 工具曾存在 3 处重复实现（本轮未逐文件确认，标待验证）；`check_architecture.py` 通过但白名单覆盖不全（本轮未重跑），未能阻止 store→types、logic→gateway 等倒置；`duplicate_scan.py --min-lines 14 --fail-above 2` 阈值允许 2 块重复，现有重复不触发门禁。
- **产生原因**：DTO/领域模型未统一映射；前端工具函数复制粘贴；架构门禁为兼容现状设置过宽白名单/阈值。
- **可能影响的功能**：长期可维护性、修改字段时漏改风险、接口契约一致性。
- **修复建议**：明确领域模型与 API DTO 边界并统一转换函数/生成工具；前端抽公共 `parseObject`（若仍重复）并加 lint/重复扫描；收紧架构门禁与重复扫描阈值，修复一项风险后立即从白名单移除对应条目；在 CI 运行门禁。
- **修复风险**：低。
- **是否需要进一步验证**：是（重跑 `duplicate_scan.py`/`check_architecture.py` 与前端 grep 确认具体重复行；本轮未重跑脚本）。

---

## 待验证清单（汇总，避免把风险写成 Bug）

| 编号 | 待验证点 | 建议验证方式 |
|---|---|---|
| P0-01/P0-02 | 干净环境 CI/Docker/Makefile 构建失败的具体报错 | 干净 clone 或 CI 运行 `docker build`、`make build`、`go build ./cmd/server` |
| P0-03 | Helm/Compose 渲染后 `config.Load` 的精确错误；`simulate: "true"` 字符串是否被 viper 解码为 bool | `helm template` + 启动容器日志；viper 单测 |
| P0-04 | 任意文件读取端到端可利用性（API 权限、容器可读范围） | 测试环境 submit 账号调用 model-versions/exports 指定 `/etc/passwd` 并下载 |
| P1-01 | 跨用户访问核心资源是否无任何前置过滤 | 双账号 API 越权用例 |
| P1-02 | 配额绕过与 submitter 伪造的 API 表现 | 提交带空/他人 submitter 的任务并查配额 |
| P1-03/P1-04/P2-04 | 依赖任务卡 Running、CRD 失败泄漏名额、重复消息并发派发的运行时复现 | fake queue/K8s 单测 + 真实 Redis/PG 集成 |
| P1-05 | Redis 启动/运行时宕机后任务与限流行为，是否可自恢复 | 关闭 Redis 启动 server / 运行中断开恢复 |
| P1-06 | 数组部分失败重试、并发同 ID 行为 | 模拟第 N 条插入失败 + 并发提交测试 |
| P1-07 | 训练取消在 K8s 删除失败/竞态下的 CRD 残留 | fake K8s Delete 返回错误的单测/集成 |
| P1-08 | 无 K8s 模式 Pending/取消/训练/流水线/推理 external 探测实际行为 | Compose 无 K8s 启动，逐功能调用 |
| P1-09 | 导出/批量推理超时、panic、重启后的状态与本地 `/tmp` 多副本下载 | 故障注入/重启测试/多副本部署 |
| P1-10 | external endpoint SSRF 的实际可达范围（网关/控制器/网络策略） | 创建指向本地测试 HTTP 服务的 external 服务并观察请求 |
| P1-11 | Helm 默认 simulate 对真实 K8s 任务的误完成 | K8s 集成环境部署 Helm Chart 并运行真实任务 |
| P1-12 | 100+ 任务饥饿与跨组队头阻塞 | 构造 101+ Queued 任务基准/scheduler 单测 |
| P2-01 | 多副本 Cron/Pipeline/Training 重复触发 | 两副本本地/K8s 运行并统计重复 |
| P2-03 | 配额查询性能与并发超限 | 10k Running 任务压测 + 并发提交 |
| P2-05 | 找回密码生产行为、devResetToken 开关、多副本登录限流 | API 测试 + 多实例 |
| P2-07 | Update 接受非法 nodePort/type/副本与旧模型缓存残留 | handler/logic 测试 + 网关请求 |
| P2-08 | Webhook 未触发与 DNS rebinding 可利用性 | callback 测试服务器 + 短 TTL 域名模拟 |
| P2-09 | Clusters/Queues/Sensors/gRPC 无引用/无路由 | grep 已确认大部分；补充动态验证 |
| P2-10 | 本地 `go test ./...`、CI 漏跑包与 E2E/Lighthouse 现状 | 运行测试与 CI 日志复核 |
| P2-11 | config.yml 默认 Key 在 dev compose 是否生效；旧 Chart 使用情况 | 启动后调用 `/v1/models`；检索部署引用 |
| P2-13 | 前端安全头/无障碍/Lighthouse/跨浏览器验收 | Lighthouse/axe/Playwright；grep 安全头配置 |
| P2-14 | `auth.Parse` 是否接受 HS384 token；`UserStore.Available()` 触发场景 | 单测/调用验证 |
| P3-01/P3-03 | `web/legacy` 引用、`server` 二进制跟踪状态、重复扫描与 parseObject 位置 | `git ls-files`、重跑 `duplicate_scan.py`、`grep parseObject` |