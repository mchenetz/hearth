package observability

import (
	"context"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

var (
	ReconcileTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "hearth_reconcile_total",
		Help: "Total reconciliations by controller and outcome.",
	}, []string{"controller", "result"})

	ReconcileLatency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "hearth_reconcile_duration_seconds",
		Help:    "Reconciliation latency by controller.",
		Buckets: prometheus.DefBuckets,
	}, []string{"controller"})
)

func init() {
	prometheus.MustRegister(ReconcileTotal, ReconcileLatency)
}

func ObserveReconcile(controller string, started time.Time, err error) {
	result := "success"
	if err != nil {
		result = "error"
	}
	ReconcileTotal.WithLabelValues(controller, result).Inc()
	ReconcileLatency.WithLabelValues(controller).Observe(time.Since(started).Seconds())
}

func SetupTracing(ctx context.Context, serviceName string) (func(context.Context) error, error) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceName(serviceName),
		)),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}
