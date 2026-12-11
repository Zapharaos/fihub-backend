package main

import (
	"github.com/Zapharaos/fihub-backend/cmd/health/app/boot"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"go.uber.org/zap"
)

func main() {

	// Setup Environment
	err := app.InitConfiguration("health")
	if err != nil {
		return
	}

	// Setup Logger
	app.InitLogger()
	app.InitTelemetry("health")

	// Setup gRPC microservice
	serviceName := "HEALTH"
	lis, err := grpcutil.SetupServer(serviceName)
	if err != nil {
		return
	}

	// Register gRPC service (and its connections to the monitored services)
	s := grpcutil.NewServer()
	boot.Register(s)

	// Start gRPC server
	grpcutil.StartServer(s, lis, serviceName)
	<-grpcutil.WaitForShutdown()

	// Shutdown
	zap.L().Info("Shutdown gRPC server", zap.String("service", serviceName))
	s.GracefulStop() // Stop server cleanly
}
