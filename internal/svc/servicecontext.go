// Package svc 是 go-zero 的依赖容器：所有 handler/logic 共享的外部依赖都装在这里。
// 设计：ServiceContext 由 main 组装注入，logic 层只认它，不碰全局变量/单例。
// 好处：测试时可构造最小 ServiceContext（store 用内存 mock），不依赖 PG/Redis/K8s。
package svc

import (
	"base/internal/cache"        // 终态幂等缓存
	"base/internal/config"       // 配置（go-zero 约定：svc 持有 Config）
	"base/internal/eventbus"     // 事件发布器（对标 EventBridge）
	"base/internal/gpuinventory" // 宿主机 GPU 采集器上报的节点快照
	"base/internal/k8s"          // K8s client-go
	"base/internal/mlflow"       // MLflow REST 客户端（阶段 B）
	"base/internal/objectstore"  // 对象存储（数据集内容，nil = 未配置 MinIO，上传/预览降级 503）
	"base/internal/queue"        // 任务队列
	"base/internal/store"        // PG 状态机仓储（含 UserStore）
)

// ServiceContext 承载所有 handler/logic 依赖。
// go-zero 约定：首字段为 Config（logic 层可能需要读配置）。
type ServiceContext struct {
	Config config.Config // 配置（go-zero 约定）

	Store  store.Store         // PG 状态机仓储（真相源）
	K8s    *k8s.Client         // K8s client-go（nil = 无集群模式降级）
	Queue  *queue.Queue        // 任务队列（nil = Redis 不可用时降级直发）
	Cache  *cache.Cache        // 终态幂等缓存（nil = Redis 不可用时回源 PG）
	Events *eventbus.Publisher // 事件发布器（nil = Redis 不可用时不发布）

	UserStore       store.UserStore           // 用户仓储（登录查凭据，nil = dev 模式）
	AIProviders     store.AIProviderStore     // 用户自定义 AI API 模型配置仓储（按 owner 隔离）
	AIConversations store.AIConversationStore // IDE AI 助手多会话持久化仓储（按 owner + repo 隔离）
	MLflow          *mlflow.Client            // MLflow 客户端（nil = 未配置 Tracking URI，实验/模型 API 降级报 503）
	Gateway         GatewayClient             // 推理网关能力（接口抽象，nil = 网关路由未启用）
	ObjectStore     objectstore.ObjectStore   // 数据集内容对象存储（nil = 未配置 MinIO）

	GPUInventory *gpuinventory.Store // 宿主机 GPU 采集器上报的节点/卡快照（多进程时由 Redis 共享）
}

// NewServiceContext 由 main 组装所有依赖后调用。
func NewServiceContext(cfg config.Config, st store.Store, us store.UserStore, kc *k8s.Client, q *queue.Queue, ca *cache.Cache, ev *eventbus.Publisher, ml *mlflow.Client) *ServiceContext {
	return &ServiceContext{
		Config:       cfg,
		Store:        st,
		UserStore:    us,
		K8s:          kc,
		Queue:        q,
		Cache:        ca,
		Events:       ev,
		MLflow:       ml,
		GPUInventory: gpuinventory.NewStore(gpuinventory.DefaultTTL),
	}
}
