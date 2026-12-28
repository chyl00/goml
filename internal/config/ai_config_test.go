package config

import (
	"os"
	"testing"
)

func TestAIHelpersConfigDefaultsAndEnv(t *testing.T) {
	os.Setenv("AUTH_SECRET", "test-secret-for-ai-config")
	defer os.Unsetenv("AUTH_SECRET")
	os.Setenv("GATEWAY_API_KEYS", "sk-test-ai-config")
	defer os.Unsetenv("GATEWAY_API_KEYS")
	os.Setenv("DB_NAME", "compute")
	defer os.Unsetenv("DB_NAME")
	os.Setenv("AI_ASSIST_MODEL", "qwen-7b")
	defer os.Unsetenv("AI_ASSIST_MODEL")
	os.Setenv("AI_ALLOWED_MODELS", "qwen-7b, qwen2.5-0.5b-instruct")
	defer os.Unsetenv("AI_ALLOWED_MODELS")
	os.Setenv("AI_PER_USER_RPM", "15")
	defer os.Unsetenv("AI_PER_USER_RPM")
	os.Setenv("AI_PER_USER_CONCURRENCY", "3")
	defer os.Unsetenv("AI_PER_USER_CONCURRENCY")
	os.Setenv("AI_PER_USER_DAILY_TOKENS", "150000")
	defer os.Unsetenv("AI_PER_USER_DAILY_TOKENS")
	os.Setenv("AI_REQUEST_TIMEOUT_SECONDS", "75")
	defer os.Unsetenv("AI_REQUEST_TIMEOUT_SECONDS")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.AI.AssistModel != "qwen-7b" {
		t.Errorf("assistModel = %q", cfg.AI.AssistModel)
	}
	if len(cfg.AI.AllowedModels) != 2 || cfg.AI.AllowedModels[0] != "qwen-7b" || cfg.AI.AllowedModels[1] != "qwen2.5-0.5b-instruct" {
		t.Errorf("allowedModels = %#v", cfg.AI.AllowedModels)
	}
	if cfg.AI.PerUserRPM != 15 || cfg.AI.PerUserConcurrency != 3 || cfg.AI.PerUserDailyTokens != 150000 || cfg.AI.RequestTimeoutSeconds != 75 {
		t.Errorf("ai limits not bound: %#v", cfg.AI)
	}
}
