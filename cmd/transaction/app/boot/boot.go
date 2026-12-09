// Package boot wires the transaction service, both as a microservice and inside the monolith.
package boot

import (
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/spf13/viper"
	"google.golang.org/grpc"
)

// ServiceName is the name of the transaction service (configuration keys, health checks).
const ServiceName = "TRANSACTION"

// Register registers the transaction gRPC services on s.
func Register(s *grpc.Server) {
	transactionpb.RegisterTransactionServiceServer(s, &service.Service{})
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	repositories.ReplaceGlobals(repositories.NewPostgresRepository(database.DB().Postgres().DB))
	repositories.ReplaceAssetGlobals(repositories.NewPostgresAssetRepository(database.DB().Postgres().DB))

	// Daily exchange rates (ECB through Frankfurter, free and keyless), cached in Postgres
	fx.ReplaceGlobals(fx.NewService(
		fx.NewPostgresRepository(database.DB().Postgres().DB),
		fx.NewFrankfurterProvider(viper.GetString("FX_BASE_URL"), time.Duration(viper.GetInt("FX_REQUEST_TIMEOUT_SECONDS"))*time.Second),
		fx.SourceFrankfurter,
	))
	repositories.ReplaceAccountGlobals(repositories.NewPostgresAccountRepository(database.DB().Postgres().DB))
	repositories.ReplaceImportGlobals(repositories.NewPostgresImportRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
