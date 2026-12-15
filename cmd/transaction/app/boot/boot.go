// Package boot wires the transaction service, both as a microservice and inside the monolith.
package boot

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/scheduler"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/enablebanking"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/settings"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

// ServiceName is the name of the transaction service (configuration keys, health checks).
const ServiceName = "TRANSACTION"

// Register registers the transaction gRPC services on s and returns the function starting the bank
// scheduler (which returns the function waiting for the scheduler to stop).
func Register(s *grpc.Server) func(ctx context.Context) func() {
	bank := service.NewBankManager(
		enablebanking.NewClient(viper.GetString("BANK_API_BASE_URL"), viper.GetDuration("BANK_REQUEST_TIMEOUT")),
		service.BankConfig{
			RedirectURL: viper.GetString("BANK_REDIRECT_URL"),
			Thresholds:  bankThresholds(viper.GetIntSlice("BANK_REMINDER_DAYS")),
			StateTTL:    viper.GetDuration("BANK_STATE_TTL"),
			SyncOverlap: viper.GetDuration("BANK_SYNC_OVERLAP"),
		})
	transactionpb.RegisterTransactionServiceServer(s, &service.Service{Bank: bank})

	return func(ctx context.Context) func() {
		go service.ReclassifyAllBankTransactions()
		jobs := scheduler.NewBank(bank, viper.GetDuration("BANK_SYNC_PERIOD"), viper.GetDuration("BANK_EXPIRY_CHECK_PERIOD"))
		wait := jobs.Start(ctx)
		zap.L().Info("Started bank scheduler", zap.Duration("sync_period", jobs.SyncEvery),
			zap.Duration("expiry_check_period", jobs.CheckEvery))
		return wait
	}
}

// bankThresholds keeps the positive reminder days (14, 7 and 1 by default)
func bankThresholds(days []int) []int {
	out := make([]int, 0, len(days))
	for _, d := range days {
		if d > 0 {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return service.DefaultBankThresholds
	}
	return out
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	repositories.ReplaceGlobals(repositories.NewPostgresRepository(database.DB().Postgres().DB))
	repositories.ReplaceAssetGlobals(repositories.NewPostgresAssetRepository(database.DB().Postgres().DB))

	// Daily exchange rates (ECB through Frankfurter, free and keyless), cached in Postgres
	fx.ReplaceGlobals(fx.NewService(
		fx.NewPostgresRepository(database.DB().Postgres().DB),
		fx.NewFrankfurterProvider(viper.GetString("FX_BASE_URL"), time.Duration(viper.GetInt("FX_REQUEST_TIMEOUT_SECONDS"))*time.Second),
		fx.SourceFrankfurter,
	))
	repositories.ReplaceAccountGlobals(repositories.NewPostgresAccountRepository(database.DB().Postgres().DB))
	repositories.ReplaceImportGlobals(repositories.NewPostgresImportRepository(database.DB().Postgres().DB))
	repositories.ReplaceBankGlobals(repositories.NewPostgresBankRepository(database.DB().Postgres().DB))
	notifications.ReplaceGlobals(notifications.NewPostgresRepository(database.DB().Postgres().DB))
	settings.ReplaceGlobals(settings.NewPostgresRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
