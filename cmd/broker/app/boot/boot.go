// Package boot wires the broker service, both as a microservice and inside the monolith.
package boot

import (
	"github.com/Zapharaos/fihub-backend/cmd/broker/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/broker/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"google.golang.org/grpc"
)

// ServiceName is the name of the broker service (configuration keys, health checks).
const ServiceName = "BROKER"

// Register registers the broker gRPC services on s.
func Register(s *grpc.Server) {
	brokerpb.RegisterBrokerServiceServer(s, &service.Service{})
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	brokerRepository := repositories.NewPostgresRepository(database.DB().Postgres().DB)
	userBrokerRepository := repositories.NewUserPostgresRepository(database.DB().Postgres().DB)
	imageBrokerRepository := repositories.NewImagePostgresRepository(database.DB().Postgres().DB)
	repositories.ReplaceGlobals(repositories.NewRepository(brokerRepository, userBrokerRepository, imageBrokerRepository))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
