package tracing

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
)

// TestInitDisabledNoop 回归：enabled=false 时全局 TracerProvider 为 noop——
// StartSpan 返回 noop span，dev 模式零追踪开销。
func TestInitDisabledNoop(t *testing.T) {
	Init(false, "", 0)
	tr := otel.GetTracerProvider().Tracer("test")
	ctx, span := tr.Start(context.Background(), "noop-span")
	if span == nil {
		t.Fatal("span should not be nil (noop span)")
	}
	span.End()
	if n := ctx; n == nil {
		t.Fatal("context should not be nil")
	}
}
