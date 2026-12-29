// Package tracing 初始化 OpenTelemetry 全局 TracerProvider（分布式追踪）。
// 导出通道：OTLP gRPC（OTEL_EXPORTER_OTLP_ENDPOINT）或 stdout（本地调试），
// 未配置时 noop——零开销，dev 模式不受影响。
package tracing

import (
	"context"
	"fmt"
	"log"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// Init 初始化全局 TracerProvider：
//   - enabled=false → noop
//   - exporter=stdout → stdout exporter（本地调试）
//   - OTEL_EXPORTER_OTLP_ENDPOINT 环境变量存在 → OTLP gRPC exporter
//   - 其他情况 → noop
func Init(enabled bool, exporter string, sampleRatio float64) {
	// W3C TraceContext/Baggage 传播器与 provider 是否启用无关：即使关闭导出，
	// 入站解析与出站注入仍保持标准 traceparent 语义，供日志与跨进程透传使用。
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	if !enabled {
		otel.SetTracerProvider(noop.NewTracerProvider())
		return
	}
	if exporter == "stdout" {
		exp, err := stdouttrace.New()
		if err != nil {
			log.Printf("tracing: stdout exporter init failed: %v", err)
			otel.SetTracerProvider(noop.NewTracerProvider())
			return
		}
		otel.SetTracerProvider(newProvider(exp, sampleRatio))
		return
	}
	if endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"); endpoint != "" {
		opts := []otlptracegrpc.Option{}
		if os.Getenv("OTEL_EXPORTER_OTLP_INSECURE") == "true" {
			opts = append(opts, otlptracegrpc.WithInsecure())
		}
		exp, err := otlptracegrpc.New(context.Background(), opts...)
		if err != nil {
			log.Printf("tracing: otlp exporter init failed: %v", err)
			otel.SetTracerProvider(noop.NewTracerProvider())
			return
		}
		otel.SetTracerProvider(newProvider(exp, sampleRatio))
		return
	}
	otel.SetTracerProvider(noop.NewTracerProvider())
}

func newProvider(exp sdktrace.SpanExporter, sampleRatio float64) *sdktrace.TracerProvider {
	ratio := sampleRatio
	if ratio <= 0 || ratio > 1 {
		ratio = 1
	}
	return sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
		sdktrace.WithBatcher(exp),
	)
}

// TraceparentFromContext 若当前 ctx 含有效 OTel SpanContext，则格式化为 W3C traceparent
// （trace id 与 span id 均取当前 span）；否则返回空串，由调用方决定兜底生成策略。
func TraceparentFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return fmt.Sprintf("00-%s-%s-%02x", sc.TraceID().String(), sc.SpanID().String(), byte(sc.TraceFlags()))
}
