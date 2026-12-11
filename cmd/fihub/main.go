// Command fihub runs the whole backend (HTTP API gateway and every gRPC service) in a single process.
// The services keep talking gRPC, through an in-memory listener instead of the network.
// It is the default deployment (DEPLOYMENT_MODE = "monolith", config/fihub-monolith.toml).
package main

import (
	"context"
	"time"

	apiboot "github.com/Zapharaos/fihub-backend/cmd/api/app/boot"
	authboot "github.com/Zapharaos/fihub-backend/cmd/auth/app/boot"
	brokerboot "github.com/Zapharaos/fihub-backend/cmd/broker/app/boot"
	healthboot "github.com/Zapharaos/fihub-backend/cmd/health/app/boot"
	portfolioboot "github.com/Zapharaos/fihub-backend/cmd/portfolio/app/boot"
	pricingboot "github.com/Zapharaos/fihub-backend/cmd/pricing/app/boot"
	securityboot "github.com/Zapharaos/fihub-backend/cmd/security/app/boot"
	syncboot "github.com/Zapharaos/fihub-backend/cmd/sync/app/boot"
	transactionboot "github.com/Zapharaos/fihub-backend/cmd/transaction/app/boot"
	userboot "github.com/Zapharaos/fihub-backend/cmd/user/app/boot"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	if err := app.InitConfiguration("monolith"); err != nil {
		return
	}
	if !grpcutil.IsMonolith() {
		viper.Set("DEPLOYMENT_MODE", grpcutil.DeploymentModeMonolith)
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("monolith")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	zap.L().Info("Starting Fihub Backend (monolith)", zap.String("version", app.Version), zap.String("build_date", app.BuildDate))

	// Shared resources, loaded once for every service
	geoip.Init()
	mail.Init()
	if err := i18n.Init(); err != nil {
		zap.L().Fatal("Failed to initialize translation service", zap.Error(err))
	}
	keyring, err := crypto.LoadKeyring()
	if err != nil {
		zap.L().Fatal("Load encryption key", zap.Error(err))
	}
	crypto.ReplaceGlobals(keyring)

	// One gRPC server for every service, served in memory (clients dial it through grpcutil.ConnectToClient)
	lis := grpcutil.NewInProcessListener()
	s := grpcutil.NewServer(grpcutil.MessageSizeServerOptions()...)
	authboot.Register(s)
	userboot.Register(s)
	brokerboot.Register(s)
	startTransaction := transactionboot.Register(s)
	publicSecurity := securityboot.Register(s)
	startSync := syncboot.Register(s)
	startPricing := pricingboot.Register(s)
	startPortfolio := portfolioboot.Register(s)
	healthboot.Register(s)

	// Setup Databases (one pool shared by every service)
	app.InitRedis()
	if app.InitPostgres() {
		setupPostgresRepositories()
	}
	database.StartHealthMonitoring("Redis", 30*time.Second, database.DB().Redis(), func() {
		app.InitRedis()
	})
	database.StartHealthMonitoring("Postgres", 30*time.Second, database.DB().Postgres(), func() {
		if app.InitPostgres() {
			setupPostgresRepositories()
		}
	})

	// Purge the old audit events
	defer audit.StartRetention(viper.GetInt("AUDIT_RETENTION_DAYS"), 24*time.Hour)()

	// gRPC health statuses of every service, read by the health service
	grpcutil.RegisterHealthServers(s, 30*time.Second, map[string]func() bool{
		authboot.ServiceName:        authboot.IsHealthy,
		userboot.ServiceName:        userboot.IsHealthy,
		brokerboot.ServiceName:      brokerboot.IsHealthy,
		transactionboot.ServiceName: transactionboot.IsHealthy,
		securityboot.ServiceName:    securityboot.IsHealthy,
		syncboot.ServiceName:        syncboot.IsHealthy,
		pricingboot.ServiceName:     pricingboot.IsHealthy,
		portfolioboot.ServiceName:   portfolioboot.IsHealthy,
	})

	grpcutil.StartServer(s, lis, "MONOLITH")

	// HTTP API gateway clients, then the security facade calls the security service directly
	apiboot.InitGrpcClients()
	security.ReplaceGlobals(security.NewPublicSecurityFacade(publicSecurity))

	// Background workers (synchronization, price refresh, portfolio recomputation, bank connections)
	ctx, cancel := context.WithCancel(context.Background())
	waits := []func(){startSync(ctx), startPricing(ctx), startPortfolio(ctx), startTransaction(ctx)}

	// Serve the HTTP API until a termination signal (SIGINT, SIGTERM)
	apiboot.ServeHTTP(grpcutil.WaitForShutdown())

	zap.L().Info("Shutdown gRPC server", zap.String("service", "MONOLITH"))
	cancel()
	s.GracefulStop()
	for _, wait := range waits {
		wait()
	}
}

// setupPostgresRepositories initializes the Postgres repositories of every service.
func setupPostgresRepositories() {
	authboot.SetupPostgresRepositories()
	userboot.SetupPostgresRepositories()
	brokerboot.SetupPostgresRepositories()
	transactionboot.SetupPostgresRepositories()
	securityboot.SetupPostgresRepositories()
	syncboot.SetupPostgresRepositories()
	pricingboot.SetupPostgresRepositories()
	portfolioboot.SetupPostgresRepositories()
}
