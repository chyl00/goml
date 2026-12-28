package provider

import (
	"testing"

	"base/internal/config"
)

func TestRegistryModelMetadata(t *testing.T) {
	reg := NewRegistry(config.GatewayConfig{
		Providers: []config.ProviderConfig{{Name: "local-vllm", Type: "openai_compatible", BaseURL: "http://vllm:8000"}},
		Models: []config.ModelConfig{
			{
				Alias: "qwen-7b", Description: "local qwen", ModelType: "chat",
				Capabilities:  []string{"chat", "completion"},
				ContextWindow: 4096, MaxOutput: 2048, RateLimitRPM: 60,
				Version: "qwen2-7b-instruct", DocsURL: "https://example.invalid/qwen",
				Bindings: []config.ModelProviderBinding{{Provider: "local-vllm", UpstreamModel: "qwen-7b"}},
			},
			{
				Alias: "embed-small", Capabilities: []string{"embedding"}, ContextWindow: 8192,
				Bindings: []config.ModelProviderBinding{{Provider: "local-vllm"}},
			},
		},
	})
	infos := reg.ModelInfos()
	if len(infos) != 2 {
		t.Fatalf("want 2 models, got %d", len(infos))
	}
	q := infos[0]
	if q.MaxOutput != 2048 || q.RateLimitRPM != 60 || q.Version != "qwen2-7b-instruct" || q.DocsURL == "" || q.ModelType != "chat" {
		t.Fatalf("qwen metadata not propagated: %+v", q)
	}
	if reg.ModelRateLimitRPM("qwen-7b") != 60 {
		t.Fatalf("ModelRateLimitRPM(qwen-7b)=%d, want 60", reg.ModelRateLimitRPM("qwen-7b"))
	}
	if reg.ModelRateLimitRPM("embed-small") != 0 || reg.ModelRateLimitRPM("missing") != 0 {
		t.Fatalf("unconfigured models should have 0 RPM limit")
	}
	if infos[1].ModelType != "embedding" {
		t.Fatalf("embedding type should be inferred, got %q", infos[1].ModelType)
	}
}
