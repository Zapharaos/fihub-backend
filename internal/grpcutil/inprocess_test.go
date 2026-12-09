package grpcutil

import (
	"context"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func TestDeploymentMode(t *testing.T) {
	t.Cleanup(func() { viper.Set("DEPLOYMENT_MODE", "") })

	viper.Set("DEPLOYMENT_MODE", "")
	assert.True(t, IsMonolith(), "monolith by default")

	viper.Set("DEPLOYMENT_MODE", "Microservices")
	assert.False(t, IsMonolith())
}

func TestInProcessConnection(t *testing.T) {
	viper.Set("DEPLOYMENT_MODE", DeploymentModeMonolith)
	t.Cleanup(func() {
		viper.Set("DEPLOYMENT_MODE", "")
		inProcessMu.Lock()
		inProcessListener = nil
		inProcessMu.Unlock()
	})

	// One server reporting the health of several services, reached in memory
	lis := NewInProcessListener()
	s := NewServer(MessageSizeServerOptions()...)
	RegisterHealthServers(s, time.Hour, map[string]func() bool{
		"USER":   func() bool { return true },
		"BROKER": func() bool { return false },
	})
	StartServer(s, lis, "MONOLITH")
	t.Cleanup(s.Stop)

	conn := ConnectToClient("USER")
	t.Cleanup(func() { _ = conn.Close() })

	resp, err := CheckClientHealth(conn, "USER")
	require.NoError(t, err)
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, resp.GetStatus())

	resp, err = CheckClientHealth(conn, "BROKER")
	require.NoError(t, err)
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_NOT_SERVING, resp.GetStatus())

	_, err = grpc_health_v1.NewHealthClient(conn).Check(context.Background(), &grpc_health_v1.HealthCheckRequest{Service: "UNKNOWN"})
	assert.Error(t, err)
}
