package main

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/sync/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/sync/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/spf13/viper"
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

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup the encryption keyring: the workers decrypt the account credentials (refuses to start without key in production)
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// Setup gRPC microservice
	serviceName := "SYNC"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Security service: permission checks of the admin endpoints
	securityConn := grpcutil.ConnectToClient("SECURITY")
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(securitypb.NewPublicSecurityServiceClient(securityConn)))

	// Providers and synchronization engine
	registry := service.NewRegistry(providersConfig())
	engine := worker.New(registry, workerConfig())

	// Register gRPC service
	s := grpcutil.NewServer()
	syncpb.RegisterSyncServiceServer(s, &service.Service{Engine: engine})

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

	// Start the workers and the scheduler
	ctx, cancel := context.WithCancel(context.Background())
	wait := engine.Start(ctx)
	zap.L().Info("Started sync workers", zap.Int("workers", engine.Config.Workers),
		zap.Duration("interval", engine.Config.Interval))

	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	cancel()
	s.GracefulStop() // Stop server cleanly
	wait()
}

// providersConfig reads the configuration of the connectors
func providersConfig() service.ProvidersConfig {
	cfg := service.ProvidersConfig{
		BinanceBaseURL:   viper.GetString("BINANCE_BASE_URL"),
		EsploraBaseURL:   viper.GetString("ESPLORA_BASE_URL"),
		EtherscanBaseURL: viper.GetString("ETHERSCAN_BASE_URL"),
		EtherscanAPIKey:  viper.GetString("ETHERSCAN_API_KEY"),
	}
	if start := viper.GetString("BINANCE_HISTORY_START"); start != "" {
		parsed, err := time.Parse(time.DateOnly, start)
		if err != nil {
			zap.L().Fatal("BINANCE_HISTORY_START must be a YYYY-MM-DD date", zap.Error(err))
		}
		cfg.BinanceHistoryStart = parsed.UTC()
	}
	if cfg.EtherscanAPIKey == "" {
		zap.L().Warn("ETHERSCAN_API_KEY is empty: the ethereum provider is unavailable")
	}
	return cfg
}

// workerConfig reads the configuration of the workers and the scheduler (defaults when absent)
func workerConfig() worker.Config {
	return worker.Config{
		Workers:       viper.GetInt("SYNC_WORKERS"),
		PollInterval:  viper.GetDuration("SYNC_POLL_INTERVAL"),
		ScheduleEvery: viper.GetDuration("SYNC_SCHEDULER_PERIOD"),
		Interval:      viper.GetDuration("SYNC_INTERVAL"),
		RunTimeout:    viper.GetDuration("SYNC_RUN_TIMEOUT"),
		Overlap:       viper.GetDuration("SYNC_OVERLAP"),
	}
}

// setupPostgresRepositories initializes the Postgres repositories for the microservice.
func setupPostgresRepositories() {
	repositories.ReplaceGlobals(repositories.NewPostgres(database.DB().Postgres().DB))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(database.DB().Postgres().DB))
}

// serverHealthStatusIsHealthy indicates whether the server is healthy.
func serverHealthStatusIsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
