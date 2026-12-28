package k8s

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTrainingHyperparametersJSON(t *testing.T) {
	config := "seed: 7\nepochs: 4\npaths:\n  model_dir: /opt/ml/model\ndataset:\n  classes: 10\n"
	got, err := trainingHyperparametersJSON(config)
	if err != nil {
		t.Fatalf("trainingHyperparametersJSON error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("output is not valid JSON: %v (%s)", err, got)
	}
	if parsed["seed"] != float64(7) || parsed["epochs"] != float64(4) {
		t.Fatalf("unexpected hyperparameters JSON: %#v", parsed)
	}
	paths, ok := parsed["paths"].(map[string]any)
	if !ok || paths["model_dir"] != "/opt/ml/model" {
		t.Fatalf("nested config was not converted: %#v", parsed["paths"])
	}

	if empty, err := trainingHyperparametersJSON("  "); err != nil || empty != "{}" {
		t.Fatalf("empty config should produce {}; got %q err=%v", empty, err)
	}
	if _, err := trainingHyperparametersJSON("seed: [unterminated"); err == nil {
		t.Fatal("expected invalid YAML to return an error")
	}
}

func TestTrainingConfigMapDataUsesValidKeys(t *testing.T) {
	data, err := trainingConfigMapData("seed: 1\nepochs: 2\n")
	if err != nil {
		t.Fatalf("trainingConfigMapData error: %v", err)
	}
	if len(data) != 2 {
		t.Fatalf("expected 2 configmap keys, got %#v", data)
	}
	for key, value := range data {
		if strings.Contains(key, "/") || strings.HasPrefix(key, "/") {
			t.Fatalf("invalid configmap key (k8s keys cannot contain /): %q", key)
		}
		if strings.TrimSpace(value) == "" {
			t.Fatalf("empty configmap value for key %q", key)
		}
	}
	if data[TrainingConfigFileName] == "" || data[TrainingHyperparametersFileName] == "" {
		t.Fatalf("missing expected filename keys: %#v", data)
	}
	if TrainingConfigPath != "/config/training.yaml" || TrainingHyperparametersPath != "/config/hyperparameters.json" {
		t.Fatalf("unexpected mounted paths: %q %q", TrainingConfigPath, TrainingHyperparametersPath)
	}
}

func TestDefaultInferenceHealthPath(t *testing.T) {
	cases := map[string]string{
		"":            "/health",
		"vllm":        "/health",
		"triton":      "/v2/health/ready",
		"mlp":         "/v2/health/ready",
		"pytorch_mlp": "/v2/health/ready",
	}
	for engine, want := range cases {
		if got := defaultInferenceHealthPath(engine); got != want {
			t.Fatalf("defaultInferenceHealthPath(%q) = %q, want %q", engine, got, want)
		}
	}
}
