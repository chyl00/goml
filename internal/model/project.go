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
