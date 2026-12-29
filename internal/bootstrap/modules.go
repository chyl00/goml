package bootstrap

import "base/internal/routing"

// roleModules 描述某个服务角色需要装配的依赖模块集合。
// 组合根按此表惰性创建外部连接/客户端，避免所有角色无差别打开 K8s、Redis、MLflow、MinIO 等。
type roleModules struct {
	Database       bool // PostgreSQL 连接池与 Store/UserStore
	UserStore      bool // 登录/RBAC/Typed token_version 需要的用户仓储（worker/gateway 可不需要）
	Redis          bool // Redis 客户端（队列 / 网关配额 / 事件 / 认证限流）
	K8s            bool // Kubernetes client-go（任务/训练/推理/项目命名空间/worker）
	MLflow         bool // MLflow 实验与模型 Registry 客户端
	ObjectStore    bool // MinIO 对象存储（数据集内容）
	Gateway        bool // 进程内推理网关实例
	AIProviders    bool // 用户自定义 AI Provider 存储
	Queue          bool // 任务队列生产者（task 角色提交任务 / worker 消费）
	WorkerRuntime  bool // 后台 worker 循环与控制器（all / worker）
	Events         bool // Redis Pub/Sub 事件发布器
	ModelRegistrar bool // 训练流水线 gRPC 模型注册客户端
	GatewayStats   bool // worker 通过 gRPC 读取 gateway 实时流量快照
}

// roleModulesFor 返回各角色的最小依赖集合。
// 依赖边界依据当前源码真实调用：
//   - K8s：task(日志/GPU容量)、training(训练CRD)、inference(推理CRD/血缘)、governance(项目命名空间)、worker、all；
//   - MLflow：training、modelasset(模型/实验)、inference(发布/血缘)、governance(评测归档)、worker、all；
//   - ObjectStore：仅 modelasset(数据集)、all；
//   - Gateway：gateway 数据面、inference(API Key/Playground/llm 目录)、governance(评测)、ide(AI 辅助)、all；
//   - AIProviders：仅 ide、all；
//   - Redis：identity(认证限流)、task(队列)、training(事件)、inference/ide/governance/gateway(网关配额与缓存)、worker、all。
func roleModulesFor(role string) roleModules {
	switch role {
	case routing.RoleAll:
		return roleModules{
			Database: true, UserStore: true, Redis: true, K8s: true, MLflow: true,
			ObjectStore: true, Gateway: true, AIProviders: true, Queue: true,
			WorkerRuntime: true, Events: true, ModelRegistrar: true,
		}
	case routing.RoleBFF:
		return roleModules{}
	case routing.RoleIdentity:
		return roleModules{Database: true, UserStore: true, Redis: true}
	case routing.RoleTask:
		return roleModules{Database: true, UserStore: true, Redis: true, K8s: true, Queue: true, Events: true}
	case routing.RoleTraining:
		return roleModules{Database: true, UserStore: true, Redis: true, K8s: true, MLflow: true, Events: true}
	case routing.RoleModelAsset:
		return roleModules{Database: true, UserStore: true, MLflow: true, ObjectStore: true}
	case routing.RoleInference:
		return roleModules{Database: true, UserStore: true, Redis: true, K8s: true, MLflow: true, Gateway: true}
	case routing.RoleIDE:
		return roleModules{Database: true, UserStore: true, Redis: true, Gateway: true, AIProviders: true}
	case routing.RoleGovernance:
		return roleModules{Database: true, UserStore: true, Redis: true, K8s: true, MLflow: true, Gateway: true}
	case routing.RoleGateway:
		return roleModules{Database: true, UserStore: true, Redis: true, Gateway: true}
	case routing.RoleWorker:
		return roleModules{
			Database: true, Redis: true, K8s: true, MLflow: true, Queue: true,
			WorkerRuntime: true, Events: true, ModelRegistrar: true, GatewayStats: true,
		}
	default:
		return roleModules{}
	}
}
