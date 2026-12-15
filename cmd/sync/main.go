package main

import (
	"context"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/boot"

	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("sync")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("sync")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup the encryption keyring: the workers decrypt the account credentials (refuses to start without key in production)
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// Emails (notification channels)
	mail.Init()

	// Setup gRPC microservice
	serviceName := boot.ServiceName
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Security service: permission checks of the admin endpoints
	securityConn := grpcutil.ConnectToClient("SECURITY")
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(securitypb.NewPublicSecurityServiceClient(securityConn)))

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

	// Start the workers and the scheduler
	ctx, cancel := context.WithCancel(context.Background())
	wait := startWorker(ctx)

	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	cancel()
	s.GracefulStop() // Stop server cleanly
	wait()
}
