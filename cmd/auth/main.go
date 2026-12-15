package main

import (
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/boot"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("auth")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("auth")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup the GeoIP database (country of the sessions)
	geoip.Init()

	// Setup Email (go-at, provider selected by EMAIL_PROVIDER)
	mail.Init()

	// Setup Translations (messages.<lang>.yaml, used by the emails)
	if err := i18n.Init(); err != nil {
		zap.L().Fatal("Failed to initialize translation service", zap.Error(err))
	}

	// Setup the encryption keyring: TOTP secrets are stored encrypted (refuses to start without key in production)
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// Setup gRPC microservice
	serviceName := "AUTH"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Setup gRPC clients: the admin settings check their permission with the security service
	securityConn := grpcutil.ConnectToClient("SECURITY")
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(securitypb.NewPublicSecurityServiceClient(securityConn)))

	// Register gRPC service
	s := grpcutil.NewServer()
	boot.Register(s)

	// Setup Database
	app.InitRedis()
	if app.InitPostgres() {
		boot.SetupPostgresRepositories()
	}

	// Start databases health monitoring
	database.StartHealthMonitoring("Redis", 30*time.Second, database.DB().Redis(), func() {
		app.InitRedis()
	})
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
