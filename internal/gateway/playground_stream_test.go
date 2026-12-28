package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"base/internal/config"
	"base/internal/provider"
	"base/internal/types"
)

func newStreamGateway(providers []config.ProviderConfig, bindings []config.ModelProviderBinding) *Gateway {
	cfg := config.GatewayConfig{
		APIKeys:                        "sk-test",
		TimeoutSeconds:                 5,
		QueueTimeoutMs:                 200,
		DefaultMaxConcurrency:          4,
		CircuitBreakerFailureThreshold: 2,
		CircuitBreakerOpenSeconds:      30,
		Providers:                      providers,
		Models: []config.ModelConfig{{
			Alias:    "chat-stream",
			Bindings: bindings,
		}},
	}
	return New(cfg, newFakeGatewayStore())
}

type parsedStreamEvent struct {
	event string
	data  map[string]any
}

func parseStreamEvents(body string) []parsedStreamEvent {
	var events []parsedStreamEvent
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var ev parsedStreamEvent
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event:"); ok {
				ev.event = strings.TrimSpace(v)
			}
			if v, ok := strings.CutPrefix(line, "data:"); ok {
				_ = json.Unmarshal([]byte(strings.TrimSpace(v)), &ev.data)
			}
		}
		if ev.event != "" {
			events = append(events, ev)
		}
	}
	return events
}

func TestPlaygroundStreamEmitsDeltaDoneAndUsage(t *testing.T) {
	mock := newMockProviderServer(t, provider.MockOptions{
		Content:      "你好，世界",
		StreamChunks: []string{"你好", "，", "世界"},
		PromptTokens: 8,
		OutputTokens: 3,
		Model:        "chat-stream",
	})
	gw := newStreamGateway(
		[]config.ProviderConfig{{Name: "p1", Type: "openai_compatible", BaseURL: mock.URL}},
		[]config.ModelProviderBinding{{Provider: "p1", UpstreamModel: "upstream-chat"}},
	)
	rec := httptest.NewRecorder()
	err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{
		Model:    "chat-stream",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}, rec)
	if err != nil {
		t.Fatalf("PlaygroundStream error: %v", err)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected SSE content-type, got %q", ct)
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("expected X-Accel-Buffering=no, got %q", rec.Header().Get("X-Accel-Buffering"))
	}
	events := parseStreamEvents(rec.Body.String())
	if len(events) != 4 {
		t.Fatalf("expected 3 delta + 1 done events, got %d: %s", len(events), rec.Body.String())
	}
	var assembled strings.Builder
	for _, ev := range events[:3] {
		if ev.event != "delta" {
			t.Fatalf("expected delta event, got %q", ev.event)
		}
		assembled.WriteString(ev.data["content"].(string))
	}
	if assembled.String() != "你好，世界" {
		t.Fatalf("assembled content = %q", assembled.String())
	}
	done := events[3]
	if done.event != "done" {
		t.Fatalf("expected done event, got %q", done.event)
	}
	if done.data["content"] != "你好，世界" || done.data["provider"] != "p1" || done.data["model"] != "chat-stream" {
		t.Fatalf("unexpected done payload: %#v", done.data)
	}
	if done.data["promptTokens"].(float64) != 8 || done.data["completionTokens"].(float64) != 3 {
		t.Fatalf("unexpected usage: %#v", done.data)
	}
	if _, ok := done.data["ttftMs"]; !ok {
		t.Fatalf("expected ttftMs in done payload: %#v", done.data)
	}
}

func TestPlaygroundStreamFallsBackBeforeFirstByte(t *testing.T) {
	var p1Hits atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p1Hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"p1 down"}}`))
	}))
	defer failSrv.Close()
	okSrv := newMockProviderServer(t, provider.MockOptions{
		Content:      "fallback-ok",
		StreamChunks: []string{"fallback-", "ok"},
		PromptTokens: 4,
		OutputTokens: 2,
	})
	gw := newStreamGateway(
		[]config.ProviderConfig{
			{Name: "p1", Type: "openai_compatible", BaseURL: failSrv.URL},
			{Name: "p2", Type: "openai_compatible", BaseURL: okSrv.URL},
		},
		[]config.ModelProviderBinding{
			{Provider: "p1", UpstreamModel: "m1"},
			{Provider: "p2", UpstreamModel: "m2"},
		},
	)
	rec := httptest.NewRecorder()
	err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{
		Model:    "chat-stream",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}, rec)
	if err != nil {
		t.Fatalf("expected fallback success, got %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Provider") != "p2" {
		t.Fatalf("expected X-Provider p2, got %q", rec.Header().Get("X-Provider"))
	}
	events := parseStreamEvents(rec.Body.String())
	if len(events) < 2 || events[len(events)-1].event != "done" {
		t.Fatalf("expected done event after fallback, got %s", rec.Body.String())
	}
	if events[len(events)-1].data["provider"] != "p2" {
		t.Fatalf("expected provider p2 in done event, got %#v", events[len(events)-1].data)
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("expected p1 called once, got %d", p1Hits.Load())
	}
}

func TestPlaygroundStreamRejectsNonRetryableUpstreamBeforeHeaders(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid temperature"}}`))
	}))
	defer badSrv.Close()
	gw := newStreamGateway(
		[]config.ProviderConfig{{Name: "p1", Type: "openai_compatible", BaseURL: badSrv.URL}},
		[]config.ModelProviderBinding{{Provider: "p1", UpstreamModel: "m1"}},
	)
	rec := httptest.NewRecorder()
	err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{
		Model:    "chat-stream",
		Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}, rec)
	if err == nil || !strings.Contains(err.Error(), "upstream rejected the request (400)") || !strings.Contains(err.Error(), "invalid temperature") {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("no SSE body should be written before headers, got %q", rec.Body.String())
	}
}

func TestPlaygroundStreamValidationAndUnknownModel(t *testing.T) {
	gw := newStreamGateway(nil, nil)
	if err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{}, httptest.NewRecorder()); err == nil || !strings.Contains(err.Error(), "model is required") {
		t.Fatalf("expected model required error, got %v", err)
	}
	if err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{Model: "chat-stream"}, httptest.NewRecorder()); err == nil || !strings.Contains(err.Error(), "messages is required") {
		t.Fatalf("expected messages required error, got %v", err)
	}
	if err := gw.PlaygroundStream(context.Background(), types.PlaygroundReq{
		Model: "missing", Messages: []types.ChatMessage{{Role: "user", Content: "hi"}},
	}, httptest.NewRecorder()); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected model not found error, got %v", err)
	}
}
