package app

import (
	"context"

	"github.com/Zapharaos/fihub-backend/internal/telemetry"
	"go.uber.org/zap"
)

// shutdownTelemetry flushes the traces, set by InitTelemetry.
var shutdownTelemetry = func(context.Context) error { return nil }

// InitTelemetry enables OpenTelemetry tracing when OTEL_EXPORTER_OTLP_ENDPOINT is set (no-op otherwise).
// The traces are flushed by CleanResources.
func InitTelemetry(serviceName string) {
	shutdown, err := telemetry.Init(context.Background(), serviceName)
	if err != nil {
		zap.L().Warn("Failed to initialize OpenTelemetry tracing", zap.Error(err))
		return
	}
	shutdownTelemetry = shutdown
}
