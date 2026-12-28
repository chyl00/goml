package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/provider"
	"base/internal/types"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestOrderRoutesStrategies(t *testing.T) {
	routes := []provider.Route{
		{Provider: "p1", Weight: 100, Price: provider.Price{InputPerMillion: 10, OutputPerMillion: 10}},
		{Provider: "p2", Weight: 300, Price: provider.Price{InputPerMillion: 1, OutputPerMillion: 1}},
	}

	// weighted: 平滑加权轮询 1:3
	gw := New(config.GatewayConfig{RoutingStrategy: "weighted"}, nil)
	firsts := map[string]int{}
	for i := 0; i < 4; i++ {
		out := gw.orderRoutes(routes, nil, "m")
		firsts[out[0].Provider]++
	}
	if firsts["p1"] != 1 || firsts["p2"] != 3 {
		t.Fatalf("smooth weighted round robin want 1:3, got %+v", firsts)
	}

	// least_latency: 优先近期 EWMA 延迟更低的 provider
	gwLat := New(config.GatewayConfig{RoutingStrategy: "least_latency"}, nil)
	gwLat.stats.ObserveProvider("m", "p1", 200, true)
	gwLat.stats.ObserveProvider("m", "p2", 50, true)
	if out := gwLat.orderRoutes(routes, nil, "m"); out[0].Provider != "p2" {
		t.Fatalf("least_latency want p2 first, got %s", out[0].Provider)
	}

	// lowest_cost: 按输入+输出目录单价升序
	gwCost := New(config.GatewayConfig{RoutingStrategy: "lowest_cost"}, nil)
	if out := gwCost.orderRoutes(routes, nil, "m"); out[0].Provider != "p2" {
		t.Fatalf("lowest_cost want p2 first, got %s", out[0].Provider)
	}

	// 显式 X-Provider 覆盖策略
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Header.Set("X-Provider", "p1")
	if out := gwCost.orderRoutes(routes, req, "m"); out[0].Provider != "p1" {
		t.Fatalf("X-Provider override want p1 first, got %s", out[0].Provider)
	}
}

func TestPlaygroundCallUsesRouteStrategy(t *testing.T) {
	cheap := newMockProviderServer(t, provider.MockOptions{Content: "cheap", PromptTokens: 1, OutputTokens: 1})
	expensive := newMockProviderServer(t, provider.MockOptions{Content: "expensive", PromptTokens: 1, OutputTokens: 1})
	cfg := config.GatewayConfig{
		RoutingStrategy: "lowest_cost",
		Providers: []config.ProviderConfig{
			{Name: "expensive", Type: "openai_compatible", BaseURL: expensive.URL},
			{Name: "cheap", Type: "openai_compatible", BaseURL: cheap.URL},
		},
		Models: []config.ModelConfig{{
			Alias: "m",
			Bindings: []config.ModelProviderBinding{
				{Provider: "expensive", InputPricePerMillion: 20, OutputPricePerMillion: 20},
				{Provider: "cheap", InputPricePerMillion: 1, OutputPricePerMillion: 1},
			},
		}},
	}
	gw := New(cfg, newFakeGatewayStore())
	resp, err := gw.PlaygroundCall(context.Background(), types.PlaygroundReq{
		Model:    "m",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("playground call failed: %v", err)
	}
	if resp.Provider != "cheap" || resp.Content != "cheap" {
		t.Fatalf("PlaygroundCall should use lowest_cost route, got provider=%s content=%s", resp.Provider, resp.Content)
	}
}

func TestResolveTargetProject(t *testing.T) {
	ident := Identity{Project: "p1", APIKeyID: "k1"}
	cases := []struct {
		name      string
		ident     Identity
		requested string
		want      string
		ok        bool
	}{
		{"default", ident, "", "p1", true},
		{"same project", ident, "p1", "p1", true},
		{"cross without whitelist rejected", ident, "p2", "", false},
		{"cross with whitelist rejected when missing", Identity{Project: "p1", AllowedProjects: []string{"p1"}}, "p2", "", false},
		{"cross with explicit whitelist allowed", Identity{Project: "p1", AllowedProjects: []string{"p1", "p2"}}, "p2", "p2", true},
		{"default project blocked when whitelist excludes it", Identity{Project: "p1", AllowedProjects: []string{"p2"}}, "", "p1", false},
	}
	for _, tc := range cases {
		got, ok := resolveTargetProject(tc.ident, tc.requested)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: got (%q,%v), want (%q,%v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAPIKeyCacheInvalidationPubSub(t *testing.T) {
	mr := miniredis.RunT(t)
	cliA := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	cliB := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	gwA := New(config.GatewayConfig{}, nil)
	gwB := New(config.GatewayConfig{}, nil)
	gwA.SetQuotaRedis(cliA)
	gwB.SetQuotaRedis(cliB)
	defer func() {
		_ = cliA.Close()
		_ = cliB.Close()
	}()

	// 在 B 副本本地缓存写入一条记录（模拟已缓存的 API Key）
	gwB.keyCacheMu.Lock()
	gwB.keyCache["hash-x"] = keyCacheEntry{expires: time.Now().Add(time.Minute)}
	gwB.keyCacheMu.Unlock()

	// A 副本吊销/轮转触发失效并发布 Pub/Sub；B 副本应清理本地缓存（轮询等待订阅就绪）
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		gwA.InvalidateAPIKeyCache()
		gwB.keyCacheMu.RLock()
		_, still := gwB.keyCache["hash-x"]
		gwB.keyCacheMu.RUnlock()
		if !still {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("replica B API key cache was not invalidated via Redis Pub/Sub")
}
