// Package config 集中管理项目配置：viper 读取 config.yml，提供默认值与校验。
// 配置结构内嵌 go-zero rest.RestConf（端口/超时等 HTTP 参数统一管理）。
// 优先级：环境变量 > config.yml > 默认值（env 覆盖便于容器/K8s 部署时注入）。
package config

import (
	"crypto/hmac" // 内部 RPC 令牌缺省派生（仅非生产）
	"crypto/sha256"
	"encoding/hex"
	"fmt"     // 校验失败 + DSN 拼接
	"net"     // splitHostPort：把 ":8080" 拆成 Host + Port
	"net/url" // Userinfo：DSN 对 user/password 做 URL 编码
	"os"      // Getenv：读取 CONFIG_PATH / CONCURRENCY_LIMITS
	"strconv" // Atoi：解析并发上限
	"strings" // Split：解析 CONCURRENCY_LIMITS

	"github.com/spf13/viper"            // 配置加载：YAML + 环境变量 + 默认值
	"github.com/zeromicro/go-zero/rest" // RestConf：go-zero HTTP 服务配置
)

// DatabaseConfig PG 连接参数（拆分配置，代码中拼接 DSN）
type DatabaseConfig struct {
	Host     string `yaml:"host" json:"host"`
	Port     int    `yaml:"port" json:"port"`
	User     string `yaml:"user" json:"user"`
	Password string `yaml:"password" json:"password"`
	DBName   string `yaml:"dbname" json:"dbname"`
	SSLMode  string `yaml:"sslmode" json:"sslmode"`
	// Schema 平台表所在 PostgreSQL schema（默认 public，兼容既有部署；生产/独立环境可用 DB_SCHEMA 隔离）。
	// 通过 DSN search_path 注入，迁移时由 EnsureSchema 幂等创建。
	Schema string `yaml:"schema" json:"schema"`
	// MaxOpenConns 单进程数据库连接池上限；拆分部署多个服务时需按角色配低避免打满 PG max_connections。
	MaxOpenConns int `yaml:"maxOpenConns" json:"maxOpenConns"`
}

// GRPCTLSConfig 服务间 gRPC mTLS 配置（生产强制启用；证书由部署层挂载并定期轮换）。
type GRPCTLSConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// CertFile/KeyFile 服务端证书与私钥；ClientCertFile/ClientKeyFile 客户端证书与私钥（留空时复用服务端证书）。
	CertFile       string `yaml:"certFile" json:"certFile"`
	KeyFile        string `yaml:"keyFile" json:"keyFile"`
	ClientCertFile string `yaml:"clientCertFile" json:"clientCertFile"`
	ClientKeyFile  string `yaml:"clientKeyFile" json:"clientKeyFile"`
	CAFile         string `yaml:"caFile" json:"caFile"`
	// ServerName 客户端校验服务端证书使用的名称；留空时按目标 endpoint 主机名自动推导。
	ServerName string `yaml:"serverName" json:"serverName"`
}

// K8sConfig K8s 交互配置
type K8sConfig struct {
	Namespace string `yaml:"namespace" json:"namespace"`
}

// MLflowConfig MLflow Tracking Server 配置（阶段 B：实验追踪 + 模型注册）
type MLflowConfig struct {
	// TrackingURI 平台服务（Go API）访问 MLflow 的地址（如 http://localhost:5000）
	TrackingURI string `yaml:"trackingUri" json:"trackingUri"`
	// PodTrackingURI 训练 Pod 访问 MLflow 的地址（kind 场景一般是宿主机网桥 IP）
	PodTrackingURI string `yaml:"podTrackingUri" json:"podTrackingUri"`
}

// MinioConfig MinIO 对象存储配置（阶段 B：数据集 / Checkpoint / 模型）
type MinioConfig struct {
	Endpoint    string `yaml:"endpoint" json:"endpoint"`       // 平台服务访问地址
	PodEndpoint string `yaml:"podEndpoint" json:"podEndpoint"` // 训练 Pod 访问地址
	AccessKey   string `yaml:"accessKey" json:"accessKey"`
	SecretKey   string `yaml:"secretKey" json:"secretKey"`
}

// TrainingConfig 训练工作负载默认配置（阶段 B）
type TrainingConfig struct {
	Image               string `yaml:"image" json:"image"`                             // 默认训练镜像
	ExperimentName      string `yaml:"experimentName" json:"experimentName"`           // 默认 MLflow 实验名
	Namespace           string `yaml:"namespace" json:"namespace"`                     // TrainingJob CRD 命名空间（空 = 复用 k8s.namespace）
	TimeoutSeconds      int32  `yaml:"timeoutSeconds" json:"timeoutSeconds"`           // 默认训练超时
	DefaultBackoffLimit int32  `yaml:"defaultBackoffLimit" json:"defaultBackoffLimit"` // 默认失败重试次数
	CheckpointInterval  int    `yaml:"checkpointInterval" json:"checkpointInterval"`   // Spot 续训：每隔 N 个 epoch 写 checkpoint
	ModelDir            string `yaml:"modelDir" json:"modelDir"`                       // 模型输出目录（SM_MODEL_DIR/AIP_MODEL_DIR）
	DatasetDir          string `yaml:"datasetDir" json:"datasetDir"`                   // 训练数据集目录（SM_CHANNEL_TRAIN/AIP_DATASET_TRAIN）
	ValidationDir       string `yaml:"validationDir" json:"validationDir"`             // 验证集目录（SM_CHANNEL_VALIDATION/AIP_DATASET_VALIDATION）
	OutputDir           string `yaml:"outputDir" json:"outputDir"`                     // 输出目录（SM_OUTPUT_DATA_DIR/AIP_OUTPUT_DIR）
	CheckpointDir       string `yaml:"checkpointDir" json:"checkpointDir"`             // 本地 checkpoint 目录（AIP_CHECKPOINT_DIR）
	StorageURI          string `yaml:"storageUri" json:"storageUri"`                   // Vertex AIP_STORAGE_URI（可选）
	ModelBucket         string `yaml:"modelBucket" json:"modelBucket"`                 // 模型制品对象存储 bucket
	DatasetBucket       string `yaml:"datasetBucket" json:"datasetBucket"`             // 数据集对象存储 bucket（默认 datasets）
}

