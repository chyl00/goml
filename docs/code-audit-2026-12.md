# 全局代码排查报告（2026-12-25）

> 审计范围：`internal/`（27 包）+ `cmd/` + `helm/` + `migrations/`
> 方法：四维并行审计（store / gateway / handler+logic+auth / k8s+scheduler+helm），关键 P0/P1 逐条代码实证复核
> 统计：**P0 ×1 · P1 ×18 · P2 ×44**

---

## 一、P0（阻断级，1 条）

| # | 位置 | 问题 | 实证 |
|---|------|------|------|
| P0-1 | helm/templates/migrate-job.yaml | pre-install hook 早于 postgres 创建：全新 `helm install` 时 migrate Job 运行时数据库尚不存在，backoffLimit=3 用尽后 hook 失败，install 中断 | hook 注解 `pre-install` + postgresql.yaml 为普通 StatefulSet（无 hook 注解） |

## 二、P1（高优先级，18 条）

### Helm 部署链（5）
| # | 位置 | 问题 |
|---|------|------|
| P1-1 | helm/templates/crd.yaml | Chart 缺 InferenceService + TrainingJob 两个 CRD（仅 Task）→ Helm 部署后推理/训练 controller 全部 List 失败 |
| P1-2 | helm/values.yaml:26,32 | DB_HOST/REDIS_ADDR 硬编码 `compute-postgres`，而模板服务名为 `<release>-mini-compute-platform-postgres` → server 连不上库 |
| P1-3 | helm/templates/pg-backup.yaml:38 | pg_dump 主机名硬编码 `compute-postgres`，release 名非 compute 时备份必失败 |
| P1-4 | helm/（全 chart） | 无任何 RBAC（ServiceAccount/Role/RoleBinding）→ server 以 in-cluster SA 运行，K8s 模式 create jobs/deployments 全部 403 |
| P1-5 | helm/templates/postgresql.yaml + migrate-job + pg-backup | PG 密码明文 env（StatefulSet/Job/CronJob 三处 `value:` 直注） |

### 网关（6）
| # | 位置 | 问题 |
|---|------|------|
| P1-6 | internal/gateway/cache.go:44-71 | 语义缓存键遗漏影响输出的参数（seed/penalty/stop/n/tools/user 等）→ 不同语义请求碰撞返回错误内容 |
| P1-7 | internal/gateway/cache.go | 无 `temperature==0` 守卫 → 非确定性输出被固化缓存，持续返回陈旧内容 |
| P1-8 | internal/gateway/gateway.go:860 | 客户端断开（`r.Context().Done()`）被计入熔断失败 → 用户取消误开熔断 |
| P1-9 | internal/gateway/gateway.go:1125+ | 上游错误响应体原样透传 → 泄露厂商内部错误细节（请求 ID/主机名） |
| P1-10 | internal/gateway/security.go:183-233 | Check/Record 非原子 → N 个并发请求同时通过 Check，突破日 token 预算 |
| P1-11 | internal/gateway/security.go:190-194 | 闲置 5min 的 API Key 状态被删除 → tokensUsed 归零，预算被重置绕过 |

### Store 事务原子性（3）
| # | 位置 | 问题 |
|---|------|------|
| P1-12 | internal/store/pipeline.go:136-148 | RetryPipeline：UPDATE 无 RowsAffected 判据 + 事件记录在事务外 → 虚假"manual retry"事件 / 状态时间线不一致 |
| P1-13 | internal/store/pipeline.go:101-116 | UpdatePipeline 写 phase 无乐观锁守卫 → 并发覆盖状态机字段 |
| P1-14 | internal/store/training.go:209-220 | RetryTrainingJob 无 RowsAffected 判据（与 RetryFailed 模式不一致）→ 虚假事件 |

### Handler / Auth（2）
| # | 位置 | 问题 |
|---|------|------|
| P1-15 | internal/handler/routes.go:269 | 审计 actor 取客户端可写的 `X-Submitter` 头 → 可伪造 |
| P1-16 | internal/auth/auth.go:40-45,109-114 | `auth.secret` 默认空 → dev 模式全路由 admin 放行（生产忘配 secret 即裸奔） |

