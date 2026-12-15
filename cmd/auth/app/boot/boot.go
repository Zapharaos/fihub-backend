// Package boot wires the auth service, both as a microservice and inside the monolith.
package boot

import (
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/settings"
	"google.golang.org/grpc"
)

// ServiceName is the name of the auth service (configuration keys, health checks).
const ServiceName = "AUTH"

// Register registers the auth gRPC services on s.
func Register(s *grpc.Server) {
	userClient := userpb.NewUserServiceClient(grpcutil.ConnectToClient("USER"))
	authpb.RegisterAuthServiceServer(s, service.NewAuthService(userClient))
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	repositories.ReplaceGlobals(repositories.NewPostgresRepository(database.DB().Postgres().DB))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(database.DB().Postgres().DB))
	settings.ReplaceGlobals(settings.NewPostgresRepository(database.DB().Postgres().DB))
	audit.ReplaceGlobals(audit.NewPostgresRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Redis().IsHealthy() && database.DB().Postgres().IsHealthy()
}