// GatewayConfig 推理网关配置（阶段 C：统一鉴权 / 并发限制 / 超时 / 多厂商路由）
type GatewayConfig struct {
	// APIKeys 推理网关静态 API Key（逗号分隔，dev/兼容引导用；推荐使用 API Key 表管理）
	APIKeys string `yaml:"apiKeys" json:"apiKeys"`
	// AllowAnonymous 允许未配置任何 API Key 时匿名访问推理网关（仅本地开发用，生产必须 false，审计 P1-6）
	AllowAnonymous bool `yaml:"allowAnonymous" json:"allowAnonymous"`
	// AllowPrivateEndpoints 允许 external 推理端点解析到回环/私网地址（本地 vLLM 等场景显式开启；
	// 默认 false，链路本地/元数据地址在任何模式下都被拒绝，防 SSRF）
	AllowPrivateEndpoints bool `yaml:"allowPrivateEndpoints" json:"allowPrivateEndpoints"`
	// TimeoutSeconds 单次推理请求超时（含流式总时长）
	TimeoutSeconds int `yaml:"timeoutSeconds" json:"timeoutSeconds"`
	// QueueTimeoutMs 并发满时请求排队等待时间（毫秒），超时返回 429
	QueueTimeoutMs int `yaml:"queueTimeoutMs" json:"queueTimeoutMs"`
	// DefaultMaxConcurrency 默认单模型并发上限（服务 spec.maxConcurrency 覆盖）
	DefaultMaxConcurrency int `yaml:"defaultMaxConcurrency" json:"defaultMaxConcurrency"`
	// Providers 多厂商 Provider 目录（百炼/火山方舟/OpenAI 兼容/本地 vLLM/Mock）
	Providers []ProviderConfig `yaml:"providers" json:"providers"`
	// Models 对外模型别名 → Provider/模型绑定与价格目录（顺序即 fallback 顺序，权重即灰度比例）
	Models []ModelConfig `yaml:"models" json:"models"`
	// CircuitBreakerFailureThreshold 熔断失败阈值（默认 3）
	CircuitBreakerFailureThreshold int `yaml:"circuitBreakerFailureThreshold" json:"circuitBreakerFailureThreshold"`
	// CircuitBreakerOpenSeconds 熔断打开基础持续时间（秒，默认 15）
	CircuitBreakerOpenSeconds int `yaml:"circuitBreakerOpenSeconds" json:"circuitBreakerOpenSeconds"`
	// CircuitBreakerMaxOpenSeconds 指数退避熔断最长冷却时间（秒，默认 300）
	CircuitBreakerMaxOpenSeconds int `yaml:"circuitBreakerMaxOpenSeconds" json:"circuitBreakerMaxOpenSeconds"`
	// CircuitBreakerWindowSeconds 异常检测统计窗口（秒，默认 30）
	CircuitBreakerWindowSeconds int `yaml:"circuitBreakerWindowSeconds" json:"circuitBreakerWindowSeconds"`
	// CircuitBreakerMinWindowRequests 错误率检测最小样本数（默认 10）
	CircuitBreakerMinWindowRequests int `yaml:"circuitBreakerMinWindowRequests" json:"circuitBreakerMinWindowRequests"`
	// CircuitBreakerErrorRateThreshold 窗口错误率阈值（0-1，默认 0.2）
	CircuitBreakerErrorRateThreshold float64 `yaml:"circuitBreakerErrorRateThreshold" json:"circuitBreakerErrorRateThreshold"`
	// CircuitBreakerMaxEjectionPercent 最大驱逐比例（1-100，默认 50；多上游时至少保留可用上游）
	CircuitBreakerMaxEjectionPercent int `yaml:"circuitBreakerMaxEjectionPercent" json:"circuitBreakerMaxEjectionPercent"`
	// CircuitBreakerRateLimitCooldownSeconds 429 短冷却时间（秒，默认 5，不超过 openSeconds）
	CircuitBreakerRateLimitCooldownSeconds int `yaml:"circuitBreakerRateLimitCooldownSeconds" json:"circuitBreakerRateLimitCooldownSeconds"`
	// RoutingStrategy 路由策略：priority（默认，顺序 fallback；灰度按权重随机）/ weighted（平滑加权轮询）/
	// least_latency（按近期 provider EWMA 延迟选优）/ lowest_cost（按目录单价选优）
	RoutingStrategy string `yaml:"routingStrategy" json:"routingStrategy"`
	// BudgetAlertWebhookURL 项目预算软限告警 Webhook（空=仅日志/Prometheus 指标告警；需通过 SSRF 校验）
	BudgetAlertWebhookURL string `yaml:"budgetAlertWebhookUrl" json:"budgetAlertWebhookUrl"`
	// MaxRetries 同一上游失败时的额外重试次数（仅首字节前，默认 0）
	MaxRetries int `yaml:"maxRetries" json:"maxRetries"`
	// RetryBackoffMs 重试退避（毫秒，默认 50）
	RetryBackoffMs int `yaml:"retryBackoffMs" json:"retryBackoffMs"`
	// RouteCacheTTLMs 路由缓存 TTL（毫秒，默认 1000）
	RouteCacheTTLMs int `yaml:"routeCacheTtlMs" json:"routeCacheTtlMs"`
	// CanaryAutoRollback 灰度窗口内错误率/延迟超阈值时自动把 Canary 权重降为 0（默认关闭，演示/生产可开启）
	CanaryAutoRollback bool `yaml:"canaryAutoRollback" json:"canaryAutoRollback"`
	// CanaryMinRequests 自动回滚判定所需最小 Canary 样本数（默认 5）
	CanaryMinRequests int `yaml:"canaryMinRequests" json:"canaryMinRequests"`
	// CanaryMaxErrorRate Canary 错误率阈值（0-1，默认 0.5）
	CanaryMaxErrorRate float64 `yaml:"canaryMaxErrorRate" json:"canaryMaxErrorRate"`
	// CanaryMaxAvgLatencyMs Canary 平均延迟阈值（毫秒，0=不启用延迟门禁）
	CanaryMaxAvgLatencyMs float64 `yaml:"canaryMaxAvgLatencyMs" json:"canaryMaxAvgLatencyMs"`
	// CanaryCooldownSeconds Canary 自动回滚后冷却时间（秒，期间不向该 Canary 分流）
	CanaryCooldownSeconds int `yaml:"canaryCooldownSeconds" json:"canaryCooldownSeconds"`
	// CanaryWindowSeconds Canary 统计滑动窗口时间（秒，默认 60；窗口内样本超阈值触发回滚）
	CanaryWindowSeconds int `yaml:"canaryWindowSeconds" json:"canaryWindowSeconds"`
	// ProjectQuota 项目级多租户配额（key=project，聚合该 project 全部 API Key 用量）
	ProjectQuota map[string]ProjectQuotaConfig `yaml:"projectQuota" json:"projectQuota"`
}

// ProjectQuotaConfig 单个项目的配额（token 日/月预算、成本日/月预算、TPM 上限与软限告警阈值）
type ProjectQuotaConfig struct {
	TokenBudgetDaily   int64   `yaml:"tokenBudgetDaily" json:"tokenBudgetDaily"`     // 每日 token 预算（0=不限）
	TokenBudgetMonthly int64   `yaml:"tokenBudgetMonthly" json:"tokenBudgetMonthly"` // 每月 token 预算（0=不限）
	CostBudgetDaily    float64 `yaml:"costBudgetDaily" json:"costBudgetDaily"`       // 每日成本预算（目录价格计量单位，0=不限）
	CostBudgetMonthly  float64 `yaml:"costBudgetMonthly" json:"costBudgetMonthly"`   // 每月成本预算（0=不限）
	SoftLimitRatio     float64 `yaml:"softLimitRatio" json:"softLimitRatio"`         // 软限告警比例（0-1，默认 0.8）
	TPMLimit           int     `yaml:"tpmLimit" json:"tpmLimit"`                     // 每分钟 token 上限（0=不限）
}

