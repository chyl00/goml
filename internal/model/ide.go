package model

import "time"

// Workspace 是在线 IDE 工作空间（对标 GitHub Codespaces）。
// 用户可创建多个独立工作空间，每个空间包含多个代码仓库。
type Workspace struct {
	ID          string    `json:"id"`          // 工作空间 ID（幂等键）
	UserID      string    `json:"userId"`      // 所属用户（JWT Subject）
	Name        string    `json:"name"`        // 工作空间名称
	Description string    `json:"description"` // 描述
	Config      any       `json:"config"`      // 环境配置（依赖/镜像/环境变量，JSON）
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Repository 是 IDE 代码仓库（对标 GitHub Repo）。
// 每个 workspace 可含多个独立仓库，仓库间完全项目隔离。
type Repository struct {
	ID          string    `json:"id"`          // 仓库 ID（幂等键）
	WorkspaceID string    `json:"workspaceId"` // 所属工作空间
	Name        string    `json:"name"`        // 仓库名
	Description string    `json:"description"` // 描述
	Language    string    `json:"language"`    // 主语言（python/go/...）
	Config      any       `json:"config"`      // 依赖环境/配置参数（JSON）
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RepoFile 是仓库内文件/目录（path 为相对路径）。
type RepoFile struct {
	ID        int64     `json:"id"`      // 文件 ID
	RepoID    string    `json:"repoId"`  // 所属仓库
	Path      string    `json:"path"`    // 文件相对路径
	Content   string    `json:"content"` // 文件内容
	IsDir     bool      `json:"isDir"`   // 是否目录
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// RepoCommit 是版本控制 commit 快照（支持回溯与差异对比）。
type RepoCommit struct {
	ID         int64  `json:"id"`         // commit ID
	RepoID     string `json:"repoId"`     // 所属仓库
	Hash       string `json:"hash"`       // commit hash（sha256 前 12 位）
	ParentHash string `json:"parentHash"` // 父 commit hash（空 = 初始提交）
	Message    string `json:"message"`    // 提交说明
	Author     string `json:"author"`     // 作者
	Files      any    `json:"files"`      // 新增/修改文件列表 [{path, action}]
	// Snapshot 文件快照（path -> content），仅详情接口返回；列表接口省略以控制响应体大小。
	Snapshot  map[string]string `json:"snapshot,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
}

// ExperimentRun 是从仓库代码一键触发的实验运行。
type ExperimentRun struct {
	ID            string    `json:"id"`            // 运行 ID（幂等键）
	RepoID        string    `json:"repoId"`        // 触发来源仓库
	CommitHash    string    `json:"commitHash"`    // 基于哪个 commit
	Type          string    `json:"type"`          // training | inference
	ModelWeight   string    `json:"modelWeight"`   // 指定模型权重路径
	Params        any       `json:"params"`        // 运行参数（超参/环境变量等，JSON）
	EnvConfig     any       `json:"envConfig"`     // 环境配置（GPU/镜像/资源，JSON）
	TrainingJobID string    `json:"trainingJobId"` // 关联的训练任务 ID（训练时回填）
	Status        string    `json:"status"`        // pending/running/completed/failed
	Result        any       `json:"result"`        // 运行结果（指标/日志，JSON）
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}
