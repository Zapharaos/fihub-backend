package grpcutil

import (
	"context"
	"fmt"
	"github.com/spf13/viper"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"strings"
	"time"
)

// GetClientAddress retrieves the address of a gRPC service based on its name
func GetClientAddress(serviceName string) string {
	host := viper.GetString(fmt.Sprintf("%s_MICROSERVICE_HOST", serviceName))
	if host == "" {
		// Default to the service name, which is its hostname on the docker-compose network
		host = strings.ToLower(serviceName)
	}
	port := viper.GetString(fmt.Sprintf("%s_MICROSERVICE_PORT", serviceName))
	return fmt.Sprintf("%s:%s", host, port)
}

// clientTransportCredentials returns the TLS credentials configured by GRPC_TLS_*, plaintext by default.
func clientTransportCredentials() credentials.TransportCredentials {
	creds, err := LoadTLSConfig().ClientCredentials()
	if err != nil {
		zap.L().Fatal("Invalid gRPC TLS configuration", zap.Error(err))
	}
	if creds == nil {
		return insecure.NewCredentials()
	}
	return creds
}

// ConnectToClient creates a gRPC client connection based on service name and returns the connection
func ConnectToClient(serviceName string) *grpc.ClientConn {
	address := GetClientAddress(serviceName)
	if inProcess := inProcessDialOptions(); IsMonolith() && inProcess != nil {
		// Monolith: every service is served in this process, through the in-memory listener
		address = "passthrough:///" + strings.ToLower(serviceName)
		opts := append(append([]grpc.DialOption{
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
			grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageSize), grpc.MaxCallSendMsgSize(MaxMessageSize)),
		}, inProcess...), internalTokenDialOptions()...)
		conn, err := grpc.NewClient(address, opts...)
		if err != nil {
			zap.L().Fatal("Failed to connect to gRPC service", zap.String("service", serviceName), zap.Error(err))
		}
		zap.L().Info("Connected to in-process gRPC service", zap.String("service", serviceName))
		return conn
	}
	opts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(clientTransportCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageSize), grpc.MaxCallSendMsgSize(MaxMessageSize)),
	}, internalTokenDialOptions()...)
	conn, err := grpc.NewClient(address, opts...)
	if err != nil {
		zap.L().Fatal("Failed to connect to gRPC service", zap.String("service", serviceName), zap.Error(err))
	}
	zap.L().Info("Connected to gRPC service", zap.String("service", serviceName), zap.String("address", conn.Target()))

	return conn
}

// CheckClientHealth checks the health of a gRPC service using the health check protocol
func CheckClientHealth(conn *grpc.ClientConn, serviceName string) (*grpc_health_v1.HealthCheckResponse, error) {
	healthClient := grpc_health_v1.NewHealthClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	return healthClient.Check(ctx, &grpc_health_v1.HealthCheckRequest{
		Service: serviceName,
	})
}