// ProviderConfig 单个模型厂商/推理后端接入配置
type ProviderConfig struct {
	Name           string            `yaml:"name" json:"name"`
	Type           string            `yaml:"type" json:"type"` // bailian | volcengine_ark | openai_compatible | local_vllm | mock
	BaseURL        string            `yaml:"baseUrl" json:"baseUrl"`
	APIKey         string            `yaml:"apiKey" json:"apiKey"`       // 不建议明文配置，优先使用 apiKeyEnv
	APIKeyEnv      string            `yaml:"apiKeyEnv" json:"apiKeyEnv"` // 从环境变量读取密钥（如 DASHSCOPE_API_KEY / ARK_API_KEY）
	TimeoutSeconds int               `yaml:"timeoutSeconds" json:"timeoutSeconds"`
	Headers        map[string]string `yaml:"headers" json:"headers"`
	Disabled       bool              `yaml:"disabled" json:"disabled"`
}

// ModelProviderBinding 模型别名到 Provider 的绑定（按顺序 fallback，Weight 用于灰度加权）
type ModelProviderBinding struct {
	Provider              string  `yaml:"provider" json:"provider"` // local = PG 中 InferenceService；其余为 ProviderConfig.Name
	UpstreamModel         string  `yaml:"upstreamModel" json:"upstreamModel"`
	Weight                int     `yaml:"weight" json:"weight"` // <=0 默认 100
	Canary                bool    `yaml:"canary" json:"canary"`
	InputPricePerMillion  float64 `yaml:"inputPricePerMillion" json:"inputPricePerMillion"`
	OutputPricePerMillion float64 `yaml:"outputPricePerMillion" json:"outputPricePerMillion"`
	CachedPricePerMillion float64 `yaml:"cachedPricePerMillion" json:"cachedPricePerMillion"`
}

// ModelConfig 对外模型目录：别名、能力标签、上下文与多 Provider 绑定
type ModelConfig struct {
	Alias         string                 `yaml:"alias" json:"alias"`
	Description   string                 `yaml:"description" json:"description"`
	ModelType     string                 `yaml:"modelType" json:"modelType"` // chat | embedding | rerank | image | audio（空则按 capabilities 推断）
	Capabilities  []string               `yaml:"capabilities" json:"capabilities"`
	ContextWindow int                    `yaml:"contextWindow" json:"contextWindow"`
	MaxOutput     int                    `yaml:"maxOutput" json:"maxOutput"`       // 单次最大输出 token（0=未声明）
	RateLimitRPM  int                    `yaml:"rateLimitRpm" json:"rateLimitRpm"` // 模型级 RPM 上限（0=不限；网关实际执行）
	Version       string                 `yaml:"version" json:"version"`           // 目录版本标识（展示用；版本切换由模型版本库/灰度路由管理）
	DocsURL       string                 `yaml:"docsUrl" json:"docsUrl"`           // 模型卡/文档链接
	Bindings      []ModelProviderBinding `yaml:"bindings" json:"bindings"`
}

// RedisConfig Redis 连接参数（队列/限流/幂等缓存共享）
type RedisConfig struct {
	Addr     string `yaml:"addr" json:"addr"`
	Password string `yaml:"password" json:"password"`
	DB       int    `yaml:"db" json:"db"`
}

// SMTPConfig 出站邮件服务配置（用于密码找回邮件等账号通知）。
type SMTPConfig struct {
	Host     string `yaml:"host" json:"host"`
	Port     int    `yaml:"port" json:"port"`
	Username string `yaml:"username" json:"username"`
	Password string `yaml:"password" json:"password"`
	From     string `yaml:"from" json:"from"`
}

// Configured 是否已具备发信所需的最小配置（主机 + 发件人）。
func (c SMTPConfig) Configured() bool {
	return strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.From) != ""
}

// AuthConfig 鉴权配置（JWT + RBAC）
type AuthConfig struct {
	Secret   string `yaml:"secret" json:"secret"`     // HS256 密钥（空 = dev 模式不鉴权）
	TTLHours int    `yaml:"ttlHours" json:"ttlHours"` // token 有效期（小时）
	// DevResetToken dev 模式：密码找回接口直接回传重置令牌（无邮件通道降级）。
	// 生产必须保持 false——令牌经邮件下发，否则任意用户可重置他人密码。
	DevResetToken bool `yaml:"devResetToken" json:"devResetToken"`
	// ResetPasswordURL 密码重置页面地址（邮件中的链接前缀，token 会作为 query 参数附加）。
	ResetPasswordURL string     `yaml:"resetPasswordUrl" json:"resetPasswordUrl"`
	SMTP             SMTPConfig `yaml:"smtp" json:"smtp"`
}

// PasswordResetEmailConfigured 是否具备发送密码重置邮件的完整配置（SMTP + 重置页面地址）。
func (c AuthConfig) PasswordResetEmailConfigured() bool {
	return c.SMTP.Configured() && strings.TrimSpace(c.ResetPasswordURL) != ""
}

// SchedulerConfig 调度器配置
type SchedulerConfig struct {
	// ConcurrencyLimits 并发分组上限（"gpu:2,cpu:10" 格式解析）
	// 空 = 所有分组默认上限 100
	ConcurrencyLimits map[string]int `yaml:"concurrencyLimits" json:"concurrencyLimits"`
	// Simulate 学习模式：模拟 Running 任务完成（90% 成功 / 10% 失败）
	// 阶段 2 换成 K8s 事件驱动后关闭
	Simulate bool `yaml:"simulate" json:"simulate"`
	// TickInterval 调度器轮询间隔（毫秒）
	TickInterval int `yaml:"tickInterval" json:"tickInterval"`
	// TerminalTTLHours 终态任务保留时长（小时），到期自动清理（对标 K8s TTLSecondsAfterFinished）
	TerminalTTLHours int `yaml:"terminalTTLHours" json:"terminalTTLHours"`
	// CronEnabled 启用 Cron 定时任务触发（第一梯队-1，对标 Argo Workflows CronWorkflows）
	CronEnabled bool `yaml:"cronEnabled" json:"cronEnabled"`
	// ElasticScaling 弹性伸缩配置（第三梯队-13，对标 K8s HPA）
	ElasticScaling ElasticScalingConfig `yaml:"elasticScaling" json:"elasticScaling"`
}

// ElasticScalingConfig 弹性伸缩配置（第三梯队-13）
type ElasticScalingConfig struct {
	Enabled     bool `yaml:"enabled" json:"enabled"`         // 是否启用弹性伸缩
	MinReplicas int  `yaml:"minReplicas" json:"minReplicas"` // 最小 worker 副本数
	MaxReplicas int  `yaml:"maxReplicas" json:"maxReplicas"` // 最大 worker 副本数
	// ScaleUpThreshold 扩容阈值：量纲为"队列深度 / maxReplicas"的比值（0-1，非绝对计数）。
	// 队列深度占比 > 此值时扩容（如 0.8 = 队列已积压到最大容量的 80%）。旧注释误写为
	// "队列深度 > 此值"，会让运维以为是绝对计数而填 80 之类——量纲澄清为比值。
	ScaleUpThreshold float64 `yaml:"scaleUpThreshold" json:"scaleUpThreshold"`
	// ScaleDownThreshold 缩容阈值：同为队列深度占比（0-1），< 此值时缩容（如 0.2）。
	ScaleDownThreshold float64 `yaml:"scaleDownThreshold" json:"scaleDownThreshold"`
	CooldownSeconds    int     `yaml:"cooldownSeconds" json:"cooldownSeconds"` // 伸缩冷却期（秒）
}

