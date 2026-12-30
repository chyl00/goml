# Mini ML Platform 故障排查手册

面向运维/开发的值班手册：**先定位故障层 → 再用命令/指标确认 → 最后按预案处理**。
适用部署形态：本地 docker compose（all-in-one :8080）、生产 docker-compose.prod.yml（BFF :8088 + 9 个角色服务）与 Helm（K8s）。问题上报前请附：现象、日志关键字、`GET /api/v1/stats`、相关 Grafana 面板截图。

---

## 0. 快速定位路径

```
用户反馈问题
  │
  ├─ 服务起不来？ ──────────────► 第 1 节 启动/依赖故障
  │
  ├─ API 报错/超时？ ──────────► 第 2 节 HTTP 层排查
  │
  ├─ 任务卡 Pending/Queued？ ──► 第 3 节 任务流转排查
  │
  ├─ 任务一直 Running？ ───────► 第 4 节 K8s / CRD / Controller 排查
  │
  ├─ 状态不一致/回写异常？ ────► 第 5 节 对账与状态机排查
  │
  ├─ 登录/鉴权失败？ ──────────► 第 6 节 鉴权排查
  │
  ├─ 回调/定时/事件没触发？ ──► 第 7 节 扩展能力排查
  │
  └─ 整体变慢/指标异常？ ──────► 第 8 节 性能与监控排查
```

**黄金排障三件套**（任何问题先拿这三样，80% 问题能定位）：

```bash
# ① 服务日志（看关键字：ping db / redis unavailable / k8s client unavailable / reconcile / dispatch）
docker compose -f deployments/docker-compose.yml logs --tail=200 server     # 本地 all-in-one
# 生产：docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml logs --tail=200 bff ide ...
kubectl -n compute logs deploy/compute-platform-server --tail=200

# ② 任务当前状态与事件时间线
curl -s localhost:8080/api/v1/tasks/<id> | jq
psql -h localhost -U postgres -d compute -c \
  "SELECT from_phase, to_phase, reason, created_at FROM task_event WHERE task_id='<id>' ORDER BY id;"

# ③ 指标
curl -s localhost:8080/metrics | grep -E 'tasks_by_phase|queue_depth|reconcile_errors_total|http_inflight'
```

---

## 1. 启动 / 依赖故障

| 现象 | 日志关键字 | 原因 | 处理 |
|---|---|---|---|
| 进程直接退出 | `load config: ...` | 配置加载失败（YAML 语法/路径错误） | 检查 `configs/config.yml` 或 `CONFIG_PATH`；`docker compose config` 校验 |
| 进程直接退出 | `open db: ...` / `ping db: ...` | PG 未就绪或 DSN 错误 | 确认 PG 存活：`pg_isready -h <host> -p 5432`；核对 `DB_HOST/DB_PORT/DB_USER/DB_PASSWORD/DB_NAME/DB_SSLMODE` |
| 进程直接退出 | `ping db: ... 先执行 migrations/...` | 数据库连上但表不存在 | 执行内置迁移（`./server -migrate=all` 或 `bff -migrate=all`，54 个迁移幂等） |
| 启动成功但无任务执行 | `redis unavailable` | Redis 连不上 → 队列/限流/幂等缓存禁用，submit 退化为直发 K8s（无集群时任务停在 Pending） | 启动 Redis；确认 `REDIS_ADDR`、compose 服务名 `redis:6379` |
| 启动成功但无任务执行 | `k8s client unavailable` | 无可用 kubeconfig（KUBECONFIG / ~/.kube/config / in-cluster 均失败） | 本地：确认 `~/.kube/config`；K8s 内：确认 ServiceAccount 与 RBAC 已挂载 |
| 启动成功但任务不跑 | `controller started` 缺失 | 未连上 K8s → Controller/Reconcile 不启动 | 同上；K8s 可用后再看 Controller |
| 端口冲突 | `Address already in use` | 8080 被占用 | `ss -lntp \| grep 8080` 或改 `ADDR` |

**健康检查基线**：

```bash
curl -s localhost:8080/metrics | head -5        # 200 且有指标输出（生产需 Bearer TOKEN）
curl -s localhost:8080/api/v1/stats             # 返回各 phase 计数
# 生产统一入口（BFF）
curl -fsS http://100.74.90.37:8088/healthz && curl -fsS http://100.74.90.37:8088/readyz
```

