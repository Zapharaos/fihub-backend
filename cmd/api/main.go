package main

import (
	"github.com/Zapharaos/fihub-backend/cmd/api/app/boot"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"go.uber.org/zap"
)

//	@version		1.0
//	@title			Fihub API Swagger
//	@description	Fihub API Swagger
//	@termsOfService	http://swagger.io/terms/

//	@contact.name	Zapharaos
//	@contact.url	https://matthieu-freitag.com/
//	@contact.email	contact@matthieu-freitag.com

// @host      localhost:8080

// @securityDefinitions.apikey	Bearer
// @in							header
// @name						Authorization
func main() {

	// Setup Environment
	err := app.InitConfiguration("api")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("api")

	defer app.RecoverPanic()   // Catch and log panics
	defer app.CleanResources() // Clean up regardless of shutdown cause

	zap.L().Info("Starting Fihub Backend", zap.String("version", app.Version), zap.String("build_date", app.BuildDate))

	// Setup translations (messages.<lang>.yaml): failures are not fatal, texts fall back to their defaults
	if err := i18n.Init(); err != nil {
		zap.L().Warn("Translations unavailable", zap.Error(err))
	}

	// Setup api clients
	boot.InitGrpcClients()

	// Serve the HTTP API until a termination signal (SIGINT, SIGTERM)
	boot.ServeHTTP(grpcutil.WaitForShutdown())
}
