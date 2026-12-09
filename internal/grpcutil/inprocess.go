package grpcutil

import (
	"context"
	"net"
	"strings"
	"sync"

	"github.com/spf13/viper"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
)

// DeploymentModeMonolith runs every gRPC service in a single process, connected through memory (default).
const DeploymentModeMonolith = "monolith"

// DeploymentModeMicroservices runs every gRPC service in its own process.
const DeploymentModeMicroservices = "microservices"

// inProcessBufferSize is the buffer size of the in-memory gRPC listener.
const inProcessBufferSize = 1 << 20

var (
	inProcessMu       sync.RWMutex
	inProcessListener *bufconn.Listener
)

// DeploymentMode returns the configured deployment mode (DEPLOYMENT_MODE), "monolith" by default.
// A microservice binary never serves in memory, so it always reaches the other services over the network.
func DeploymentMode() string {
	if strings.EqualFold(viper.GetString("DEPLOYMENT_MODE"), DeploymentModeMicroservices) {
		return DeploymentModeMicroservices
	}
	return DeploymentModeMonolith
}

// IsMonolith reports whether every service runs in the current process.
func IsMonolith() bool {
	return DeploymentMode() == DeploymentModeMonolith
}

// NewInProcessListener creates the in-memory listener shared by the monolith gRPC server and its clients.
func NewInProcessListener() net.Listener {
	inProcessMu.Lock()
	defer inProcessMu.Unlock()
	inProcessListener = bufconn.Listen(inProcessBufferSize)
	return inProcessListener
}

// inProcessDialOptions returns the options dialing the in-memory listener, or nil when there is none.
func inProcessDialOptions() []grpc.DialOption {
	inProcessMu.RLock()
	lis := inProcessListener
	inProcessMu.RUnlock()
	if lis == nil {
		return nil
	}
	return []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	})}
}
