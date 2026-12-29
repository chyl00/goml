package logic

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

func p0MLflowRawRun(runID, expID, submitter string) map[string]any {
	tags := []map[string]string{}
	if submitter != "" {
		tags = append(tags, map[string]string{"key": "submitter", "value": submitter})
	}
	return map[string]any{
		"info": map[string]any{
			"run_id":        runID,
			"run_name":      runID,
			"experiment_id": expID,
			"status":        "FINISHED",
			"start_time":    1,
			"artifact_uri":  "s3://bucket/" + runID,
		},
		"data": map[string]any{
			"metrics": []map[string]any{{"key": "loss", "value": 0.5}},
			"params":  []map[string]string{},
			"tags":    tags,
		},
	}
}

func TestP0MLflowProxyTenantIsolation(t *testing.T) {
	runs := map[string]map[string]any{
		"run-alice":        p0MLflowRawRun("run-alice", "exp-alice", "alice"),
		"run-bob":          p0MLflowRawRun("run-bob", "exp-bob", "bob"),
		"run-leak":         p0MLflowRawRun("run-leak", "exp-alice", "bob"), // 同实验混入的他人 Run
		"run-linked-alice": p0MLflowRawRun("run-linked-alice", "exp-alice", ""),
		"run-legacy":       p0MLflowRawRun("run-legacy", "exp-alice", ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/2.0/mlflow/experiments/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"experiments": []map[string]any{
				{"experiment_id": "exp-alice", "name": "alice-exp", "lifecycle_stage": "active"},
				{"experiment_id": "exp-bob", "name": "bob-exp", "lifecycle_stage": "active"},
			}})
		case "/api/2.0/mlflow/runs/search":
			var body struct {
				ExperimentIDs []string `json:"experiment_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			ids := map[string]bool{}
			if len(body.ExperimentIDs) > 0 {
				ids[body.ExperimentIDs[0]] = true
			}
			out := []map[string]any{}
			for _, runID := range []string{"run-alice", "run-leak", "run-linked-alice", "run-bob"} {
				raw := runs[runID]
				info := raw["info"].(map[string]any)
				if ids[info["experiment_id"].(string)] {
					out = append(out, raw)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"runs": out})
		case "/api/2.0/mlflow/runs/get":
			raw, ok := runs[r.URL.Query().Get("run_id")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "run not found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"run": raw})
		case "/api/2.0/mlflow/metrics/get-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"metrics": []map[string]any{
				{"key": "loss", "value": 0.5, "timestamp": 1, "step": 1},
			}})
		case "/api/2.0/mlflow/registered-models/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"registered_models": []map[string]any{{"name": "m1"}}})
		case "/api/2.0/mlflow/model-versions/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"model_versions": []map[string]any{{
				"name": "m1", "version": "1", "current_stage": "None", "run_id": "run-alice",
			}}})
		case "/api/2.0/mlflow/model-versions/create":
			_ = json.NewEncoder(w).Encode(map[string]any{"model_version": map[string]any{
				"name": "m1", "version": "2", "current_stage": "None", "run_id": "run-alice",
			}})
		case "/api/2.0/mlflow/model-versions/transition-stage":
			_ = json.NewEncoder(w).Encode(map[string]any{"model_version": map[string]any{
				"name": "m1", "version": "1", "current_stage": "Production", "run_id": "run-alice",
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	jobs := []*model.TrainingJob{
		{ID: "t-alice", Submitter: "alice", MLflowExperimentID: "exp-alice", MLflowRunID: "run-linked-alice"},
		{ID: "t-bob", Submitter: "bob", MLflowExperimentID: "exp-bob", MLflowRunID: "run-bob"},
	}
	svcCtx := &svc.ServiceContext{
		Store:  &fakeOwnerTrainingStore{jobs: jobs},
		MLflow: mlflow.New(srv.URL),
	}
	la := NewTrainingLogic(p0ClaimsCtx("alice", false), svcCtx)
	lb := NewTrainingLogic(p0ClaimsCtx("bob", false), svcCtx)
	ladm := NewTrainingLogic(p0ClaimsCtx("root", true), svcCtx)
	lreg := NewModelRegistryLogic(p0ClaimsCtx("alice", false), svcCtx)
	lregadm := NewModelRegistryLogic(p0ClaimsCtx("root", true), svcCtx)

	// 1) 实验列表按归属过滤
	exps, err := la.ListExperiments()
	if err != nil || len(exps) != 1 || exps[0].ExperimentID != "exp-alice" {
		t.Fatalf("alice ListExperiments = %+v, err=%v; want only exp-alice", exps, err)
	}
	exps, err = ladm.ListExperiments()
	if err != nil || len(exps) != 2 {
		t.Fatalf("admin ListExperiments len=%d err=%v; want 2", len(exps), err)
	}

	// 2) Run 列表：他人实验 403；自己实验内的他人 Run 被过滤
	if _, err := la.ListRuns("exp-bob", ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice ListRuns(exp-bob) = %v, want ErrForbidden", err)
	}
	if _, err := lb.ListRuns("exp-alice", ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob ListRuns(exp-alice) = %v, want ErrForbidden", err)
	}
	runsOut, err := la.ListRuns("exp-alice", "")
	if err != nil {
		t.Fatalf("alice ListRuns(own): %v", err)
	}
	for _, r := range runsOut {
		if r.RunID == "run-leak" || r.RunID == "run-bob" {
			t.Errorf("alice saw foreign run %s in ListRuns", r.RunID)
		}
	}
	if len(runsOut) != 2 { // run-alice + run-linked-alice
		t.Fatalf("alice ListRuns own exp len=%d, want 2; runs=%+v", len(runsOut), runsOut)
	}
	adminRuns, err := ladm.ListRuns("exp-alice", "")
	if err != nil || len(adminRuns) != 3 {
		t.Fatalf("admin ListRuns(exp-alice) len=%d err=%v; want 3", len(adminRuns), err)
	}

	// 3) GetRun：自己 Run（含无 tag 但绑定训练任务）可读；他人/历史无归属拒绝
	if _, err := la.GetRun("run-alice"); err != nil {
		t.Fatalf("alice GetRun own: %v", err)
	}
	if _, err := la.GetRun("run-linked-alice"); err != nil {
		t.Fatalf("alice GetRun job-linked: %v", err)
	}
	for _, id := range []string{"run-bob", "run-legacy"} {
		if _, err := la.GetRun(id); !errors.Is(err, ErrForbidden) {
			t.Errorf("alice GetRun(%s) = %v, want ErrForbidden", id, err)
		}
	}
	if _, err := ladm.GetRun("run-legacy"); err != nil {
		t.Fatalf("admin GetRun legacy: %v", err)
	}

	// 4) CompareRuns：他人实验 403；显式混入他人 Run 403；默认列表过滤
	if _, err := lb.CompareRuns("exp-alice", ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("bob CompareRuns(exp-alice) = %v, want ErrForbidden", err)
	}
	if _, err := la.CompareRuns("exp-alice", "run-alice,run-bob"); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice CompareRuns foreign run = %v, want ErrForbidden", err)
	}
	compared, err := la.CompareRuns("exp-alice", "")
	if err != nil {
		t.Fatalf("alice CompareRuns own: %v", err)
	}
	for _, r := range compared {
		if r.RunID == "run-leak" {
			t.Errorf("alice CompareRuns leaked foreign run")
		}
	}

	// 5) 共享 MLflow Registry：非 admin 全部拒绝，admin 正常
	if _, err := lreg.RegisterModel(&types.RegisterModelReq{Name: "m1", RunID: "run-alice"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice RegisterModel = %v, want ErrForbidden", err)
	}
	if _, err := lreg.ListModels(""); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice ListModels = %v, want ErrForbidden", err)
	}
	if _, err := lreg.ListModelVersions("m1", ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice ListModelVersions = %v, want ErrForbidden", err)
	}
	if _, err := lreg.TransitionStage("m1", "1", &types.TransitionStageBody{Stage: "Production"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice TransitionStage = %v, want ErrForbidden", err)
	}
	if models, err := lregadm.ListModels(""); err != nil || len(models) != 1 {
		t.Fatalf("admin ListModels = %+v, err=%v", models, err)
	}
	if _, err := lregadm.RegisterModel(&types.RegisterModelReq{Name: "m1", RunID: "run-alice"}); err != nil {
		t.Fatalf("admin RegisterModel: %v", err)
	}
	if _, err := lregadm.ListModelVersions("m1", ""); err != nil {
		t.Fatalf("admin ListModelVersions: %v", err)
	}
	if _, err := lregadm.TransitionStage("m1", "1", &types.TransitionStageBody{Stage: "Production"}); err != nil {
		t.Fatalf("admin TransitionStage: %v", err)
	}
}
