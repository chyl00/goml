package logic

import (
	"errors"
	"testing"

	"base/internal/config"
)

func TestTrainingDefaults(t *testing.T) {
	if got := defaultTrainingImageFor(config.Config{}, ""); got != defaultTrainingImage {
		t.Fatalf("image fallback = %q", got)
	}
	cfg := &config.Config{}
	cfg.Training.Image = "custom:1"
	cfg.Training.ExperimentName = "exp-x"
	cfg.Training.TimeoutSeconds = 7200
	cfg.Training.DefaultBackoffLimit = 3
	if got := defaultTrainingImageFor(*cfg, ""); got != "custom:1" {
		t.Fatalf("image from cfg = %q", got)
	}
	if got := defaultTrainingImageFor(*cfg, "explicit:2"); got != "explicit:2" {
		t.Fatalf("image explicit = %q", got)
	}
	if got := defaultTrainingExperimentName(*cfg, ""); got != "exp-x" {
		t.Fatalf("experiment from cfg = %q", got)
	}
	timeout, err := resolveTrainingTimeout(*cfg, 0)
	if err != nil || timeout != 7200 {
		t.Fatalf("timeout default = %d err=%v", timeout, err)
	}
	if _, err := resolveTrainingTimeout(*cfg, maxTrainingTimeout+1); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
	if got := resolveTrainingBackoff(*cfg, 0); got != 3 {
		t.Fatalf("backoff from cfg = %d", got)
	}
	if got := resolveTrainingBackoff(*cfg, 5); got != 5 {
		t.Fatalf("backoff explicit = %d", got)
	}
}
