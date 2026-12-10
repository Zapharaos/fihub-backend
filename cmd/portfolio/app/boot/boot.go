// Package boot wires the portfolio service, both as a microservice and inside the monolith.
package boot

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/alerts"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/insights"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

// ServiceName is the name of the portfolio service (configuration keys, health checks).
const ServiceName = "PORTFOLIO"

// Register registers the portfolio gRPC service on s and returns the function starting its
// recomputation worker (which returns the function waiting for the worker to stop).
func Register(s *grpc.Server) func(ctx context.Context) func() {
	// Snapshots recomputation engine
	engine := worker.New(worker.Config{
		PollEvery:  viper.GetDuration("PORTFOLIO_POLL_PERIOD"),
		BatchSize:  viper.GetInt("PORTFOLIO_BATCH_SIZE"),
		Lease:      viper.GetDuration("PORTFOLIO_CLAIM_LEASE"),
		RunTimeout: viper.GetDuration("PORTFOLIO_RUN_TIMEOUT"),
	})

	// Alerts, evaluated by the worker (daily, and after each recomputation)
	engine.Alerts = alerts.New(alerts.Config{
		SyncFailures: viper.GetInt("PORTFOLIO_ALERT_SYNC_FAILURES"),
		MaxSyncAge:   viper.GetDuration("PORTFOLIO_ALERT_SYNC_MAX_AGE"),
		MaxPriceAge:  viper.GetDuration("PORTFOLIO_ALERT_PRICE_MAX_AGE"),
		MoveLookback: viper.GetInt("PORTFOLIO_ALERT_MOVE_LOOKBACK_DAYS"),
	}, alerts.R)

	// Analysis signals, evaluated by the worker after each recomputation
	analysis := insights.New()
	engine.Signals = analysis

	portfoliopb.RegisterPortfolioServiceServer(s, &service.Service{Engine: engine, Insights: analysis})

	return func(ctx context.Context) func() {
		wait := engine.Start(ctx)
		zap.L().Info("Started portfolio worker", zap.Duration("poll_period", engine.Config.PollEvery))
		return wait
	}
}

// SetupPostgresRepositories initializes the Postgres repositories and the services using them.
func SetupPostgresRepositories() {
	db := database.DB().Postgres().DB
	repositories.ReplaceGlobals(repositories.NewPostgres(db))
	alerts.ReplaceGlobals(alerts.NewPostgres(db))
	insights.ReplaceGlobals(insights.NewPostgres(db))
	repositories.ReplaceTargetsGlobals(repositories.NewTargetsPostgres(db))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(db))
	fx.ReplaceGlobals(fx.NewService(
		fx.NewPostgresRepository(db),
		fx.NewFrankfurterProvider(viper.GetString("FX_BASE_URL"), time.Duration(viper.GetInt("FX_REQUEST_TIMEOUT_SECONDS"))*time.Second),
		fx.SourceFrankfurter,
	))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