---

## 2. HTTP 层排查

| 状态码 | 含义 | 排查 |
|---|---|---|
| 401 | 无 token / token 无效或过期 | 见第 6 节 |
| 403 | 权限不足（RBAC） | 查 `internal/auth/route_permissions.go` 所需权限码 vs `/api/v1/auth/me` 返回的 `permissions`；admin 全通 |
| 404 | 任务不存在 / 已被 TTL 清理 | 查 PG `task` 表；终态超 `scheduler.terminalTTLHours` 会被清理（属预期） |
| 422 | 参数校验失败 | 看响应 `data` 和必填项（如 `id`/`image` 缺失） |
| 429 | 限流或租户配额超限 | 限流：`rateLimit.rules`；配额：`quota.submitQuota`；响应带 `Retry-After` |
| 503 | 依赖不可用（如日志流时无 K8s 连接） | 检查 k8s client 是否就绪 |

**限流误杀排查**：

```bash
# 限流计数 key（固定窗口，60s TTL）
redis-cli --scan --pattern 'ratelimit:*'
redis-cli get 'ratelimit:POST /api/v1/tasks:<minute>'
```

- Redis 不可用时限流 **fail-open**（放行），不会导致 429——如果仍疯狂 429，说明限流规则配置偏低或客户端重试风暴。

**请求量/延迟看板**：Grafana「HTTP 请求速率（按路径）」「HTTP 延迟 P95」「HTTP 错误速率（4xx/5xx 按状态码）」。

---

## 3. 任务流转排查（Pending / Queued / Blocked）

先查任务事件时间线，再看状态对应的阻塞点：

```bash
psql -h localhost -U postgres -d compute -c \
  "SELECT phase, attempt, message, concurrency_group, queue_id, depends_on, job_name
   FROM task WHERE id='<id>';"
```

### 3.1 任务停在 Pending

| 检查项 | 命令/指标 | 结论与处理 |
|---|---|---|
| 是否入队 | `redis-cli LLEN compute:tasks:pending`、`queue_depth` 指标 | 为 0 说明 submit 未入队（Redis 曾不可用或 submit 退化为直发），检查服务日志 |
| Worker 是否在消费 | 日志 `dispatch worker started`；是否有 `dispatch: pop` 报错 | 无 Worker：检查是否 Redis/K8s 未就绪（Worker 需要两者都在） |
| 下发 CRD 失败 | 日志 `dispatch <id>: submit crd: ...` | 查错误：RBAC 无权创建 `tasks.compute.io`、CRD 未安装（`kubectl get crd tasks.compute.io`）、namespace 不存在 |
| 并发名额满 | `concurrency_in_use` 指标；`redis-cli get compute:concurrency:<group>` | 名额未释放见 3.3；Worker 会把任务重新 Push 回队列，等名额释放后重试 |

### 3.2 任务停在 Queued

Queued = 并发分组名额已满，调度器每 tick 重试 `AcquireSlot`：

- 检查分组上限：`CONCURRENCY_LIMITS="gpu:2,cpu:10"` 或配置 `scheduler.concurrencyLimits`
- 检查占用：`concurrency_in_use` 指标 / `redis-cli get compute:concurrency:<group>`
- **名额泄漏**（占满但无 Running 任务）：见 3.3

### 3.3 并发名额泄漏（队列不动、并发水位不降）

典型触发：下发 CRD 失败后释放、进程在 Acquire 之后崩溃、手工改库。

```bash
# 对比：Redis 计数 vs PG 中 Running 任务数
redis-cli get compute:concurrency:<group>
psql -h localhost -U postgres -d compute -c \
  "SELECT concurrency_group, count(*) FROM task WHERE phase='Running' GROUP BY 1;"
```

- 差异明显 → 先确认无真的在跑的 Pod，再修正计数（应急）：

```bash
redis-cli decr compute:concurrency:<group>   # 按差额逐次修正，或直接 set 为实际 Running 数
```

- 调度器/派发路径在 `dispatchOne` 下发失败时会 `lim.Release`，对账进入终态时也会 `Release`；若仍泄漏，重点查服务重启时序与 Redis 持久化（重启丢计数 vs 重启重放）。

### 3.4 任务停在 Blocked

