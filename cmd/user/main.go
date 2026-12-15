package main

import (
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/user/app/boot"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("user")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("user")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup the encryption keyring: notification channel urls and the email api key are encrypted
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// Emails (notification channels)
	mail.Init()

	// Setup gRPC microservice
	serviceName := "USER"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Setup gRPC clients
	securityConn := grpcutil.ConnectToClient("SECURITY")
	publicSecurityClient := securitypb.NewPublicSecurityServiceClient(securityConn)
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(publicSecurityClient))

	// Register gRPC service
	// Larger messages: profile pictures (5 MB max) are sent through gRPC
	s := grpcutil.NewServer(grpc.MaxRecvMsgSize(grpcutil.MaxMessageSize))
	boot.Register(s)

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
	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	s.GracefulStop() // Stop server cleanly
}