// QuotaConfig 租户资源配额（对标阿里云 RAM / AWS IAM 配额管理）
type QuotaConfig struct {
	// SubmitQuota 按 submitter 限制最大并发任务数
	// 格式："alice:5,bob:10" → alice 最多 5 个并发，bob 最多 10 个
	// 空 = 不限制
	SubmitQuota map[string]int `yaml:"submitQuota" json:"submitQuota"`
}

// TracingConfig 分布式追踪配置（OpenTelemetry）
type TracingConfig struct {
	// Enabled 是否启用追踪（未配置导出端点时自动降级 noop）
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Exporter 导出通道：stdout（本地调试）或空（OTLP，读 OTEL_EXPORTER_OTLP_ENDPOINT 环境变量）
	Exporter    string  `yaml:"exporter" json:"exporter"`
	SampleRatio float64 `yaml:"sampleRatio" json:"sampleRatio"` // 采样率 0-1，默认全采
}

// RateLimitConfig API 限流配置（对标 AWS Batch 50 TPS / 腾讯云 20/s）
type RateLimitConfig struct {
	// Rules 限流规则："METHOD path:tps,METHOD path:tps"
	// 格式："POST /api/v1/tasks:50,GET /api/v1/stats:100"
	Rules string `yaml:"rules" json:"rules"`
}

// AIConfig AI 辅助配置
type AIConfig struct {
	AssistModel             string   `yaml:"assistModel" json:"assistModel"`                         // AI 辅助使用的默认模型别名
	AllowedModels           []string `yaml:"allowedModels" json:"allowedModels"`                     // AI 辅助可选模型白名单（空=目录内全部模型）
	AssistMaxTokens         int      `yaml:"assistMaxTokens" json:"assistMaxTokens"`                 // 单次生成上限（默认 2048）
	PerUserRPM              int      `yaml:"perUserRpm" json:"perUserRpm"`                           // 每用户每分钟请求上限（0=不限，免费本地模型防滥用）
	PerUserConcurrency      int      `yaml:"perUserConcurrency" json:"perUserConcurrency"`           // 每用户并发上限（0=不限）
	PerUserDailyTokens      int      `yaml:"perUserDailyTokens" json:"perUserDailyTokens"`           // 每用户每日 token 预算（0=不限）
	RequestTimeoutSeconds   int      `yaml:"requestTimeoutSeconds" json:"requestTimeoutSeconds"`     // 单次 LLM 调用超时（秒，0=继承网关 provider 超时）
	WebSearchEnabled        bool     `yaml:"webSearchEnabled" json:"webSearchEnabled"`               // 是否允许 AI 助手联网检索
	WebSearchEndpoint       string   `yaml:"webSearchEndpoint" json:"webSearchEndpoint"`             // 搜索入口（默认 Bing RSS）
	WebSearchTimeoutSeconds int      `yaml:"webSearchTimeoutSeconds" json:"webSearchTimeoutSeconds"` // 搜索超时（默认 8s）
}

// Config 是平台服务的全部配置。
// 内嵌 rest.RestConf：端口/超时/中间件等 HTTP 参数由 go-zero 统一管理，
// Load() 末尾会把 addr 拆分灌进 RestConf.Host/Port。
type Config struct {
	rest.RestConf `json:",inline"` // go-zero 约定：Config 内嵌 RestConf

	// Observability 运维端点访问控制：/metrics 令牌与 Swagger/OpenAPI 文档开关。
	Observability ObservabilityConfig `yaml:"observability" json:"observability"`

	// Environment 运行环境：development / staging / production（APP_ENV 覆盖）。
	// production 下启用启动 fail-fast：拒绝 dev 后门、默认数据库口令与模拟调度。
	Environment string         `yaml:"environment" json:"environment"`
	Database    DatabaseConfig `yaml:"database" json:"database"`
	Addr        string         `yaml:"addr" json:"addr"`         // 监听地址 ":8080" 或 "0.0.0.0:8080"
	GRPCAddr    string         `yaml:"grpcAddr" json:"grpcAddr"` // gRPC 监听地址 ":9090"；空或 off 表示禁用
	// InternalRPCToken 服务间 gRPC 内部令牌（x-internal-token），必须独立于 AUTH_SECRET。
	// 生产环境必填；开发环境缺省时由 AUTH_SECRET 经 HMAC 域分离派生，绝不直接复用 JWT 密钥。
	InternalRPCToken string          `yaml:"internalRpcToken" json:"internalRpcToken"`
	GRPCTLS          GRPCTLSConfig   `yaml:"grpcTls" json:"grpcTls"`
	K8s              K8sConfig       `yaml:"k8s" json:"k8s"`
	Redis            RedisConfig     `yaml:"redis" json:"redis"`
	Auth             AuthConfig      `yaml:"auth" json:"auth"`
	Scheduler        SchedulerConfig `yaml:"scheduler" json:"scheduler"`
	Quota            QuotaConfig     `yaml:"quota" json:"quota"`
	RateLimit        RateLimitConfig `yaml:"rateLimit" json:"rateLimit"`
	MLflow           MLflowConfig    `yaml:"mlflow" json:"mlflow"`
	Minio            MinioConfig     `yaml:"minio" json:"minio"`
	Training         TrainingConfig  `yaml:"training" json:"training"`
	Gateway          GatewayConfig   `yaml:"gateway" json:"gateway"`
	Tracing          TracingConfig   `yaml:"tracing" json:"tracing"`
	AI               AIConfig        `yaml:"ai" json:"ai"`
}

// DSN 拼接 pgx 可用的连接串（URL 编码 user/password，含 @ : / 等特殊字符不破坏解析）
func (d DatabaseConfig) DSN() string {
	u := &url.URL{
		Scheme:   "postgres",
		Host:     fmt.Sprintf("%s:%d", d.Host, d.Port),
		Path:     d.DBName,
		RawQuery: "sslmode=" + d.SSLMode,
	}
	if d.User != "" || d.Password != "" {
		u.User = url.UserPassword(d.User, d.Password)
	}
	return u.String()
}

// ObservabilityConfig 运维/文档端点访问控制（安全 P1）。
//   - MetricsToken 非空时 /metrics 要求 Authorization: Bearer <token>；
//   - production 且未配置 MetricsToken 时 /metrics 默认拒绝（fail-closed）；
//   - DocsEnabled 未显式配置时：development=true，production=false（关闭 Swagger/OpenAPI）。
type ObservabilityConfig struct {
	MetricsToken string `yaml:"metricsToken" json:"metricsToken"`
	DocsEnabled  *bool  `yaml:"docsEnabled" json:"docsEnabled,omitempty"`
}

