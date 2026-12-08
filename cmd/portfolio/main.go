package main

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("portfolio")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup gRPC microservice
	serviceName := "PORTFOLIO"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Snapshots recomputation engine
	engine := worker.New(worker.Config{
		PollEvery:  viper.GetDuration("PORTFOLIO_POLL_PERIOD"),
		BatchSize:  viper.GetInt("PORTFOLIO_BATCH_SIZE"),
		Lease:      viper.GetDuration("PORTFOLIO_CLAIM_LEASE"),
		RunTimeout: viper.GetDuration("PORTFOLIO_RUN_TIMEOUT"),
	})

	// Register gRPC service
	s := grpcutil.NewServer()
	portfoliopb.RegisterPortfolioServiceServer(s, &service.Service{Engine: engine})

	// Setup Database
	if app.InitPostgres() {
		setupPostgresRepositories()
	}

	// Start databases health monitoring
	database.StartHealthMonitoring("Postgres", 30*time.Second, database.DB().Postgres(), func() {
		if app.InitPostgres() {
			setupPostgresRepositories()
		}
	})

	// Register gRPC health service
	grpcutil.RegisterHealthServer(s, 30*time.Second, serviceName, serverHealthStatusIsHealthy)

	// Start gRPC server
	grpcutil.StartServer(s, lis, serviceName)

	// Start the recomputation worker
	ctx, cancel := context.WithCancel(context.Background())
	wait := engine.Start(ctx)
	zap.L().Info("Started portfolio worker", zap.Duration("poll_period", engine.Config.PollEvery))

	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	cancel()
	s.GracefulStop() // Stop server cleanly
	wait()
}

// setupPostgresRepositories initializes the Postgres repositories and the services using them.
func setupPostgresRepositories() {
	db := database.DB().Postgres().DB
	repositories.ReplaceGlobals(repositories.NewPostgres(db))
	fx.ReplaceGlobals(fx.NewService(
		fx.NewPostgresRepository(db),
		fx.NewFrankfurterProvider(viper.GetString("FX_BASE_URL"), time.Duration(viper.GetInt("FX_REQUEST_TIMEOUT_SECONDS"))*time.Second),
		fx.SourceFrankfurter,
	))
}

// serverHealthStatusIsHealthy indicates whether the server is healthy.
func serverHealthStatusIsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