Blocked = `depends_on` 上游未全部 Succeeded：

```bash
psql -h localhost -U postgres -d compute -c \
  "SELECT id, phase FROM task WHERE id IN (SELECT jsonb_array_elements_text(depends_on) FROM task WHERE id='<id>');"
```

- 上游 Failed/Cancelled → 下游永远 Blocked（设计如此）：修复/重提交上游，或取消下游重提
- 上游已完成但下游未唤醒 → 查是否有 `scheduler: transition blocked→...` 报错，或上游终态时 `WakeDependents` 失败（看服务日志）
- DAG 可视化确认依赖：`curl -s localhost:8080/api/v1/tasks/<id>/dag | jq`

### 3.5 任务被清理（404）

终态任务（Succeeded/Failed/Cancelled/TimedOut）超过 `scheduler.terminalTTLHours`（默认 24h）会被调度器删除 `task` 行；`task_event` 保留。
日志关键字：`scheduler: cleaned up N terminal tasks (TTL=24h)`。属预期，不是故障。

---

## 4. K8s / CRD / Controller 排查

**分层心智模型**：`PG phase`（业务真相） → `Task CRD`（声明意图） → `Job`（执行） → `Pod`（容器）。

```bash
# 1) CRD 是否存在
kubectl get crd tasks.compute.io
kubectl get tasks.compute.io -n <ns> -o wide        # 列名含 PHASE / JOB
kubectl describe task <crd-name> -n <ns>

# 2) CRD 对应的 Job / Pod
kubectl get job -n <ns> -l compute.io/task-id=<task-id> -o wide
kubectl describe job <job-name> -n <ns>
kubectl get pod -n <ns> -l compute.io/task-id=<task-id>
kubectl logs -n <ns> -l compute.io/task-id=<task-id> --tail=100
```

| 现象 | 排查 | 处理 |
|---|---|---|
| `dispatch` 报错创建 CRD 失败 | `kubectl get crd tasks.compute.io`；RBAC 是否有 `tasks.compute.io` 的 create 权限；CRD 的 scope/namespace | 安装 `deployments/crd.yaml` 或 Helm（含 crd.yaml）；补齐 RBAC |
| CRD 在、Job 不存在 | Controller 日志 `controller: ensure job ...` 是否有错误；Controller 是否在跑（`controller started`） | 修权限/namespace；Controller 每 5s 调和，恢复后自动补建 Job |
| Job 存在、Pod Pending | `kubectl describe pod` 看事件：CPU/内存不足、GPU 不可调度、污点不匹配、镜像拉取失败 | 资源/节点问题；Spot 任务需 Spot 节点池 |
| Pod ImagePullBackOff | 镜像名错误/私网仓库无凭据 | 修正镜像；配置 imagePullSecret |
| 任务超时 | Job `activeDeadlineSeconds` = `timeoutSeconds`；Pod 被终止 | 调大 `timeoutSeconds`；看任务日志判断卡点 |
| 任务 Failed | `kubectl describe job` 看 `Failed` 原因；`backoffLimit` 耗尽 | 看 Pod 日志修业务错误；需要更多重试调大 `backoffLimit` |
| 取消任务 Job 还在跑 | 取消是「标记语义」`cancel_requested`，由对账循环按 K8s Job 终止收尾 | 等 5s 对账；若长期不变查 `reconcile` 日志/权限 |
| 任务 GPU 调度不上 | `resources` 是否含 `nvidia.com/gpu`；节点 GPU 资源是否上报；`concurrencyGroup` 是否配了 GPU 限额 | 部署 Device Plugin/GPU Operator；核对节点标签与资源 |

**Controller 相关日志关键字**：`controller started (tick=..., namespace=...)`、`controller: list crds`、`controller: ensure job`、`controller: sync status`。

---

## 5. 对账与状态机排查

**机制**：`runReconcileLoop` 每 5s `ListJobs` → 按 `compute.io/task-id` 反查 PG task → `mapJobPhase`（Succeeded>0/Failed>0/Active>0）→ `Transition`（乐观锁 `WHERE phase=from`）→ 释放名额 + `MarkDone` + 发布事件。

