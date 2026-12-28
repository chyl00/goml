package semcache

import (
	"context"
	"testing"
	"time"
)

func TestCachePartitionIsolation(t *testing.T) {
	ctx := context.Background()
	c := NewSemanticCache(nil, time.Minute)
	payload := map[string]any{
		"messages":    []any{map[string]any{"role": "user", "content": "secret prompt"}},
		"temperature": float64(0),
	}
	c.Set(ctx, "proj-a|key-1", "qwen-7b", payload, []byte(`{"answer":"tenant-a"}`))

	if body, ok := c.Get(ctx, "proj-a|key-1", "qwen-7b", payload); !ok || string(body) != `{"answer":"tenant-a"}` {
		t.Fatalf("same tenant/key should hit cache, got ok=%v body=%s", ok, body)
	}
	if _, ok := c.Get(ctx, "proj-b|key-2", "qwen-7b", payload); ok {
		t.Fatal("different tenant/key must not hit tenant-a cache")
	}
	if _, ok := c.Get(ctx, "proj-a|key-2", "qwen-7b", payload); ok {
		t.Fatal("different API key in same project must not hit tenant-a cache")
	}
	if _, ok := c.Get(ctx, "", "qwen-7b", payload); ok {
		t.Fatal("empty partition must fail closed")
	}
	c.Set(ctx, "", "qwen-7b", payload, []byte(`{"answer":"leak"}`))
	if _, ok := c.Get(ctx, "", "qwen-7b", payload); ok {
		t.Fatal("empty partition must not be writable/readable")
	}
}

func TestCacheOnlyStoresDeterministicExplicitTemperatureZero(t *testing.T) {
	ctx := context.Background()
	c := NewSemanticCache(nil, time.Minute)
	base := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}

	c.Set(ctx, "p|k", "m", base, []byte(`{"v":1}`))
	if _, ok := c.Get(ctx, "p|k", "m", base); ok {
		t.Fatal("missing temperature should not be cached")
	}
	nonZero := map[string]any{"messages": base["messages"], "temperature": float64(0.7)}
	c.Set(ctx, "p|k", "m", nonZero, []byte(`{"v":2}`))
	if _, ok := c.Get(ctx, "p|k", "m", nonZero); ok {
		t.Fatal("temperature>0 should not be cached")
	}
}

func TestCacheKeyIncludesSamplingAndModelFields(t *testing.T) {
	p1 := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{map[string]any{"type": "function"}},
		"seed":     float64(42),
	}
	p2 := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{map[string]any{"type": "function"}},
		"seed":     float64(43),
	}
	if semanticCacheKey("p|k", "m", p1) == semanticCacheKey("p|k", "m", p2) {
		t.Fatal("different seed must produce different cache keys")
	}
	if semanticCacheKey("p|k", "m", p1) == semanticCacheKey("p|k", "m2", p1) {
		t.Fatal("different model must produce different cache keys")
	}
	if semanticCacheKey("p|k", "m", p1) == semanticCacheKey("p|k2", "m", p1) {
		t.Fatal("different partition must produce different cache keys")
	}
}
