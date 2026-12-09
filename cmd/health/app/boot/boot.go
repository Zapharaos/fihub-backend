// Package boot wires the health service, both as a microservice and inside the monolith.
package boot

import (
	"github.com/Zapharaos/fihub-backend/cmd/health/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/health/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/healthpb"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"google.golang.org/grpc"
)

// ServiceName is the name of the health service (configuration keys).
const ServiceName = "HEALTH"

// Register registers the health gRPC service on s and connects it to the services it monitors.
func Register(s *grpc.Server) {
	clients.ReplaceGlobals(clients.NewClients())
	for _, name := range []string{"USER", "AUTH", "SECURITY", "BROKER", "TRANSACTION", "SYNC", "PRICING", "PORTFOLIO"} {
		clients.C().Register(name, grpcutil.ConnectToClient(name))
	}
	healthpb.RegisterHealthServiceServer(s, &service.Service{})
}
