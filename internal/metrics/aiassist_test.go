package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestAIAssistMetricsExposed(t *testing.T) {
	model := "metrics-test-qwen-7b"
	ObserveAIAssistRequest("chat", model, "ok", 0.25, 12, 8)
	ObserveAIAssistRequest("chat", model, "unavailable", 0.1, 0, 0)
	IncAIAssistInflight(model)
	DecAIAssistInflight(model)
	IncAIAssistRejected("rate_limit")
	IncAIAssistDegradation("websearch_failed")
	ObserveAIAssistWebSearch("ok", 0.1)

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	byName := map[string]*dto.MetricFamily{}
	for _, mf := range families {
		byName[mf.GetName()] = mf
	}
	for _, name := range []string{
		"ai_assist_requests_total",
		"ai_assist_request_duration_seconds",
		"ai_assist_tokens_total",
		"ai_assist_inflight_requests",
		"ai_assist_rejected_total",
		"ai_assist_degradations_total",
		"ai_assist_web_search_duration_seconds",
	} {
		if _, ok := byName[name]; !ok {
			t.Errorf("metric %s not registered/exposed", name)
		}
	}

	labelsOf := func(m *dto.Metric) map[string]string {
		out := map[string]string{}
		for _, lp := range m.GetLabel() {
			out[lp.GetName()] = lp.GetValue()
		}
		return out
	}
	findMetric := func(family string, want map[string]string) *dto.Metric {
		mf, ok := byName[family]
		if !ok {
			t.Fatalf("family %s missing", family)
		}
		for _, m := range mf.GetMetric() {
			got := labelsOf(m)
			match := true
			for k, v := range want {
				if got[k] != v {
					match = false
					break
				}
			}
			if match {
				return m
			}
		}
		t.Fatalf("metric %s with labels %v not found", family, want)
		return nil
	}

	okReq := findMetric("ai_assist_requests_total", map[string]string{"action": "chat", "model": model, "status": "ok"})
	if okReq.GetCounter().GetValue() < 1 {
		t.Errorf("ai_assist_requests_total ok counter = %v", okReq.GetCounter().GetValue())
	}
	tokens := findMetric("ai_assist_tokens_total", map[string]string{"model": model, "type": "prompt"})
	if tokens.GetCounter().GetValue() < 12 {
		t.Errorf("ai_assist_tokens_total prompt = %v", tokens.GetCounter().GetValue())
	}
	inflight := findMetric("ai_assist_inflight_requests", map[string]string{"model": model})
	if inflight.GetGauge().GetValue() != 0 {
		t.Errorf("ai_assist_inflight_requests should return to 0, got %v", inflight.GetGauge().GetValue())
	}
	rejected := findMetric("ai_assist_rejected_total", map[string]string{"reason": "rate_limit"})
	if rejected.GetCounter().GetValue() < 1 {
		t.Errorf("ai_assist_rejected_total rate_limit = %v", rejected.GetCounter().GetValue())
	}
	degraded := findMetric("ai_assist_degradations_total", map[string]string{"reason": "websearch_failed"})
	if degraded.GetCounter().GetValue() < 1 {
		t.Errorf("ai_assist_degradations_total websearch_failed = %v", degraded.GetCounter().GetValue())
	}
	search := findMetric("ai_assist_web_search_duration_seconds", map[string]string{"result": "ok"})
	if search.GetHistogram().GetSampleCount() < 1 {
		t.Errorf("ai_assist_web_search_duration_seconds count = %v", search.GetHistogram().GetSampleCount())
	}
}
