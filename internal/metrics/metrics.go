// Package metrics 暴露 Prometheus 指标：HTTP 层（请求量/延迟/在途）+ 业务层
// （提交量/各阶段任务数/队列深度/对账轮次/并发占用）。
// 设计：所有指标在包初始化时注册，handler 与各循环通过包级函数打点，
// main 只需把 Middleware 包在路由外层 + 暴露 /metrics 端点。
package metrics // metrics 层：Prometheus 指标定义与采集，HTTP 与业务循环共用

import (
	"net/http" // 中间件与 promhttp
	"strconv"  // 状态码 int -> label string
	"time"     // 延迟直方图时间源

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// ---- HTTP 层指标 ----

// httpRequestsTotal 按 method/path/status 统计请求量（排查 4xx/5xx 分布）
var httpRequestsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "Total number of HTTP requests by method, path and status code.",
	},
	[]string{"method", "path", "status"},
)

// httpInflight 当前在途请求数（过载时逼近连接池上限）
var httpInflight = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Name: "http_inflight_requests",
		Help: "Number of HTTP requests currently being served.",
	},
)

// httpRequestDuration 请求延迟分布（P99 排障核心指标）
var httpRequestDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "HTTP request latency in seconds.",
		Buckets: prometheus.DefBuckets, // 0.005~10s：覆盖本项目读写超时量级
	},
	[]string{"method", "path"},
)

// ---- 业务层指标 ----

// tasksSubmittedTotal 累计提交量（按提交人维度可扩展）
var tasksSubmittedTotal = prometheus.NewCounter(
	prometheus.CounterOpts{
		Name: "tasks_submitted_total",
		Help: "Total number of tasks submitted via the API.",
	},
)

// tasksByPhase 各状态机阶段当前任务数（面板核心：Pending 堆积 = worker 堵了）
var tasksByPhase = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "tasks_by_phase",
		Help: "Current number of tasks in each state machine phase.",
	},
	[]string{"phase"},
)

// queueDepth Redis 队列积压深度（消费速度 < 提交速度时上涨）
var queueDepth = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Name: "queue_depth",
		Help: "Number of tasks waiting in the dispatch queue.",
	},
)

// reconcileTotal 对账轮次计数（每轮每 Job 处理一次）
var reconcileTotal = prometheus.NewCounter(
	prometheus.CounterOpts{
		Name: "reconcile_total",
		Help: "Total number of K8s job status reconciliations applied to PG.",
	},
)

// reconcileErrorsTotal 对账失败次数（真故障信号：集群 API 挂了会涨）
var reconcileErrorsTotal = prometheus.NewCounter(
	prometheus.CounterOpts{
		Name: "reconcile_errors_total",
		Help: "Total errors encountered while reconciling K8s job status.",
	},
)

// concurrencyInUse 各并发分组当前占用数（限流闸门水位）
var concurrencyInUse = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "concurrency_in_use",
		Help: "Number of concurrent slots currently occupied per group.",
	},
	[]string{"group"},
)

// driftPromptLengthAvg 数据漂移监控：模型近窗平均 prompt 长度（基线）
var driftPromptLengthAvg = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "drift_prompt_length_avg",
		Help: "Average prompt length per model in the drift window.",
	},
	[]string{"model"},
)

// driftAlertsTotal 数据漂移告警次数（超过基线 1.5 倍）
var driftAlertsTotal = prometheus.NewCounter(
	prometheus.CounterOpts{
		Name: "drift_alerts_total",
		Help: "Total data drift alerts (prompt length > 1.5x baseline).",
	},
)

// trainingJobsByPhase 阶段 B：各状态机阶段训练任务数
var trainingJobsByPhase = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "training_jobs_by_phase",
		Help: "Current number of training jobs in each state machine phase.",
	},
	[]string{"phase"},
)

// ---- 阶段 C：推理网关指标（TTFT / TPOT / 吞吐 / 并发 / 队列）----

var inferenceRequestsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_requests_total",
		Help: "Total inference gateway requests by model and HTTP status.",
	},
	[]string{"model", "status"},
)

var inferenceRequestDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "llm_request_duration_seconds",
		Help:    "End-to-end inference request latency in seconds.",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120},
	},
	[]string{"model"},
)

var inferenceTTFT = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "llm_ttft_seconds",
		Help:    "Time to first token (TTFT) in seconds for streaming inference.",
		Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30},
	},
	[]string{"model"},
)

var inferenceTPOT = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "llm_tpot_seconds",
		Help:    "Time per output token (TPOT) in seconds for streaming inference.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.02, 0.05, 0.1, 0.25, 0.5, 1},
	},
	[]string{"model"},
)

var inferenceTokensTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_tokens_total",
		Help: "Total prompt/completion tokens processed by the gateway.",
	},
	[]string{"model", "type"},
)

var inferenceInflight = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "llm_inflight_requests",
		Help: "In-flight inference requests per model.",
	},
	[]string{"model"},
)

