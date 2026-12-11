package telemetry

import (
	"context"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
)

func TestInitDisabledIsNoop(t *testing.T) {
	t.Setenv(EndpointEnv, "")
	viper.Set(EndpointEnv, "")
	before := otel.GetTracerProvider()

	shutdown, err := Init(context.Background(), "TEST")
	require.NoError(t, err)
	require.NotNil(t, shutdown)
	require.NoError(t, shutdown(context.Background()))
	require.Same(t, before, otel.GetTracerProvider())
}

func TestInitEnabledInstallsProvider(t *testing.T) {
	t.Setenv(EndpointEnv, "http://127.0.0.1:4317")
	before := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(before) })

	shutdown, err := Init(context.Background(), "TEST")
	require.NoError(t, err)
	require.NotSame(t, before, otel.GetTracerProvider())
	_ = shutdown(context.Background())
}