| 现象 | 排查 | 处理 |
|---|---|---|
| PG 一直 Pending/Running 与集群状态不符 | 日志 `reconcile <job>: ...`；`reconcile_errors_total` 指标是否增长 | 看具体报错：list 失败（K8s 不可用/RBAC）、transition 失败（任务缺失/状态非法） |
| 日志 `illegal transition X → Y, skip` | 状态机非法跳变（如对账想从终态回退） | 设计保护，确认是否手改过 DB 或重复下发；看 `task_event` 时间线 |
| 指标 `reconcile_errors_total` 持续增长 | K8s API 故障或权限问题 | 恢复 K8s 连接后错误率自然归零；Panel「对账错误」> 0 告警 |
| 对账速率 `reconcile_total` 为 0 | 无 Job、K8s 未连接、或所有任务状态已一致（映射为空直接 return） | 先确认有 Running 任务与 Job 存在 |
| 状态被错误覆盖 | 查 `task_event` 最近记录与操作人；PG 为真相源 | 以 PG 为准，修复 K8s 侧后等下一轮对账 |

**手动对账检查**：

```bash
# 找出集群有 Job 但 PG 认为未终态的任务 / 反之
kubectl get jobs -n <ns> -l app=compute-task \
  -o jsonpath='{range .items[*]}{.metadata.labels.compute\.io/task-id}{" "}{.status.succeeded}{" "}{.status.failed}{" "}{.status.active}{"\n"}{end}'
psql -h localhost -U postgres -d compute -c \
  "SELECT id, phase, job_name FROM task WHERE phase IN ('Pending','Queued','Blocked','Running');"
```

---

## 6. 鉴权排查（JWT + RBAC）

| 现象 | 排查 |
|---|---|
| 401 无 token / token 无效 | 确认请求头 `Authorization: Bearer <token>`；token 是否过期（`exp`）；签名密钥与服务器 `AUTH_SECRET` 是否一致 |
| 401 token 过期 / token_version 失效 | token 过期或用户角色/密码变更后 `token_version` 递增，客户端重新登录 |
| 403 权限不足 | 核对用户权限码是否覆盖路由所需权限（见 `docs/integration.md` 第 5 节与 `internal/auth/route_permissions.go`）；admin 全通 |
| 登录 401 | 用户名/密码错误：`POST /api/v1/auth/login` 查 `users` 表 + bcrypt 比对；迁移不再预置任何默认账号。首次部署先执行 `./server -bootstrap-admin <username>` 创建管理员（密码取 `BOOTSTRAP_ADMIN_PASSWORD`，未设置则随机生成并仅打印一次），其他账号由管理员在用户管理中创建 |
| 找回密码返回 503「当前环境未启用邮件服务」 | 非 dev 模式需完整配置 `AUTH_SMTP_HOST`、`AUTH_SMTP_FROM`、`AUTH_RESET_PASSWORD_URL`（及认证账号，如服务端需要）；未配置时不会生成无效令牌，请联系管理员重置密码或补齐配置后重启 |
| 找回密码提示「该账号未绑定邮箱」 | 引导管理员在用户管理中补全邮箱；未注册用户名仍统一返回成功，不泄露账号是否存在 |
| 找回密码邮件发送失败（500） | 查服务日志 `forgot password:`：核对 SMTP 连通性、587/465 端口、STARTTLS 支持与账号密码；令牌 30 分钟有效，重试会生成新令牌 |
| 鉴权配置 | 服务启动强制要求 `AUTH_SECRET` 为非空且非公开默认值（`config.Load` 校验），不存在免鉴权 dev 模式 |
| `/metrics` 是否需要鉴权 | 生产需要：配置 `OBSERVABILITY_METRICS_TOKEN` 后必须带正确 `Authorization: Bearer <token>`，未配置时 fail-closed 返回 403；Prometheus 使用 `deployments/.prometheus_metrics_token` |

---

## 7. 扩展能力排查

### 7.1 Webhook 回调没收到

- 条件：任务进入终态（Succeeded/Failed/Cancelled/TimedOut）且提交时带了 `callbackUrl`
- 平台是 **best-effort**：失败只记日志，不影响任务状态；查服务日志里的回调错误
- 自查：URL 可达性、域名/DNS、TLS 证书、接收端返回 2xx；接收端需自行幂等（可能重试）

### 7.2 Cron 不触发

