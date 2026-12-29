package model

import "time"

// Cluster 是多集群注册表中的一条记录（领域模型，不依赖 database/sql）。
type Cluster struct {
	ID        string
	Name      string
	Namespace string
	Endpoint  string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}
