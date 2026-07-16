package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
)

// Setup initialises the OpenTelemetry tracer and returns a shutdown function.
// Call shutdown on graceful shutdown to flush any pending spans before the process exits.
func Setup(ctx context.Context, serviceName, endpoint string) (func(context.Context) error, error) {
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpoint(endpoint),
		// WithInsecure disables TLS — fine for local Jaeger, use TLS in production.
		otlptracehttp.WithInsecure(),
	)
	if err != nil {
		return nil, fmt.Errorf("create otlp exporter: %w", err)
	}

	// Resource describes this service — name appears in Jaeger UI to identify the source.
	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(serviceName),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("create otel resource: %w", err)
	}

	tp := sdktrace.NewTracerProvider(
		// WithBatcher buffers spans and sends them in batches — more efficient than one by one.
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)

	// SetTracerProvider registers tp as the global tracer provider.
	// otelgin and any otel.Tracer() calls will use this automatically.
	otel.SetTracerProvider(tp)

	return tp.Shutdown, nil
}