var inferenceQueueDepth = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "llm_queue_depth",
		Help: "Inference requests waiting for a concurrency slot per model.",
	},
	[]string{"model"},
)

var inferenceServiceReplicas = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "llm_service_replicas",
		Help: "Inference service replicas by service and type (ready/desired).",
	},
	[]string{"service", "type"},
)

// ---- 阶段 C 优化：多厂商/版本/成本/降级/熔断指标 ----

var inferenceProviderRequestsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_provider_requests_total",
		Help: "Inference provider requests by provider, model, status, stream.",
	},
	[]string{"provider", "model", "status", "stream"},
)

var inferenceProviderDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "llm_provider_duration_seconds",
		Help:    "Inference provider request latency by provider/model.",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120},
	},
	[]string{"provider", "model"},
)

var inferenceProviderTokensTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_provider_tokens_total",
		Help: "Inference tokens by provider/model/type (prompt/completion/cached).",
	},
	[]string{"provider", "model", "type"},
)

var inferenceCostTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_cost_total",
		Help: "Estimated inference cost by provider/model (price catalog units).",
	},
	[]string{"provider", "model"},
)

var inferenceFallbacksTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_fallbacks_total",
		Help: "Inference fallback events from provider A to provider B.",
	},
	[]string{"model", "from_provider", "to_provider"},
)

var inferenceCircuitState = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "llm_circuit_state",
		Help: "Circuit breaker state (0=closed,1=half_open,2=open) by provider/model.",
	},
	[]string{"provider", "model"},
)

var inferenceCacheHitsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "llm_cache_hits_total",
		Help: "Exact/semantic cache hits by model/type.",
	},
	[]string{"model", "type"},
)

// register 一次性注册全部指标（包 init 时调用，重复注册会 panic，幂等靠 init 保证）
func init() {
	prometheus.MustRegister(
		httpRequestsTotal,
		httpInflight,
		httpRequestDuration,
		tasksSubmittedTotal,
		tasksByPhase,
		queueDepth,
		reconcileTotal,
		reconcileErrorsTotal,
		concurrencyInUse,
		trainingJobsByPhase,
		driftPromptLengthAvg,
		driftAlertsTotal,
		inferenceRequestsTotal,
		inferenceRequestDuration,
		inferenceTTFT,
		inferenceTPOT,
		inferenceTokensTotal,
		inferenceInflight,
		inferenceQueueDepth,
		inferenceServiceReplicas,
		inferenceProviderRequestsTotal,
		inferenceProviderDuration,
		inferenceProviderTokensTotal,
		inferenceCostTotal,
		inferenceFallbacksTotal,
		inferenceCircuitState,
		inferenceCacheHitsTotal,
	)
}

// ---- 打点函数（handler / main / 各循环调用）----

// ObserveHTTPRequest 记录一次 HTTP 请求：计数 + 在途增减 + 延迟采样
func ObserveHTTPRequest(method, path string, status int, start time.Time) {
	httpRequestsTotal.WithLabelValues(method, path, strconv.Itoa(status)).Inc() // 计数
	httpInflight.Dec()                                                          // 在途 -1
	httpRequestDuration.WithLabelValues(method, path).Observe(                  // 延迟
		time.Since(start).Seconds())
}

// IncInflight 请求进入时在途 +1（中间件调用）
func IncInflight() { httpInflight.Inc() }

// IncTaskSubmit 提交计数 +1（handler submit 成功调用）
func IncTaskSubmit() { tasksSubmittedTotal.Inc() }

// SetTasksByPhase 刷新各阶段任务数（main 定时采样 PG 调用）
func SetTasksByPhase(phase string, n int) {
	tasksByPhase.WithLabelValues(phase).Set(float64(n))
}

// SetTrainingJobsByPhase 刷新各阶段训练任务数（阶段 B 指标采样）
func SetTrainingJobsByPhase(phase string, n int) {
	trainingJobsByPhase.WithLabelValues(phase).Set(float64(n))
}

// SetQueueDepth 刷新队列深度（worker 周期采样 Redis 调用）
func SetQueueDepth(n int) { queueDepth.Set(float64(n)) }

// ObserveInferenceRequest 记录一次推理网关请求（延迟 / TTFT / TPOT / token / 状态码）
func ObserveInferenceRequest(model string, status int, latencySec, ttftSec, tpotSec float64, promptTokens, completionTokens int, stream bool) {
	inferenceRequestsTotal.WithLabelValues(model, strconv.Itoa(status)).Inc()
	inferenceRequestDuration.WithLabelValues(model).Observe(latencySec)
	if completionTokens > 0 {
		inferenceTokensTotal.WithLabelValues(model, "completion").Add(float64(completionTokens))
	}
	if promptTokens > 0 {
		inferenceTokensTotal.WithLabelValues(model, "prompt").Add(float64(promptTokens))
	}
	if stream {
		if ttftSec > 0 {
			inferenceTTFT.WithLabelValues(model).Observe(ttftSec)
		}
		if tpotSec > 0 {
			inferenceTPOT.WithLabelValues(model).Observe(tpotSec)
		}
	}
}