### K8s 资源治理（2）
| # | 位置 | 问题 |
|---|------|------|
| P1-17 | internal/k8s/（全包） | 全部托管资源无 ownerReferences → CRD 被外部删除产生孤儿 Job/Deployment/Service |
| P1-18 | internal/k8s/training_controller.go:330-384 | 训练 Failed/TimedOut 只删 worker Job，ConfigMap/headless Service 泄漏（超重试上限后永久残留） |

## 三、P2（44 条，分类汇总）

| 类别 | 数量 | 代表问题 |
|------|------|---------|
| 内存泄漏（永不清理 map） | 5 | breaker.entries / stats.models / quota.projects / limiter / canary.windows |
| 错误处理吞错 | 12 | 12 处 `_ = json.Unmarshal` 吞 JSONB 损坏；9 处 `n, _ := RowsAffected()` |
| 并发守卫缺失 | 4 | UpdateInferenceServiceStatus / UpdateInferenceEvaluation 无 phase 守卫；CRD status 回写无 resourceVersion 冲突检测 |
| 校验缺口 | 6 | Workers/Replicas 无上限；NodePort 未校验 30000-32767；BackoffLimit 负数；GPUPerWorker 负数静默钳 0 |
| 资源清理不完整 | 5 | 终态 CRD 不删（Tasks）；推理 CRD 孤儿 Deployment；Delete* 非事务半清理态 |
| Helm 杂项 | 8 | OTEL values 死配置；HPA 与固定 replicas flapping；PDB=1 禁一切驱逐；alertmanager receiver 空配置被拒；image tag 无 default；prometheus-rule 被 serviceMonitor 门控 |
| SSE/流式 | 2 | 流式循环不监听 ctx.Done（浪费上游 token）；每行多插一个空行 |
| 熔断/伸缩 | 3 | half-open probe 无兜底；冷却状态仅内存（重启清零）；ClusterIP 后端 GPU 指标采不到 |
| 其他 | 1 | Gang 调度未设 schedulerName（volcano），GPU 不足时 DDP 永久 Pending |

## 四、确认无问题项（审计通过）

- **SQL 注入**：全部动态 SQL 已参数化（拼 placeholder 序号安全）
- **nullable 扫描**：全部 NULL 列用 Null* 类型，转换正确
- **RBAC fail-closed**：RoleTable 覆盖全部路由，未注册即拒绝
- **JWT 校验**：keyfunc 类型断言防算法混淆，exp 默认校验
- **乐观锁核心**：task/training 的 Transition/Complete/Retry 系事务原子性正确
- **迁移幂等**：全部 `IF NOT EXISTS`/`ON CONFLICT`，重跑安全
- **模板语法**：if/end 全部配平

## 五、修复路线图（建议顺序）

| 批次 | 内容 | 风险 |
|------|------|------|
| B1 部署阻断 | P0-1（migrate hook 改 post-install 或 postgres 加 hook-weight）、P1-1（补 CRD）、P1-2/P1-3（服务名模板化）、P1-5（密码改 Secret） | 低，纯模板 |
| B2 安全 | P1-15（actor 取 JWT Subject）、P1-16（secret 空拒绝启动或强告警）、P1-9（错误体脱敏） | 低 |
| B3 网关正确性 | P1-6/P1-7（缓存键补全 + temperature 守卫）、P1-8（断开不算失败）、P1-10/P1-11（配额原子化） | 中 |
| B4 Store 原子性 | P1-12/13/14（RowsAffected 判据 + 事件入事务） | 中 |
| B5 资源治理 | P1-17（ownerReferences）、P1-18（训练清理补全）、P2 清理类 | 中 |
| B6 卫生项 | P2 吞错/校验/map 清理批量收敛 | 低 |

> 每批次独立 commit，`gofmt/build/vet/test -race` 全绿后合并。
