// Package telemetry sets up OpenTelemetry tracing. Tracing is opt-in: nothing is exported (the global
// tracer provider stays a no-op) unless OTEL_EXPORTER_OTLP_ENDPOINT is set.
package telemetry

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.uber.org/zap"
)

// EndpointEnv is the standard OTLP endpoint variable (no FIHUB_ prefix) enabling the exporter.
const EndpointEnv = "OTEL_EXPORTER_OTLP_ENDPOINT"

// Endpoint returns the configured OTLP endpoint, empty when tracing is disabled.
func Endpoint() string {
	if v := strings.TrimSpace(os.Getenv(EndpointEnv)); v != "" {
		return v
	}
	return strings.TrimSpace(viper.GetString(EndpointEnv))
}

// Init installs the OTLP trace exporter as the global tracer provider when an endpoint is configured.
// It returns a shutdown function flushing pending spans; it is a no-op when tracing is disabled.
func Init(ctx context.Context, serviceName string) (func(context.Context) error, error) {
	noop := func(context.Context) error { return nil }
	if Endpoint() == "" {
		return noop, nil
	}

	// The exporter reads OTEL_EXPORTER_OTLP_* variables itself; mirror the config value when it only lives there
	if os.Getenv(EndpointEnv) == "" {
		if err := os.Setenv(EndpointEnv, Endpoint()); err != nil {
			return noop, err
		}
	}
	exporter, err := otlptracegrpc.New(ctx)
	if err != nil {
		return noop, err
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(semconv.ServiceName("fihub-"+strings.ToLower(serviceName))))
	if err != nil {
		return noop, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	zap.L().Info("OpenTelemetry tracing enabled", zap.String("service", serviceName))

	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return tp.Shutdown(ctx)
	}, nil
}
