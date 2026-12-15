// Package boot wires the user service, both as a microservice and inside the monolith.
package boot

import (
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/alerts"
	"github.com/Zapharaos/fihub-backend/cmd/user/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/user/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/settings"
	"google.golang.org/grpc"
)

// ServiceName is the name of the user service (configuration keys, health checks).
const ServiceName = "USER"

// Register registers the user and notification gRPC services on s.
func Register(s *grpc.Server) {
	userpb.RegisterUserServiceServer(s, &service.Service{})
	notificationpb.RegisterNotificationServiceServer(s, &service.NotificationService{})
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	repositories.ReplaceGlobals(repositories.NewPostgresRepository(database.DB().Postgres().DB))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(database.DB().Postgres().DB))
	service.RecapRepository, _ = alerts.NewPostgres(database.DB().Postgres().DB).(alerts.RecapRepository)
	settings.ReplaceGlobals(settings.NewPostgresRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
