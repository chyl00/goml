package model

import "time"

// Project 是多租户隔离的实体模型：每个 Project 对应一个独立的 K8s namespace，
// 实现资源隔离（ResourceQuota）、RBAC 隔离、网络隔离。
type Project struct {
	ID          string    `json:"id"`               // 项目 ID（幂等键，客户端生成）
	Name        string    `json:"name"`             // 项目名称（唯一，K8s namespace 名）
	Namespace   string    `json:"namespace"`        // 关联的 K8s namespace（创建项目时自动创建）
	Owner       string    `json:"owner"`            // 项目负责人（用于审计）
	TokenBudget int64     `json:"tokenBudgetDaily"` // 日 token 预算（0 = 不限制）
	TPMLimit    int       `json:"tpmLimit"`         // TPM 限制（0 = 不限制）
	CPURequest  int64     `json:"cpuRequest"`       // CPU 请求配额（millicores）
	GPURequest  int64     `json:"gpuRequest"`       // GPU 请求配额
	Enabled     bool      `json:"enabled"`          // 是否启用
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// ProjectMember 项目成员关系（S-05 多租户数据模型基础，成员管理 API 属 P1 S-07）。
type ProjectMember struct {
	ProjectID string    `json:"projectId"`
	Username  string    `json:"username"`
	Role      string    `json:"role"` // 预留 admin/developer/viewer
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Dashboard 是用户自定义仪表盘（F9）：保存监控/统计面板的布局与指标配置（对标 Grafana Dashboard）。
// Config 是任意 JSON 结构（面板/图表/指标查询），存 PG JSONB 列。
type Dashboard struct {
	ID        string    `json:"id"`     // 仪表盘 ID（幂等键，客户端生成）
	Name      string    `json:"name"`   // 仪表盘名称
	Config    any       `json:"config"` // 仪表盘配置（JSON：面板布局/指标等）
	UserID    string    `json:"userId"` // 所属用户（多租户隔离）
	CreatedAt time.Time `json:"createdAt"`
}

// Favorite 是用户收藏/快捷访问条目（F12）：把常用资源（项目/任务/推理服务等）加入个人收藏夹。
// Spec 是目标资源引用（JSON：id/name 等），存 PG JSONB 列。
type Favorite struct {
	ID        string    `json:"id"`     // 收藏 ID（幂等键，客户端生成）
	UserID    string    `json:"userId"` // 所属用户（多租户隔离）
	Type      string    `json:"type"`   // 收藏类型（project/task/inference...）
	Spec      any       `json:"spec"`   // 目标资源引用（JSON）
	CreatedAt time.Time `json:"createdAt"`
}
