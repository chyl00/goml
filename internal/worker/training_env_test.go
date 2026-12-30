package worker

import (
	"testing"

	"base/internal/config"
	"base/internal/k8s"
	"base/internal/model"
)

func TestTrainingPodEnvInjectsSageMakerAndVertexCompatibility(t *testing.T) {
	cfg := &config.Config{
		MLflow: config.MLflowConfig{PodTrackingURI: "http://mlflow:5000"},
		Minio:  config.MinioConfig{PodEndpoint: "http://minio:9000", AccessKey: "k", SecretKey: "s"},
		Training: config.TrainingConfig{
			CheckpointInterval: 2,
			ModelDir:           "/opt/ml/model",
			DatasetDir:         "/opt/ml/input/data/train",
			ValidationDir:      "/opt/ml/input/data/validation",
			OutputDir:          "/opt/ml/output/data",
			CheckpointDir:      "/opt/ml/checkpoints",
			StorageURI:         "s3://ml-platform-artifacts",
			ModelBucket:        "models",
		},
	}
	job := &model.TrainingJob{
		ExperimentName: "exp", MLflowExperimentID: "1", MLflowRunID: "run-1",
		Resume: true, Spot: true, CheckpointS3URI: "s3://checkpoints/ckpt/latest.pt", ModelName: "mlp",
		DatasetID: "ds-1", DatasetVersion: "v2", DatasetBucket: "datasets",
		DatasetObjectKey: "projects/p1/datasets/ds-1/v2/data.jsonl", DatasetSHA256: "abc123",
	}
	env := trainingPodEnv(cfg, job)
	want := map[string]string{
		"MLFLOW_EXPERIMENT_NAME": "exp",
		"MLFLOW_RUN_ID":          "run-1",
		"RESUME":                 "true",
		"SPOT":                   "true",
		"MODEL_NAME":             "mlp",
		"REGISTER_MODEL":         "true",
		"MODEL_BUCKET":           "models",
		"SM_MODEL_DIR":           "/opt/ml/model",
		"SM_CHANNEL_TRAIN":       "/opt/ml/input/data/train",
		"SM_CHANNEL_VALIDATION":  "/opt/ml/input/data/validation",
		"SM_OUTPUT_DATA_DIR":     "/opt/ml/output/data",
		"SM_HYPERPARAMETERS":     k8s.TrainingHyperparametersPath,
		"AIP_MODEL_DIR":          "/opt/ml/model",
		"AIP_DATASET_TRAIN":      "/opt/ml/input/data/train",
		"AIP_CHECKPOINT_DIR":     "/opt/ml/checkpoints",
		"AIP_OUTPUT_DIR":         "/opt/ml/output/data",
		"AIP_STORAGE_URI":        "s3://ml-platform-artifacts",
		"DATASET_ID":             "ds-1",
		"DATASET_VERSION":        "v2",
		"DATASET_BUCKET":         "datasets",
		"DATASET_KEY":            "projects/p1/datasets/ds-1/v2/data.jsonl",
		"DATASET_SHA256":         "abc123",
		"DATASET_S3_URI":         "s3://datasets/projects/p1/datasets/ds-1/v2/data.jsonl",
	}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("env[%s] = %q, want %q", k, env[k], v)
		}
	}
	if env["SM_HYPERPARAMETERS"] != "/config/hyperparameters.json" {
		t.Fatalf("unexpected hyperparameters path: %q", env["SM_HYPERPARAMETERS"])
	}

	cfg.Training.StorageURI = ""
	env = trainingPodEnv(cfg, job)
	if _, exists := env["AIP_STORAGE_URI"]; exists {
		t.Fatalf("AIP_STORAGE_URI should be omitted when storageUri empty")
	}
}
