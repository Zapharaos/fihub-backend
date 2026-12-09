// Package boot wires the pricing service, both as a microservice and inside the monolith.
package boot

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

// ServiceName is the name of the pricing service (configuration keys, health checks).
const ServiceName = "PRICING"

// Register registers the pricing gRPC service on s and returns the function starting its
// price refresh worker (which returns the function waiting for the worker to stop).
func Register(s *grpc.Server) func(ctx context.Context) func() {
	// Price refresh engine
	engine := worker.New(workerConfig())
	if logos, ok := priceProviders()[models.PriceSourceCoinGecko].(pricing.LogoProvider); ok {
		engine.Logos = logos
	}

	pricingpb.RegisterPricingServiceServer(s, &service.Service{Engine: engine})

	return func(ctx context.Context) func() {
		wait := engine.Start(ctx)
		zap.L().Info("Started pricing worker", zap.Int("refresh_hour", engine.Config.RefreshHour))
		return wait
	}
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

// SetupPostgresRepositories initializes the Postgres repositories and the services using them.
func SetupPostgresRepositories() {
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

// IsHealthy indicates whether the server is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}

// startupDelay returns PRICING_STARTUP_DELAY (-1: default when unset)
func startupDelay() time.Duration {
	if viper.IsSet("PRICING_STARTUP_DELAY") {
		return viper.GetDuration("PRICING_STARTUP_DELAY")
	}
	return -1
}