// IsProduction 判断是否为生产环境（仅 production/prod 触发生产安全基线）。
// InternalRPCSecret 返回服务间 gRPC 认证令牌：显式配置优先，非生产环境缺省用域分离 HMAC 派生。
func (c *Config) InternalRPCSecret() string {
	if c == nil {
		return ""
	}
	if tok := strings.TrimSpace(c.InternalRPCToken); tok != "" {
		return tok
	}
	if c.Auth.Secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(c.Auth.Secret))
	_, _ = mac.Write([]byte("ml-platform/internal-rpc/v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *Config) IsProduction() bool {
	env := strings.ToLower(strings.TrimSpace(c.Environment))
	return env == "production" || env == "prod"
}

// EffectiveLines 启动回显：关键开关的最终生效值（env > config.yml > 默认）。
// 目的：让"环境变量绑定名不匹配"这类静默失效在启动日志即暴露——
// 曾因 SIMULATE/SCHEDULER_SIMULATE 名字不一致导致 simulate 开关静默失效，
// 任务永远卡 Running 而日志毫无异常。回显后运维人员一眼可核对部署意图。
func (c *Config) EffectiveLines() []string {
	return []string{
		fmt.Sprintf("environment=%s", c.Environment),
		fmt.Sprintf("addr=%s", c.Addr),
		fmt.Sprintf("grpcAddr=%s", c.GRPCAddr),
		fmt.Sprintf("grpcTls.enabled=%v", c.GRPCTLS.Enabled),
		fmt.Sprintf("database.schema=%s", c.Database.Schema),
		fmt.Sprintf("scheduler.simulate=%v", c.Scheduler.Simulate),
		fmt.Sprintf("scheduler.cronEnabled=%v", c.Scheduler.CronEnabled),
		fmt.Sprintf("scheduler.tickIntervalMs=%d", c.Scheduler.TickInterval),
		fmt.Sprintf("scheduler.terminalTtlHours=%d", c.Scheduler.TerminalTTLHours),
		fmt.Sprintf("scheduler.concurrencyLimits=%v", c.Scheduler.ConcurrencyLimits),
		fmt.Sprintf("auth.ttlHours=%d", c.Auth.TTLHours),
		fmt.Sprintf("auth.devResetToken=%v", c.Auth.DevResetToken),
		fmt.Sprintf("auth.smtpConfigured=%v", c.Auth.SMTP.Configured()),
		fmt.Sprintf("observability.metricsTokenConfigured=%v", strings.TrimSpace(c.Observability.MetricsToken) != ""),
		fmt.Sprintf("observability.docsEnabled=%v", c.Observability.DocsEnabled != nil && *c.Observability.DocsEnabled),
		fmt.Sprintf("gateway.timeoutSeconds=%d", c.Gateway.TimeoutSeconds),
		fmt.Sprintf("gateway.queueTimeoutMs=%d", c.Gateway.QueueTimeoutMs),
		fmt.Sprintf("gateway.maxRetries=%d", c.Gateway.MaxRetries),
		fmt.Sprintf("redis.addr=%s", c.Redis.Addr),
		fmt.Sprintf("mlflow.trackingUri=%s", c.MLflow.TrackingURI),
	}
}

// envBindings 配置键 → 环境变量名对照表（表驱动集中管理）。
// 设计动机：此前 28 项 BindEnv 散落在 Load() 中，新增键容易漏绑或绑错名——
// 曾因 "SIMULATE" vs "SCHEDULER_SIMULATE" 名字不匹配导致 simulate 开关静默失效。
// 收敛为单表后：新增绑定只需加一行；TestEnvBindingTable 校验键名/环境变量名唯一性。
// 约定：环境变量名与 viper 键的层级前缀对齐（scheduler.* → SCHEDULER_*），防同类错配。
var envBindings = [][2]string{
	{"environment", "APP_ENV"},
	{"database.host", "DB_HOST"},
	{"database.port", "DB_PORT"},
	{"database.user", "DB_USER"},
	{"database.password", "DB_PASSWORD"},
	{"database.dbname", "DB_NAME"},
	{"database.sslmode", "DB_SSLMODE"},
	{"database.schema", "DB_SCHEMA"},
	{"database.maxOpenConns", "DB_MAX_OPEN_CONNS"},
	{"addr", "ADDR"},
	{"grpcAddr", "GRPC_ADDR"},
	{"internalRpcToken", "INTERNAL_RPC_TOKEN"},
	{"grpcTls.enabled", "GRPC_TLS_ENABLED"},
	{"grpcTls.certFile", "GRPC_TLS_CERT_FILE"},
	{"grpcTls.keyFile", "GRPC_TLS_KEY_FILE"},
	{"grpcTls.clientCertFile", "GRPC_TLS_CLIENT_CERT_FILE"},
	{"grpcTls.clientKeyFile", "GRPC_TLS_CLIENT_KEY_FILE"},
	{"grpcTls.caFile", "GRPC_TLS_CA_FILE"},
	{"grpcTls.serverName", "GRPC_TLS_SERVER_NAME"},
	{"k8s.namespace", "K8S_NAMESPACE"},
	{"redis.addr", "REDIS_ADDR"},
	{"redis.password", "REDIS_PASSWORD"},
	{"redis.db", "REDIS_DB"},
	{"auth.secret", "AUTH_SECRET"},
	{"auth.ttlHours", "AUTH_TTL_HOURS"},
	{"auth.devResetToken", "AUTH_DEV_RESET_TOKEN"},
	{"auth.resetPasswordUrl", "AUTH_RESET_PASSWORD_URL"},
	{"auth.smtp.host", "AUTH_SMTP_HOST"},
	{"auth.smtp.port", "AUTH_SMTP_PORT"},
	{"auth.smtp.username", "AUTH_SMTP_USERNAME"},
	{"auth.smtp.password", "AUTH_SMTP_PASSWORD"},
	{"auth.smtp.from", "AUTH_SMTP_FROM"},
	{"scheduler.simulate", "SCHEDULER_SIMULATE"},
	{"scheduler.tickInterval", "SCHEDULER_TICK_INTERVAL"},
	{"scheduler.cronEnabled", "SCHEDULER_CRON_ENABLED"},
	{"scheduler.terminalTtlHours", "SCHEDULER_TERMINAL_TTL_HOURS"},
	{"mlflow.trackingUri", "MLFLOW_TRACKING_URI"},
	{"mlflow.podTrackingUri", "MLFLOW_POD_TRACKING_URI"},
	{"minio.endpoint", "MINIO_ENDPOINT"},
	{"minio.podEndpoint", "MINIO_POD_ENDPOINT"},
	{"minio.accessKey", "MINIO_ACCESS_KEY"},
	{"minio.secretKey", "MINIO_SECRET_KEY"},
	{"training.image", "TRAIN_IMAGE"},
	{"training.namespace", "TRAIN_NAMESPACE"},
	{"gateway.apiKeys", "GATEWAY_API_KEYS"},
	{"gateway.allowAnonymous", "GATEWAY_ALLOW_ANONYMOUS"},
	{"gateway.allowPrivateEndpoints", "GATEWAY_ALLOW_PRIVATE_ENDPOINTS"},
	{"gateway.timeoutSeconds", "GATEWAY_TIMEOUT_SECONDS"},
	{"gateway.queueTimeoutMs", "GATEWAY_QUEUE_TIMEOUT_MS"},
	{"gateway.defaultMaxConcurrency", "GATEWAY_DEFAULT_MAX_CONCURRENCY"},
	{"gateway.circuitBreakerFailureThreshold", "GATEWAY_CIRCUIT_BREAKER_FAILURE_THRESHOLD"},
	{"gateway.circuitBreakerOpenSeconds", "GATEWAY_CIRCUIT_BREAKER_OPEN_SECONDS"},
	{"gateway.maxRetries", "GATEWAY_MAX_RETRIES"},
	{"gateway.retryBackoffMs", "GATEWAY_RETRY_BACKOFF_MS"},
	{"gateway.routeCacheTtlMs", "GATEWAY_ROUTE_CACHE_TTL_MS"},
	{"gateway.canaryAutoRollback", "GATEWAY_CANARY_AUTO_ROLLBACK"},
	{"gateway.canaryMinRequests", "GATEWAY_CANARY_MIN_REQUESTS"},
	{"gateway.canaryMaxErrorRate", "GATEWAY_CANARY_MAX_ERROR_RATE"},
	{"gateway.canaryMaxAvgLatencyMs", "GATEWAY_CANARY_MAX_AVG_LATENCY_MS"},
	{"gateway.canaryCooldownSeconds", "GATEWAY_CANARY_COOLDOWN_SECONDS"},
	{"scheduler.elasticScaling.enabled", "SCHEDULER_ELASTIC_SCALING_ENABLED"},
	{"scheduler.elasticScaling.minReplicas", "SCHEDULER_ELASTIC_SCALING_MIN_REPLICAS"},
	{"scheduler.elasticScaling.maxReplicas", "SCHEDULER_ELASTIC_SCALING_MAX_REPLICAS"},
	{"scheduler.elasticScaling.scaleUpThreshold", "SCHEDULER_ELASTIC_SCALING_SCALE_UP_THRESHOLD"},
	{"scheduler.elasticScaling.scaleDownThreshold", "SCHEDULER_ELASTIC_SCALING_SCALE_DOWN_THRESHOLD"},
	{"scheduler.elasticScaling.cooldownSeconds", "SCHEDULER_ELASTIC_SCALING_COOLDOWN_SECONDS"},
	{"training.timeoutSeconds", "TRAIN_TIMEOUT_SECONDS"},
	{"training.defaultBackoffLimit", "TRAIN_DEFAULT_BACKOFF_LIMIT"},
	{"training.checkpointInterval", "TRAIN_CHECKPOINT_INTERVAL"},
	{"training.modelDir", "TRAIN_MODEL_DIR"},
	{"training.datasetDir", "TRAIN_DATASET_DIR"},
	{"training.validationDir", "TRAIN_VALIDATION_DIR"},
	{"training.outputDir", "TRAIN_OUTPUT_DIR"},
	{"training.checkpointDir", "TRAIN_CHECKPOINT_DIR"},
	{"training.storageUri", "TRAIN_STORAGE_URI"},
	{"training.modelBucket", "TRAIN_MODEL_BUCKET"},
	{"training.datasetBucket", "TRAIN_DATASET_BUCKET"},
	{"ai.assistModel", "AI_ASSIST_MODEL"},
	{"ai.assistMaxTokens", "AI_ASSIST_MAX_TOKENS"},
	{"ai.perUserRpm", "AI_PER_USER_RPM"},
	{"ai.perUserConcurrency", "AI_PER_USER_CONCURRENCY"},
	{"ai.perUserDailyTokens", "AI_PER_USER_DAILY_TOKENS"},
	{"ai.requestTimeoutSeconds", "AI_REQUEST_TIMEOUT_SECONDS"},
	{"ai.webSearchEnabled", "AI_WEB_SEARCH_ENABLED"},
	{"ai.webSearchEndpoint", "AI_WEB_SEARCH_ENDPOINT"},
	{"ai.webSearchTimeoutSeconds", "AI_WEB_SEARCH_TIMEOUT_SECONDS"},
	{"tracing.enabled", "TRACING_ENABLED"},
	{"tracing.exporter", "TRACING_EXPORTER"},
	{"tracing.sampleRatio", "TRACING_SAMPLE_RATIO"},
	{"observability.metricsToken", "OBSERVABILITY_METRICS_TOKEN"},
	{"observability.docsEnabled", "OBSERVABILITY_DOCS_ENABLED"},
}

// bindAllEnv 按表逐项 BindEnv（viper 绑定环境变量覆盖）
func bindAllEnv() {
	for _, b := range envBindings {
		viper.BindEnv(b[0], b[1])
	}
}

// Load 读取配置文件 + 默认值 + 环境变量覆盖，末尾把 addr 拆分灌进 RestConf。
// Config 文件路径优先级：CONFIG_PATH env > configs/config.yml > 当前目录 config.yml > 默认值。
func Load() (*Config, error) {
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath("configs")
	viper.AddConfigPath(".")

	// ---- 默认值 ----
	viper.SetDefault("environment", "development")
	viper.SetDefault("database.host", "localhost")
	viper.SetDefault("database.port", 5432)
	viper.SetDefault("database.user", "postgres")
	viper.SetDefault("database.password", "postgres")
	viper.SetDefault("database.dbname", "compute")
	viper.SetDefault("database.sslmode", "disable")
	viper.SetDefault("database.schema", "public")
	viper.SetDefault("database.maxOpenConns", 20)
	viper.SetDefault("addr", ":8080")
	viper.SetDefault("grpcAddr", ":9090")
	viper.SetDefault("internalRpcToken", "")
	viper.SetDefault("grpcTls.enabled", false)
	viper.SetDefault("grpcTls.certFile", "")
	viper.SetDefault("grpcTls.keyFile", "")
	viper.SetDefault("grpcTls.clientCertFile", "")
	viper.SetDefault("grpcTls.clientKeyFile", "")
	viper.SetDefault("grpcTls.caFile", "")
	viper.SetDefault("grpcTls.serverName", "")
	viper.SetDefault("k8s.namespace", "default")
	viper.SetDefault("redis.addr", "localhost:6379")
	viper.SetDefault("redis.password", "")
	viper.SetDefault("redis.db", 0)
	viper.SetDefault("auth.secret", "dev-secret-change-in-production") // 生产必须通过 AUTH_SECRET 环境变量覆盖
	viper.SetDefault("auth.ttlHours", 24)
	viper.SetDefault("auth.devResetToken", false) // 密码找回令牌仅 dev 模式回传，生产必须 false
	viper.SetDefault("auth.resetPasswordUrl", "") // 生产配 SMTP 时建议显式设置为 https://<host>/web/reset-password
	viper.SetDefault("auth.smtp.host", "")        // 未配置 SMTP 时生产找回密码返回明确的服务未启用提示
	viper.SetDefault("auth.smtp.port", 587)       // 默认 SMTP 提交端口（STARTTLS）
	viper.SetDefault("auth.smtp.username", "")
	viper.SetDefault("auth.smtp.password", "")
	viper.SetDefault("auth.smtp.from", "")
	viper.SetDefault("scheduler.simulate", false)      // 生产默认关闭学习模式
	viper.SetDefault("scheduler.tickInterval", 500)    // 默认 500ms
	viper.SetDefault("scheduler.terminalTTLHours", 24) // 终态任务保留 24h
	viper.SetDefault("scheduler.cronEnabled", true)    // 启用 Cron 定时触发（第一梯队-1）
	viper.SetDefault("rateLimit.rules", "")            // 默认不限流
	// 阶段 B：MLflow / MinIO / 训练默认配置
	viper.SetDefault("mlflow.trackingUri", "http://localhost:5000")
	viper.SetDefault("mlflow.podTrackingUri", "http://172.19.0.101:5000") // compose 静态 IP（kind 节点已接入 compose 网络）
	viper.SetDefault("minio.endpoint", "http://localhost:9000")
	viper.SetDefault("minio.podEndpoint", "http://172.19.0.100:9000")
	viper.SetDefault("minio.accessKey", "") // 凭证不得硬编码默认值：由 YAML/env（MINIO_ACCESS_KEY）注入
	viper.SetDefault("minio.secretKey", "") // 凭证不得硬编码默认值：由 YAML/env（MINIO_SECRET_KEY）注入
	viper.SetDefault("training.image", "mini-ml-trainer:cpu")
	viper.SetDefault("training.experimentName", "ml-platform")
	viper.SetDefault("ai.assistModel", "qwen-7b") // 免费 AI 辅助默认走 60 本地 vLLM（OpenAI 兼容）
	viper.SetDefault("ai.allowedModels", []string{"qwen-7b"})
	viper.SetDefault("ai.assistMaxTokens", 2048)
	viper.SetDefault("ai.perUserRpm", 20)
	viper.SetDefault("ai.perUserConcurrency", 2)
	viper.SetDefault("ai.perUserDailyTokens", 200000)
	viper.SetDefault("ai.requestTimeoutSeconds", 90)
	viper.SetDefault("ai.webSearchEnabled", true)
	viper.SetDefault("ai.webSearchEndpoint", "https://cn.bing.com/search")
	viper.SetDefault("ai.webSearchTimeoutSeconds", 8)
	viper.SetDefault("training.namespace", "")
	viper.SetDefault("training.timeoutSeconds", 3600)
	viper.SetDefault("training.defaultBackoffLimit", 2)
	viper.SetDefault("training.checkpointInterval", 1)
	viper.SetDefault("training.modelDir", "/opt/ml/model")
	viper.SetDefault("training.datasetDir", "/opt/ml/input/data/train")
	viper.SetDefault("training.validationDir", "/opt/ml/input/data/validation")
	viper.SetDefault("training.outputDir", "/opt/ml/output/data")
	viper.SetDefault("training.checkpointDir", "/opt/ml/checkpoints")
	viper.SetDefault("training.storageUri", "")
	viper.SetDefault("training.modelBucket", "models")
	viper.SetDefault("training.datasetBucket", "datasets")
	// 阶段 C：推理网关默认配置
	viper.SetDefault("gateway.apiKeys", "")
	viper.SetDefault("gateway.allowAnonymous", false)
	viper.SetDefault("gateway.allowPrivateEndpoints", false)
	viper.SetDefault("gateway.timeoutSeconds", 120)
	viper.SetDefault("gateway.queueTimeoutMs", 2000)
	viper.SetDefault("gateway.defaultMaxConcurrency", 8)
	viper.SetDefault("gateway.circuitBreakerFailureThreshold", 3)
	viper.SetDefault("gateway.circuitBreakerOpenSeconds", 15)
	viper.SetDefault("gateway.maxRetries", 0)
	viper.SetDefault("gateway.retryBackoffMs", 50)
	viper.SetDefault("gateway.routeCacheTtlMs", 1000)
	viper.SetDefault("gateway.canaryAutoRollback", false)
	viper.SetDefault("gateway.canaryMinRequests", 5)
	viper.SetDefault("gateway.canaryMaxErrorRate", 0.5)
	viper.SetDefault("gateway.canaryMaxAvgLatencyMs", 0)
	viper.SetDefault("gateway.canaryCooldownSeconds", 60)
	viper.SetDefault("gateway.projectQuota", map[string]ProjectQuotaConfig{})
	viper.SetDefault("tracing.enabled", false) // 默认关闭（noop 零开销）
	viper.SetDefault("tracing.exporter", "")
	viper.SetDefault("tracing.sampleRatio", 1.0)
	viper.SetDefault("observability.metricsToken", "")

	// ---- 环境变量绑定（表驱动，见 envBindings）----
	bindAllEnv()

	if path := os.Getenv("CONFIG_PATH"); path != "" {
		viper.SetConfigFile(path)
	}
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("read config: %w", err)
		}
		// 兼容 .yml：SetConfigType("yaml") 使 viper 只搜索 config.yaml，
		// 此处显式回退到 config.yml（项目约定文件名）。
		for _, p := range []string{"configs/config.yml", "config.yml"} {
			if _, statErr := os.Stat(p); statErr == nil {
				viper.SetConfigFile(p)
				if err := viper.ReadInConfig(); err == nil {
					break
				}
			}
		}
	}

	var c Config
	if err := viper.Unmarshal(&c); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	c.Environment = strings.ToLower(strings.TrimSpace(c.Environment))
	if c.Environment == "" {
		c.Environment = "development"
	}
	if c.Observability.DocsEnabled == nil {
		enabled := !c.IsProduction()
		c.Observability.DocsEnabled = &enabled
	}

	// ---- 解析 CONCURRENCY_LIMITS 环境变量（"gpu:2,cpu:10" 格式）----
	// 注意：viper.GetString("CONCURRENCY_LIMITS") 未 BindEnv 读不到环境变量，必须用 os.Getenv
	if raw := os.Getenv("CONCURRENCY_LIMITS"); raw != "" {
		c.Scheduler.ConcurrencyLimits = parseConcurrencyLimits(raw)
	}
	// 解析 AI_ALLOWED_MODELS（逗号分隔）：Viper 对 []string 环境变量按空白切分，不适合逗号列表
	if raw := strings.TrimSpace(os.Getenv("AI_ALLOWED_MODELS")); raw != "" {
		allowed := make([]string, 0)
		for _, item := range strings.Split(raw, ",") {
			if item = strings.TrimSpace(item); item != "" {
				allowed = append(allowed, item)
			}
		}
		c.AI.AllowedModels = allowed
	}

	// ---- 弹性伸缩量纲校验：阈值是队列深度占比（0-1），非绝对计数 ----
	// 旧注释误导为"队列深度 > 此值"，运维可能填绝对计数（如 80）致阈值恒真/恒假。
	// 启用时 fail-fast，让量纲错误在启动即暴露而非静默错扩缩。
	if c.Scheduler.ElasticScaling.Enabled {
		es := c.Scheduler.ElasticScaling
		if es.MinReplicas < 0 || es.MaxReplicas <= 0 || es.MinReplicas > es.MaxReplicas {
			return nil, fmt.Errorf("scheduler.elasticScaling: minReplicas(%d) 须 ∈ [0, maxReplicas(%d))", es.MinReplicas, es.MaxReplicas)
		}
		if es.ScaleUpThreshold < 0 || es.ScaleUpThreshold > 1 {
			return nil, fmt.Errorf("scheduler.elasticScaling.scaleUpThreshold(%v) 须 ∈ [0,1]（队列深度占比，非绝对计数）", es.ScaleUpThreshold)
		}
		if es.ScaleDownThreshold < 0 || es.ScaleDownThreshold > 1 {
			return nil, fmt.Errorf("scheduler.elasticScaling.scaleDownThreshold(%v) 须 ∈ [0,1]（队列深度占比，非绝对计数）", es.ScaleDownThreshold)
		}
		if es.CooldownSeconds < 0 {
			return nil, fmt.Errorf("scheduler.elasticScaling.cooldownSeconds(%d) 须 >= 0", es.CooldownSeconds)
		}
	}

	// ---- 把 addr 拆分灌进 RestConf（go-zero 约定：RestConf.Host/Port 由调用方填）----
	host, portStr, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return nil, fmt.Errorf("invalid addr %q: %w", c.Addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid port %q: must be 1-65535", portStr)
	}
	if host == "" {
		host = "0.0.0.0" // RestConf 默认值，但显式填避免歧义
	}
	c.RestConf.Host = host
	c.RestConf.Port = port
	applyRestDefaults(&c)

	// ---- 必填校验 ----
	if c.Database.DBName == "" {
		return nil, fmt.Errorf("database.dbname must not be empty")
	}
	if c.Database.Schema == "" {
		c.Database.Schema = "public"
	}
	if !isValidPGIdentifier(c.Database.Schema) {
		return nil, fmt.Errorf("database.schema %q must match [a-zA-Z_][a-zA-Z0-9_]*", c.Database.Schema)
	}
	if c.Database.MaxOpenConns <= 0 {
		c.Database.MaxOpenConns = 20
	}
	// JWT 密钥 fail-fast：非 dev 模式使用公开默认密钥时任何人可伪造 admin token
	if c.Auth.Secret == "" || c.Auth.Secret == "dev-secret-change-in-production" {
		return nil, fmt.Errorf("auth.secret must be set via AUTH_SECRET env or config (default dev secret is rejected)")
	}
	if strings.TrimSpace(c.InternalRPCToken) != "" && c.InternalRPCToken == c.Auth.Secret {
		return nil, fmt.Errorf("internalRpcToken must not reuse auth.secret (set a dedicated INTERNAL_RPC_TOKEN)")
	}
	// 推理网关 fail-closed：未配置任何 API Key 时默认拒绝启动，除非显式开启 gateway.allowAnonymous（审计 P1-6）
	// 同时拒绝已知公开默认 Key（sk-mini-inference-dev），防止默认部署被公开凭据接管（安全 P0）。
	const insecureDefaultGatewayKey = "sk-mini-inference-dev"
	hasGatewayKey := false
	for _, k := range strings.Split(c.Gateway.APIKeys, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if k == insecureDefaultGatewayKey {
			return nil, fmt.Errorf("gateway.apiKeys must not use the public default key %q: set a random GATEWAY_API_KEYS value or explicitly use gateway.allowAnonymous for local dev only", insecureDefaultGatewayKey)
		}
		hasGatewayKey = true
	}
	if !hasGatewayKey && !c.Gateway.AllowAnonymous {
		return nil, fmt.Errorf("gateway.apiKeys is empty: set GATEWAY_API_KEYS or explicitly enable gateway.allowAnonymous for local dev only")
	}
	if err := validateProductionGuards(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

// validateProductionGuards 生产环境启动安全基线（对齐 12-Factor / 云平台生产配置校验）：
// 生产误开 dev 后门或回退默认口令时拒绝启动，避免静默带病上线。
func validateProductionGuards(c *Config) error {
	if !c.IsProduction() {
		return nil
	}
	if c.Auth.DevResetToken {
		return fmt.Errorf("production: auth.devResetToken must be false (dev-only password reset token leak)")
	}
	if strings.TrimSpace(c.InternalRPCToken) == "" {
		return fmt.Errorf("production: internalRpcToken must be set via INTERNAL_RPC_TOKEN (do not reuse AUTH_SECRET)")
	}
	if len(strings.TrimSpace(c.InternalRPCToken)) < 16 {
		return fmt.Errorf("production: internalRpcToken must be at least 16 characters")
	}
	if c.Gateway.AllowAnonymous {
		return fmt.Errorf("production: gateway.allowAnonymous must be false (anonymous inference access)")
	}
	if c.Scheduler.Simulate {
		return fmt.Errorf("production: scheduler.simulate must be false (fake task completion)")
	}
	if strings.TrimSpace(c.Database.Password) == "" || c.Database.Password == "postgres" {
		return fmt.Errorf("production: database.password must not be empty or the default \"postgres\"")
	}
	if err := validateProductionGRPCTLS(c); err != nil {
		return err
	}
	return nil
}

func validateProductionGRPCTLS(c *Config) error {
	if !c.GRPCTLS.Enabled {
		return fmt.Errorf("production: grpcTls.enabled must be true (service-to-service gRPC requires mTLS; set GRPC_TLS_ENABLED=true and mount certs)")
	}
	if strings.TrimSpace(c.GRPCTLS.CertFile) == "" || strings.TrimSpace(c.GRPCTLS.KeyFile) == "" ||
		strings.TrimSpace(c.GRPCTLS.ClientCertFile) == "" || strings.TrimSpace(c.GRPCTLS.ClientKeyFile) == "" ||
		strings.TrimSpace(c.GRPCTLS.CAFile) == "" {
		return fmt.Errorf("production: grpcTls certFile/keyFile/clientCertFile/clientKeyFile/caFile must be configured")
	}
	return nil
}

func isValidPGIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// applyRestDefaults 补齐 go-zero RestConf 默认值。
// 根因：Config 内嵌 rest.RestConf 但通过 viper.Unmarshal 直接反序列化，绕过了 go-zero conf 的
// json:",default=..." 默认值填充，导致 Timeout/Middlewares 全为零值（无请求超时、无 panic 恢复、
// 无连接数保护）。此处显式填充生产默认值；SSE 路由使用 rest.WithSSE() 并携带 Accept: text/event-stream，
// go-zero TimeoutHandler 对 SSE 请求自动跳过，不受全局 300s 超时影响。
func applyRestDefaults(c *Config) {
	if c.RestConf.Timeout <= 0 {
		c.RestConf.Timeout = 300000 // 300s：覆盖长上下文非流式 LLM 调用
	}
	if c.RestConf.MaxConns <= 0 {
		c.RestConf.MaxConns = 10000
	}
	if c.RestConf.MaxBytes <= 0 {
		c.RestConf.MaxBytes = 8 << 20 // 与 handler.maxRequestBodyBytes 对齐
	}
	if c.RestConf.CpuThreshold <= 0 || c.RestConf.CpuThreshold > 1000 {
		c.RestConf.CpuThreshold = 900
	}
	c.RestConf.Middlewares.Timeout = true
	c.RestConf.Middlewares.Recover = true
	c.RestConf.Middlewares.MaxConns = true
	// 不开启 MaxBytes 中间件：业务层已有 8MB 统一限制与批量推理 2MB 细分限制，避免双重截断口径不一致。
}

// parseConcurrencyLimits 解析 "gpu:2,cpu:10" 格式为 map[string]int
func parseConcurrencyLimits(raw string) map[string]int {
	out := make(map[string]int)
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), ":", 2)
		if len(parts) != 2 {
			continue
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n <= 0 {
			continue
		}
		out[parts[0]] = n
	}
	return out
}