- 开关：`scheduler.cronEnabled=true`；任务最后触发时间 `lastRunAt` 是否已到
- 表达式：标准 5 字段（分 时 日 月 周）；用 `date` 对照当前分钟
- 日志关键字：`scheduler: cron fired <id> (expr=...)`；无日志查 `scheduler: list due cron`
- 触发后新任务 id 形如 `cron-<cronJobId>-<timestamp>`，可用 `GET /api/v1/tasks?phase=...` 查

### 7.3 Sensor 不触发

- Sensor `enabled=true`；`source` URL 返回 2xx 才视为就绪（每 30s 检查）
- 日志：`scheduler: list sensors`；确认网络可达性与认证

### 7.4 事件通知（Redis Pub/Sub）收不到

- 频道：`compute:events:<taskID>`（`SUBSCRIBE`）
- Redis 不可用时事件不发布（不阻断状态转移）
- 只在 `Transition` 成功时发布（非法跳变/幂等重复不会发）

### 7.5 多集群 / DAG / 审计

- 多集群：`/api/v1/clusters` 注册后，确认目标集群 endpoint、kubeconfig 与 namespace
- DAG：`GET /api/v1/tasks/<id>/dag`，BFS 遍历 `depends_on` 下游
- 审计：`GET /api/v1/audit?resource=task&resourceId=<id>`（仅 admin）；表 `audit_log`

---

## 8. 性能与监控排查

| 指标/面板 | 正常 | 异常含义 | 处理 |
|---|---|---|---|
| `http_inflight_requests` | 正常水位 | 持续升高 → 下游（PG/Redis/K8s）慢或连接池打满 | 看 PG 慢查询/连接数；K8s API 延迟 |
| `http_request_duration_seconds` P95 | 内存操作一般 < 100ms | 升高 | `EXPLAIN ANALYZE` 查 PG；确认索引（task_event/task_id、audit 索引） |
| `queue_depth` | 低水位 | 持续上涨 → 消费 < 提交 | 看 Worker 是否卡住（CRD 下发失败/限流名额耗尽）；压测下扩容 Worker |
| `concurrency_in_use` | ≤ 上限 | 长期打满 → 任务排队 | 提高分组上限（注意集群容量）；或减少并发分组任务 |
| `reconcile_errors_total` | 0（或不变） | 增长 → 集群 API/RBAC 故障 | 修连接与权限 |
| `tasks_by_phase` | Running 有界 | Pending/Queued 堆积 | 见第 3 节 |

**PG 侧排查**：

```sql
-- 当前连接/长事务
SELECT pid, state, query_start, left(query,80) FROM pg_stat_activity WHERE state <> 'idle';
-- 慢查询样例（需 pg_stat_statements）
EXPLAIN ANALYZE SELECT * FROM task WHERE phase='Pending' ORDER BY priority DESC LIMIT 50;
```

**Redis 侧排查**：`INFO stats`、`LLEN compute:tasks:pending`、`redis-cli --scan --pattern 'compute:*'`；确认持久化（compose 已挂 `redisdata` 卷）。

---

## 9. 降级行为矩阵（判断"是不是预期行为"）

| 故障 | 平台行为 | 接入方感知 |
|---|---|---|
| Redis 不可用 | submit 退化直发 K8s；事件不发布；限流放行；队列不可用 | 返回仍可成功；任务可能无人消费（需恢复 Redis） |
| K8s 不可用 | 任务停 Pending，不报错；Controller/对账/Worker 不启动 | `phase` 长期 Pending 即信号 |
| PG 不可用 | 启动 fail fast 拒绝启动 | 部署层告警，进程退出 |
| `auth.secret` 为空/默认值 | 启动校验失败，进程拒绝启动 | 必须注入随机 `AUTH_SECRET`，不存在免鉴权降级 |
| 终态超 TTL | 调度器清理 `task` 行 | 详情返回 404（预期） |
| Webhook 失败 | best-effort 只记日志 | 接收端需自行重试 |

---

## 10. 复盘模板（故障关闭后填写）

```
- 故障时间：YYYY-MM-DD HH:MM ~ HH:MM
- 影响范围：哪些接口/多少任务
- 现象与指标：截图（Grafana 链接）/关键日志/指标值
- 定位链路：第几节 → 具体证据
- 根因：
- 修复动作：
- 防复发：监控告警 / 配置修正 / 代码修复 / 文档更新
```
