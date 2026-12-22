// Package constants 集中散落各处的硬编码常量。
// 设计：API 前缀、Redis key 前缀、dev token 等统一管理，改一处全局生效。
package constants // 常量层：跨包共享的不可变值

// ---- API 路径前缀 ----

// APIPrefix 是所有业务路由的前缀（/api/v1）
const APIPrefix = "/api/v1"

// ---- Redis key 前缀 ----

// QueueKeyPrefix 是待办队列的 Redis key 前缀（compute:tasks:pending）
const QueueKeyPrefix = "compute:tasks"

// DoneKeyPrefix 是幂等完成缓存的 Redis key 前缀（compute:done:）
const DoneKeyPrefix = "compute:done"

// ---- 鉴权 ----

// DevToken 是 dev 模式（auth.secret 为空）的占位 token——请求免鉴权
const DevToken = "dev-mode-no-auth"

// ---- 调度 ----

// ReconcileInterval 是 reconcileLoop 轮询 Job 状态的间隔
const ReconcileInterval = 5 // 秒

// HeartbeatInterval 是 dispatchWorker 心跳间隔
const HeartbeatInterval = 3 // 秒

// ---- 限流 ----

// DefaultRateLimit 是默认 TPS 上限（未配置时使用）
const DefaultRateLimit = 50
