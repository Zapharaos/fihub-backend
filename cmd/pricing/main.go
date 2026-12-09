package main

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("pricing")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	// Setup gRPC microservice
	serviceName := "PRICING"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Price refresh engine
	engine := worker.New(workerConfig())
	if logos, ok := priceProviders()[models.PriceSourceCoinGecko].(pricing.LogoProvider); ok {
		engine.Logos = logos
	}

	// Register gRPC service
	s := grpcutil.NewServer()
	pricingpb.RegisterPricingServiceServer(s, &service.Service{Engine: engine})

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

	// Start the price refresh worker
	ctx, cancel := context.WithCancel(context.Background())
	wait := engine.Start(ctx)
	zap.L().Info("Started pricing worker", zap.Int("refresh_hour", engine.Config.RefreshHour))

	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	cancel()
	s.GracefulStop() // Stop server cleanly
	wait()
}

var (
	providersOnce sync.Once
	providersMap  map[models.PriceSource]pricing.PriceProvider
)

// priceProviders returns the price providers, built once (they hold the rate limiters)
func priceProviders() map[models.PriceSource]pricing.PriceProvider {
	providersOnce.Do(func() { providersMap = providers() })
	return providersMap
}

// providers builds the price providers from the configuration
func providers() map[models.PriceSource]pricing.PriceProvider {
	timeout := viper.GetDuration("PRICING_REQUEST_TIMEOUT")
	apiKey := viper.GetString("PRICING_COINGECKO_API_KEY")
	if apiKey == "" {
		zap.L().Warn("PRICING_COINGECKO_API_KEY is empty: CoinGecko is used without key (lower rate limit)")
	}
	return map[models.PriceSource]pricing.PriceProvider{
		models.PriceSourceYahoo: pricing.NewYahooProvider(viper.GetString("PRICING_YAHOO_BASE_URL"), timeout,
			viper.GetDuration("PRICING_YAHOO_MIN_INTERVAL")),
		models.PriceSourceCoinGecko: pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{
			BaseURL:     viper.GetString("PRICING_COINGECKO_BASE_URL"),
			APIKey:      apiKey,
			Timeout:     timeout,
			MinInterval: viper.GetDuration("PRICING_COINGECKO_MIN_INTERVAL"),
			HistoryDays: viper.GetInt("PRICING_COINGECKO_HISTORY_DAYS"),
		}),
	}
}

// workerConfig reads the configuration of the worker (defaults when absent)
func workerConfig() worker.Config {
	hour := -1
	if viper.IsSet("PRICING_REFRESH_HOUR") {
		hour = viper.GetInt("PRICING_REFRESH_HOUR")
	}
	return worker.Config{
		RefreshHour:         hour,
		CheckEvery:          viper.GetDuration("PRICING_SCHEDULER_PERIOD"),
		RunTimeout:          viper.GetDuration("PRICING_RUN_TIMEOUT"),
		OnDemandHistoryDays: viper.GetInt("PRICING_ON_DEMAND_HISTORY_DAYS"),
		PendingEvery:        viper.GetDuration("PRICING_PENDING_PERIOD"),
		PendingBatch:        viper.GetInt("PRICING_PENDING_BATCH"),
		PendingLease:        viper.GetDuration("PRICING_PENDING_LEASE"),
		StartupDelay:        startupDelay(),
	}
}

// setupPostgresRepositories initializes the Postgres repositories and the services using them.
func setupPostgresRepositories() {
	db := database.DB().Postgres().DB
	repositories.ReplaceGlobals(repositories.NewPostgres(db))
	priceRepository := pricing.NewPostgresRepository(db)
	pricing.ReplaceRepositoryGlobals(priceRepository)
	pricing.ReplaceGlobals(pricing.NewService(priceRepository, priceProviders()))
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

// startupDelay returns PRICING_STARTUP_DELAY (-1: default when unset)
func startupDelay() time.Duration {
	if viper.IsSet("PRICING_STARTUP_DELAY") {
		return viper.GetDuration("PRICING_STARTUP_DELAY")
	}
	return -1
}