// SetInferenceInflight 刷新模型当前在途请求数
func SetInferenceInflight(model string, n int) {
	inferenceInflight.WithLabelValues(model).Set(float64(n))
}

// SetInferenceQueueDepth 刷新模型当前排队请求数
func SetInferenceQueueDepth(model string, n int) {
	inferenceQueueDepth.WithLabelValues(model).Set(float64(n))
}

// SetInferenceServiceReplicas 刷新推理服务副本数
func SetInferenceServiceReplicas(service, typ string, n int) {
	inferenceServiceReplicas.WithLabelValues(service, typ).Set(float64(n))
}

// ObserveInferenceProvider 记录带 provider/版本/成本/降级信息的推理结果
func ObserveInferenceProvider(provider, model, version, status string, stream bool,
	latencySec float64, promptTokens, completionTokens, cachedTokens int, cost float64) {
	streamLabel := strconv.FormatBool(stream)
	inferenceProviderRequestsTotal.WithLabelValues(provider, model, status, streamLabel).Inc()
	inferenceProviderDuration.WithLabelValues(provider, model).Observe(latencySec)
	if promptTokens > 0 {
		inferenceProviderTokensTotal.WithLabelValues(provider, model, "prompt").Add(float64(promptTokens))
	}
	if completionTokens > 0 {
		inferenceProviderTokensTotal.WithLabelValues(provider, model, "completion").Add(float64(completionTokens))
	}
	if cachedTokens > 0 {
		inferenceProviderTokensTotal.WithLabelValues(provider, model, "cached").Add(float64(cachedTokens))
	}
	if cost > 0 {
		inferenceCostTotal.WithLabelValues(provider, model).Add(cost)
	}
}

// IncInferenceFallback 记录一次 provider 降级/重试切换
func IncInferenceFallback(model, fromProvider, toProvider string) {
	inferenceFallbacksTotal.WithLabelValues(model, fromProvider, toProvider).Inc()
}

// SetInferenceCircuitState 刷新熔断器状态（closed=0, half_open=1, open=2）
func SetInferenceCircuitState(provider, model, state string) {
	var v float64
	switch state {
	case "open":
		v = 2
	case "half_open":
		v = 1
	default:
		v = 0
	}
	inferenceCircuitState.WithLabelValues(provider, model).Set(v)
}

// IncInferenceCacheHit 记录缓存命中
func IncInferenceCacheHit(model, cacheType string) {
	inferenceCacheHitsTotal.WithLabelValues(model, cacheType).Inc()
}

// IncReconcile 成功对账一次（对账循环终态回写调用）
func IncReconcile() { reconcileTotal.Inc() }

// IncReconcileError 对账失败一次（list/transition 报错调用）
func IncReconcileError() { reconcileErrorsTotal.Inc() }

// SetConcurrencyInUse 刷新分组占用数（worker Acquire/Release 调用）
func SetConcurrencyInUse(group string, n int) {
	concurrencyInUse.WithLabelValues(group).Set(float64(n))
}

// ObserveDriftPromptLength 记录模型近窗平均 prompt 长度；超过基线 1.5 倍计一次漂移告警
func ObserveDriftPromptLength(model string, avgLen float64, baseline float64) {
	driftPromptLengthAvg.WithLabelValues(model).Set(avgLen)
	if baseline > 0 && avgLen > baseline*1.5 {
		driftAlertsTotal.Inc()
	}
}

// ---- HTTP 端点 ----

// Handler 返回 /metrics 的 HTTP handler（main 直接挂到路由）
func Handler() http.Handler {
	return promhttp.Handler() // 默认 registry 抓取，Prometheus 按 scrape_interval 拉
}

// Middleware 包装路由：记录请求量/在途/延迟（duration 从进入到写出）
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		IncInflight() // 在途 +1
		// defer 保证 Dec 必然执行：handler panic 时 net/http 兜底恢复，
		// 但 ObserveHTTPRequest（含 Dec）若不兜底就永不执行，指标单调虚高。
		status := 0 // 占位：0 = handler 未写状态码，defer 时按 200 兜底
		defer func() {
			if status == 0 {
				status = http.StatusOK
			}
			ObserveHTTPRequest(r.Method, r.URL.Path, status, start)
		}()

		rec := &statusRecorder{ResponseWriter: w, status: &status}
		next.ServeHTTP(rec, r)
	})
}

// statusRecorder 包装 ResponseWriter 捕获状态码（prometheus 中间件标准手法）
type statusRecorder struct {
	http.ResponseWriter
	status *int // 共享变量：WriteHeader 时写入，defer 直接读取
}

// WriteHeader 记录状态码后透传给底层（handler 真正写响应的时刻）
func (s *statusRecorder) WriteHeader(code int) {
	*s.status = code
	s.ResponseWriter.WriteHeader(code)
}
