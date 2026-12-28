package mlflow

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureServer(t *testing.T, status int, response any, outPath *string, outBody *map[string]any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*outPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 && outBody != nil {
			if err := json.Unmarshal(raw, outBody); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if response != nil {
			_ = json.NewEncoder(w).Encode(response)
		}
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL)
}

func TestLogInputsAndParams(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	c := captureServer(t, http.StatusOK, map[string]any{}, &gotPath, &gotBody)

	err := c.LogInputs(context.Background(), "run-1", []DatasetInput{{
		Name: "dataset", Digest: "abc123", SourceType: "local", Source: "s3://datasets/x.npz",
		Tags: []InputTag{{Key: "split", Value: "train"}},
	}})
	if err != nil {
		t.Fatalf("LogInputs error: %v", err)
	}
	if gotPath != "/api/2.0/mlflow/runs/log-inputs" {
		t.Fatalf("unexpected path: %s", gotPath)
	}
	if gotBody["run_id"] != "run-1" {
		t.Fatalf("unexpected run_id: %v", gotBody["run_id"])
	}
	datasets, ok := gotBody["datasets"].([]any)
	if !ok || len(datasets) != 1 {
		t.Fatalf("unexpected datasets payload: %#v", gotBody["datasets"])
	}
	first := datasets[0].(map[string]any)
	if first["digest"] != "abc123" || first["source_type"] != "local" || first["source"] != "s3://datasets/x.npz" {
		t.Fatalf("unexpected dataset entry: %#v", first)
	}

	gotBody = map[string]any{}
	if err := c.LogParam(context.Background(), "run-1", "dataset_hash", "abc123"); err != nil {
		t.Fatalf("LogParam error: %v", err)
	}
	if gotPath != "/api/2.0/mlflow/runs/log-parameter" || gotBody["key"] != "dataset_hash" || gotBody["value"] != "abc123" {
		t.Fatalf("unexpected LogParam request: path=%s body=%#v", gotPath, gotBody)
	}
}

func TestModelVersionTagsAndGet(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	c := captureServer(t, http.StatusOK, map[string]any{
		"model_version": map[string]any{
			"name": "m", "version": "3", "current_stage": "Staging",
			"run_id": "run-1", "source": "runs:/run-1/model", "status": "READY",
		},
	}, &gotPath, &gotBody)

	if err := c.SetModelVersionTag(context.Background(), "m", "3", "code_version", "abc"); err != nil {
		t.Fatalf("SetModelVersionTag error: %v", err)
	}
	if gotPath != "/api/2.0/mlflow/model-versions/set-tag" || gotBody["name"] != "m" || gotBody["version"] != "3" {
		t.Fatalf("unexpected tag request: path=%s body=%#v", gotPath, gotBody)
	}

	if err := c.SetRegisteredModelTag(context.Background(), "m", "owner", "ml"); err != nil {
		t.Fatalf("SetRegisteredModelTag error: %v", err)
	}
	if gotPath != "/api/2.0/mlflow/registered-models/set-tag" {
		t.Fatalf("unexpected path: %s", gotPath)
	}

	mv, err := c.GetModelVersion(context.Background(), "m", "3")
	if err != nil {
		t.Fatalf("GetModelVersion error: %v", err)
	}
	if gotPath != "/api/2.0/mlflow/model-versions/get" {
		t.Fatalf("unexpected path: %s", gotPath)
	}
	if mv.Name != "m" || mv.Version != "3" || mv.Stage != "Staging" || mv.RunID != "run-1" {
		t.Fatalf("unexpected model version: %#v", mv)
	}
}

func TestLineageValidationAndAPIError(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	c := captureServer(t, http.StatusBadRequest, map[string]any{"error_code": "INVALID_PARAMETER_VALUE", "message": "bad request"}, &gotPath, &gotBody)

	if err := c.LogInputs(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "run_id") {
		t.Fatalf("expected run_id validation error, got %v", err)
	}
	err := c.LogParam(context.Background(), "run-1", "k", "v")
	if err == nil {
		t.Fatal("expected API error")
	}
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected APIError 400, got %#v", err)
	}
}
