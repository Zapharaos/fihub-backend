package service

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/health/app/clients"
	"github.com/Zapharaos/fihub-backend/gen/go/healthpb"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// downstream services monitored by the health service, with the health they report.
var downstream = map[string]func() bool{
	"USER":   func() bool { return true },
	"BROKER": func() bool { return false },
}

// result is the outcome of one CheckHealth call, compared between the two deployment modes.
type result struct {
	Status string
	Err    string
}

func callAll(t *testing.T, client healthpb.HealthServiceClient) map[string]result {
	t.Helper()
	out := map[string]result{}
	for _, name := range []string{"USER", "BROKER", "UNKNOWN"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		resp, err := client.CheckHealth(ctx, &healthpb.HealthRequest{ServiceName: name})
		cancel()
		r := result{Status: resp.GetStatus()}
		if err != nil {
			r.Err = err.Error()
		}
		out[name] = r
	}
	return out
}

// monolithResults wires the health service like cmd/fihub: one server and in-memory connections.
func monolithResults(t *testing.T) map[string]result {
	viper.Set("DEPLOYMENT_MODE", grpcutil.DeploymentModeMonolith)

	lis := grpcutil.NewInProcessListener()
	s := grpcutil.NewServer()
	grpcutil.RegisterHealthServers(s, time.Hour, downstream)
	clients.ReplaceGlobals(clients.NewClients())
	for name := range downstream {
		clients.C().Register(name, grpcutil.ConnectToClient(name))
	}
	healthpb.RegisterHealthServiceServer(s, &Service{})
	grpcutil.StartServer(s, lis, "MONOLITH")
	t.Cleanup(s.Stop)

	conn := grpcutil.ConnectToClient("HEALTH")
	t.Cleanup(func() { _ = conn.Close() })
	return callAll(t, healthpb.NewHealthServiceClient(conn))
}

// serveBufconn serves s on a fresh in-memory listener and returns a connection to it.
func serveBufconn(t *testing.T, s *grpc.Server) *grpc.ClientConn {
	lis := bufconn.Listen(1 << 20)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// microserviceResults wires the health service like cmd/health: its own server, reaching the monitored
// services (each in its own server) through separate connections.
func microserviceResults(t *testing.T) map[string]result {
	viper.Set("DEPLOYMENT_MODE", grpcutil.DeploymentModeMicroservices)

	clients.ReplaceGlobals(clients.NewClients())
	for name, healthy := range downstream {
		s := grpcutil.NewServer()
		grpcutil.RegisterHealthServer(s, time.Hour, name, healthy)
		clients.C().Register(name, serveBufconn(t, s))
	}
	s := grpcutil.NewServer()
	healthpb.RegisterHealthServiceServer(s, &Service{})
	return callAll(t, healthpb.NewHealthServiceClient(serveBufconn(t, s)))
}

// TestMonolithMicroserviceParity runs the same proto contract calls against the monolith wiring (in-memory
// listener) and the microservices wiring (one gRPC server per service) and asserts identical results.
func TestMonolithMicroserviceParity(t *testing.T) {
	prevClients := clients.C()
	t.Cleanup(func() {
		viper.Set("DEPLOYMENT_MODE", "")
		clients.ReplaceGlobals(prevClients)
	})

	monolith := monolithResults(t)
	micro := microserviceResults(t)

	require.Equal(t, "SERVING", monolith["USER"].Status)
	require.Equal(t, "NOT_SERVING", monolith["BROKER"].Status)
	require.NotEmpty(t, monolith["UNKNOWN"].Err)
	require.Equal(t, monolith, micro)
}
