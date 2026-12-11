package main

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/boot"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("transaction")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("transaction")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup the encryption keyring of the account credentials (refuses to start without key in production)
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// Setup the emails of the bank consent reminders (best effort translations)
	mail.Init()
	if err := i18n.Init(); err != nil {
		zap.L().Warn("Load translations", zap.Error(err))
	}

	// Setup gRPC microservice
	serviceName := "TRANSACTION"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Setup gRPC clients
	securityConn := grpcutil.ConnectToClient("SECURITY")
	publicSecurityClient := securitypb.NewPublicSecurityServiceClient(securityConn)
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(publicSecurityClient))

	// Register gRPC service
	s := grpcutil.NewServer(grpcutil.MessageSizeServerOptions()...)
	startBank := boot.Register(s)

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

	// Start the bank scheduler (synchronization, consent expiry reminders)
	ctx, cancel := context.WithCancel(context.Background())
	wait := startBank(ctx)

	<-grpcutil.WaitForShutdown()
	cancel()
	wait()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	s.GracefulStop() // Stop server cleanly
}
