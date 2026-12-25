// Package tests 集成测试：验证 REST API + PG 状态机的端到端行为。
// HTTP 层使用 go-zero handler（签名兼容 http.HandlerFunc），直接挂到 httptest ServeMux。
// 中间件（auth/metrics）跳过——dev 模式 authSvc=nil 放行，指标层测业务逻辑无关。
// 运行：go test ./tests/ -v -count=1
package tests

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/config"
	"base/internal/gateway"
	"base/internal/handler"
	"base/internal/store"
	"base/internal/svc"
)

// TestMain 全局初始化：连接 PG，执行迁移（幂等）
func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5432/compute?sslmode=disable"
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		fmt.Println("skip integration tests:", err)
		os.Exit(0)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		fmt.Println("skip integration tests:", err)
		os.Exit(0)
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS task (
			id TEXT PRIMARY KEY, uid TEXT, job_name TEXT, phase TEXT NOT NULL,
			attempt INT NOT NULL DEFAULT 0, message TEXT NOT NULL DEFAULT '',
			image TEXT NOT NULL, command JSONB NOT NULL DEFAULT '[]',
			timeout_seconds INT NOT NULL DEFAULT 600, backoff_limit INT NOT NULL DEFAULT 2,
			concurrency_group TEXT NOT NULL DEFAULT '', cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
			submitter TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), terminal_at TIMESTAMPTZ
		);
		CREATE TABLE IF NOT EXISTS task_event (
			id BIGSERIAL PRIMARY KEY, task_id TEXT NOT NULL REFERENCES task(id),
			from_phase TEXT NOT NULL, to_phase TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE INDEX IF NOT EXISTS idx_task_event_task ON task_event (task_id, created_at);
		CREATE TABLE IF NOT EXISTS concurrency_counter (
			concurrency_group TEXT PRIMARY KEY, running INT NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS training_job (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '', image TEXT NOT NULL,
			command JSONB NOT NULL DEFAULT '[]', config TEXT NOT NULL DEFAULT '',
			workers INT NOT NULL DEFAULT 1, gpu_per_worker INT NOT NULL DEFAULT 0,
			resources JSONB DEFAULT NULL, timeout_seconds INT NOT NULL DEFAULT 0,
			backoff_limit INT NOT NULL DEFAULT 2, resume BOOLEAN NOT NULL DEFAULT FALSE,
			spot BOOLEAN NOT NULL DEFAULT FALSE, checkpoint_s3_uri TEXT NOT NULL DEFAULT '', experiment_name TEXT NOT NULL DEFAULT '',
			mlflow_experiment_id TEXT NOT NULL DEFAULT '', mlflow_run_id TEXT NOT NULL DEFAULT '',
			model_name TEXT NOT NULL DEFAULT '', model_version TEXT NOT NULL DEFAULT '',
			phase TEXT NOT NULL, attempt INT NOT NULL DEFAULT 0, message TEXT NOT NULL DEFAULT '',
			job_name TEXT, cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
			submitter TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), terminal_at TIMESTAMPTZ
		);
		CREATE TABLE IF NOT EXISTS training_job_event (
			id BIGSERIAL PRIMARY KEY, job_id TEXT NOT NULL REFERENCES training_job(id),
			from_phase TEXT NOT NULL, to_phase TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS training_pipeline (
			id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', image TEXT NOT NULL,
			config TEXT NOT NULL DEFAULT '', experiment_name TEXT NOT NULL DEFAULT '',
			model_name TEXT NOT NULL DEFAULT '', min_accuracy DOUBLE PRECISION NOT NULL DEFAULT 0,
			workers INT NOT NULL DEFAULT 1, timeout_seconds INT NOT NULL DEFAULT 3600,
			backoff_limit INT NOT NULL DEFAULT 2, phase TEXT NOT NULL,
			current_step TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '',
			data_task_id TEXT NOT NULL DEFAULT '', train_job_id TEXT NOT NULL DEFAULT '',
			mlflow_run_id TEXT NOT NULL DEFAULT '', model_version TEXT NOT NULL DEFAULT '',
			eval_score DOUBLE PRECISION NOT NULL DEFAULT 0, attempt INT NOT NULL DEFAULT 0,
			submitter TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), terminal_at TIMESTAMPTZ
		);
		CREATE TABLE IF NOT EXISTS pipeline_step (
			id BIGSERIAL PRIMARY KEY, pipeline_id TEXT NOT NULL REFERENCES training_pipeline(id),
			step TEXT NOT NULL, phase TEXT NOT NULL, message TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS inference_service (
			id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', model_name TEXT NOT NULL,
			model_version TEXT NOT NULL DEFAULT 'v1', engine TEXT NOT NULL DEFAULT 'vllm',
			backend TEXT NOT NULL DEFAULT 'k8s', image TEXT NOT NULL DEFAULT '',
			command JSONB NOT NULL DEFAULT '[]'::jsonb, args JSONB NOT NULL DEFAULT '[]'::jsonb,
			port INT NOT NULL DEFAULT 8000, replicas INT NOT NULL DEFAULT 1,
			min_replicas INT NOT NULL DEFAULT 1, max_replicas INT NOT NULL DEFAULT 1,
			gpu_per_replica INT NOT NULL DEFAULT 0, resources JSONB NOT NULL DEFAULT '{}'::jsonb,
			env JSONB NOT NULL DEFAULT '{}'::jsonb, endpoint TEXT NOT NULL DEFAULT '',
			service_type TEXT NOT NULL DEFAULT 'NodePort', node_port INT NOT NULL DEFAULT 0,
			health_path TEXT NOT NULL DEFAULT '/health', max_concurrency INT NOT NULL DEFAULT 8,
			autoscaling JSONB NOT NULL DEFAULT '{}'::jsonb, crd_name TEXT,
			phase TEXT NOT NULL DEFAULT 'Pending', ready_replicas INT NOT NULL DEFAULT 0,
			current_replicas INT NOT NULL DEFAULT 0, message TEXT NOT NULL DEFAULT '',
			submitter TEXT NOT NULL DEFAULT '', model_version_ref TEXT NOT NULL DEFAULT '',
			source_run_id TEXT NOT NULL DEFAULT '', previous_model_version TEXT NOT NULL DEFAULT '',
			previous_model_version_ref TEXT NOT NULL DEFAULT '', previous_source_run_id TEXT NOT NULL DEFAULT '',
			previous_image TEXT NOT NULL DEFAULT '', training_image TEXT NOT NULL DEFAULT '',
			checkpoint_sha256 TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_inference_service_model_name_test ON inference_service (model_name);
		CREATE TABLE IF NOT EXISTS inference_request_log (
			id BIGSERIAL PRIMARY KEY, request_id TEXT NOT NULL, model TEXT NOT NULL,
			service_id TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '',
			model_version TEXT NOT NULL DEFAULT '', api_key_id TEXT NOT NULL DEFAULT '',
			project TEXT NOT NULL DEFAULT '', is_canary BOOLEAN NOT NULL DEFAULT FALSE,
			status INT NOT NULL DEFAULT 0, stream BOOLEAN NOT NULL DEFAULT FALSE,
			prompt_tokens INT NOT NULL DEFAULT 0, completion_tokens INT NOT NULL DEFAULT 0,
			cached_tokens INT NOT NULL DEFAULT 0, ttft_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
			tpot_ms DOUBLE PRECISION NOT NULL DEFAULT 0, latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
			total_cost DOUBLE PRECISION NOT NULL DEFAULT 0, client_ip TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '', prompt_length INT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS inference_api_key (
			id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', key_prefix TEXT NOT NULL DEFAULT '',
			key_hash TEXT NOT NULL UNIQUE, project TEXT NOT NULL DEFAULT 'default',
			scopes JSONB NOT NULL DEFAULT '[]'::jsonb, allowed_models JSONB NOT NULL DEFAULT '[]'::jsonb,
			rpm_limit INT NOT NULL DEFAULT 0, tpm_limit INT NOT NULL DEFAULT 0,
			token_budget BIGINT NOT NULL DEFAULT 0, enabled BOOLEAN NOT NULL DEFAULT TRUE,
			expires_at TIMESTAMPTZ, created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS inference_usage (
			id BIGSERIAL PRIMARY KEY, request_id TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '', model_version TEXT NOT NULL DEFAULT '',
			service_id TEXT NOT NULL DEFAULT '', api_key_id TEXT NOT NULL DEFAULT '',
			project TEXT NOT NULL DEFAULT '', prompt_tokens INT NOT NULL DEFAULT 0,
			completion_tokens INT NOT NULL DEFAULT 0, cached_tokens INT NOT NULL DEFAULT 0,
			input_cost DOUBLE PRECISION NOT NULL DEFAULT 0, output_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
			total_cost DOUBLE PRECISION NOT NULL DEFAULT 0, latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
			ttft_ms DOUBLE PRECISION NOT NULL DEFAULT 0, tpot_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
			status INT NOT NULL DEFAULT 0, stream BOOLEAN NOT NULL DEFAULT FALSE,
			is_canary BOOLEAN NOT NULL DEFAULT FALSE, fallback_from TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE IF NOT EXISTS inference_evaluation (
			id TEXT PRIMARY KEY, model TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'Pending',
			total_samples INT NOT NULL DEFAULT 0, passed_samples INT NOT NULL DEFAULT 0,
			pass_rate DOUBLE PRECISION NOT NULL DEFAULT 0, avg_score DOUBLE PRECISION NOT NULL DEFAULT 0,
			avg_latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0, total_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
			result JSONB NOT NULL DEFAULT '{}'::jsonb, error TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		-- 迁移补列（持久化测试库旧表缺列时补齐，与 migrations 对齐）
		ALTER TABLE training_job ADD COLUMN IF NOT EXISTS spot BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS training_image TEXT NOT NULL DEFAULT '';
		ALTER TABLE inference_service ADD COLUMN IF NOT EXISTS checkpoint_sha256 TEXT NOT NULL DEFAULT '';
		ALTER TABLE inference_request_log ADD COLUMN IF NOT EXISTS prompt_length INT NOT NULL DEFAULT 0;
	`); err != nil {
		fmt.Println("skip integration tests:", err)
		os.Exit(0)
	}

	os.Exit(m.Run())
}

// setupServer 启动测试用 HTTP 服务：handler 直接挂 httptest ServeMux。
// handler.TaskSubmitHandler 返回 http.HandlerFunc，兼容 stdlib ServeMux。
func setupServer(t *testing.T) (*httptest.Server, *sql.DB) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5432/compute?sslmode=disable"
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	st := store.New(db)
	cfg := config.Config{Gateway: config.GatewayConfig{APIKeys: "sk-test", TimeoutSeconds: 10, QueueTimeoutMs: 100}}
	svcCtx := svc.NewServiceContext(cfg, st, nil, nil, nil, nil, nil, nil) // nil userStore/k8s/queue/cache/events/mlflow
	svcCtx.Gateway = gateway.New(cfg.Gateway, st)

	mux := http.NewServeMux()
	// Go 1.22+ 语法：{id} 通配段。go-zero 的 httpx.Parse 从 pathvar.Vars 取路径参数，
	// stdlib ServeMux 不会注入，这里手动桥接 r.PathValue → pathvar.WithVars。
	withID := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			next(w, pathvar.WithVars(r, map[string]string{"id": r.PathValue("id")}))
		}
	}
	mux.HandleFunc("POST /api/v1/tasks", handler.TaskSubmitHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/tasks", handler.TaskListHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/tasks/{id}", withID(handler.TaskGetHandler(svcCtx)))
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", withID(handler.TaskCancelHandler(svcCtx)))
	// 阶段 B：训练任务 + MLflow 代理
	mux.HandleFunc("POST /api/v1/training-jobs", handler.TrainingSubmitHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/training-jobs", handler.TrainingListHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/training-jobs/{id}", withID(handler.TrainingGetHandler(svcCtx)))
	mux.HandleFunc("POST /api/v1/training-jobs/{id}/cancel", withID(handler.TrainingCancelHandler(svcCtx)))
	mux.HandleFunc("GET /api/v1/experiments", handler.ExperimentsListHandler(svcCtx))
	// 阶段 B4：训练流水线
	mux.HandleFunc("POST /api/v1/pipelines", handler.PipelineSubmitHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/pipelines", handler.PipelineListHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/pipelines/{id}", withID(handler.PipelineGetHandler(svcCtx)))
	mux.HandleFunc("POST /api/v1/pipelines/{id}/retry", withID(handler.PipelineRetryHandler(svcCtx)))
	// 阶段 C：推理服务 + 推理网关
	mux.HandleFunc("POST /api/v1/inference-services", handler.InferenceSubmitHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/inference-services", handler.InferenceListHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/inference-services/{id}", withID(handler.InferenceGetHandler(svcCtx)))
	mux.HandleFunc("PUT /api/v1/inference-services/{id}", withID(handler.InferenceUpdateHandler(svcCtx)))
	mux.HandleFunc("DELETE /api/v1/inference-services/{id}", withID(handler.InferenceDeleteHandler(svcCtx)))
	mux.HandleFunc("POST /api/v1/inference-services/{id}/scale", withID(handler.InferenceScaleHandler(svcCtx)))
	mux.HandleFunc("GET /api/v1/inference/stats", handler.InferenceStatsHandler(svcCtx))
	mux.HandleFunc("GET /api/v1/inference/requests", handler.InferenceRequestsHandler(svcCtx))
	mux.HandleFunc("POST /v1/chat/completions", svcCtx.Gateway.ChatCompletionsHandler())
	mux.HandleFunc("GET /v1/models", svcCtx.Gateway.ModelsHandler())

	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.Close() })

	return srv, db
}

// TestSubmitTask 验证幂等提交：同一 id 重复提交返回同一任务
func TestSubmitTask(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	body := fmt.Sprintf(`{"id":"test-%d","image":"busybox","command":["echo","hello"],"submitter":"tester"}`, time.Now().UnixNano())

	// 第一次提交 → 201
	resp, err := http.Post(srv.URL+"/api/v1/tasks", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("first submit: want 201, got %d", resp.StatusCode)
	}

	// 第二次同一 id → 200（幂等）
	resp2, err := http.Post(srv.URL+"/api/v1/tasks", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("second submit: want 200, got %d", resp2.StatusCode)
	}
}

// TestGetTaskNotFound 验证查询不存在任务 → 404
func TestGetTaskNotFound(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/v1/tasks/nonexistent")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get nonexistent: want 404, got %d", resp.StatusCode)
	}
}

// TestListTasks 验证空列表返回空数组（非 null）
func TestListTasks(t *testing.T) {
	srv, _ := setupServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/tasks", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("list tasks: want 200, got %d", resp.StatusCode)
	}

	// 响应统一 Envelope：{"code":0,"data":[...]}
	var env struct {
		Code int              `json:"code"`
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if env.Data == nil {
		t.Error("list tasks: want empty array, got null")
	}
}
