package main

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/boot"

	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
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
	app.InitTelemetry("portfolio")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup gRPC microservice
	serviceName := boot.ServiceName
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Register gRPC service
	s := grpcutil.NewServer()
	startWorker := boot.Register(s)

	// Setup Database
	if app.InitPostgres() {
		boot.SetupPostgresRepositories()
	}

	// Start databases health monitoring
	database.StartHealthMonitoring("Postgres", 30*time.Second, database.DB().Postgres(), func() {
		if app.InitPostgres() {
			boot.SetupPostgresRepositories()
		}
	})

	// Register gRPC health service
	grpcutil.RegisterHealthServer(s, 30*time.Second, serviceName, boot.IsHealthy)

	// Start gRPC server
	grpcutil.StartServer(s, lis, serviceName)

	// Start the recomputation worker
	ctx, cancel := context.WithCancel(context.Background())
	wait := startWorker(ctx)

	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	cancel()
	s.GracefulStop() // Stop server cleanly
	wait()
}
