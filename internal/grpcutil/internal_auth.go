package grpcutil

import (
	"context"
	"crypto/subtle"
	"strings"

	"github.com/spf13/viper"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// internalTokenMetadataKey is the gRPC metadata key carrying the shared internal service token.
const internalTokenMetadataKey = "x-internal-token"

// minInternalTokenLength is the minimum accepted length of INTERNAL_SERVICE_TOKEN.
const minInternalTokenLength = 32

// internalToken returns the shared secret used to authenticate calls between microservices.
// Services trust the user ID propagated in gRPC metadata, so only authenticated internal callers
// must be able to reach them. In production, a missing or too short token is a fatal error.
func internalToken() string {
	token := viper.GetString("INTERNAL_SERVICE_TOKEN")
	if len(token) >= minInternalTokenLength {
		return token
	}
	if viper.GetString("APP_ENV") == "production" {
		zap.L().Fatal("INTERNAL_SERVICE_TOKEN must be set to a secret of at least 32 bytes in production")
	}
	if token != "" {
		zap.L().Warn("INTERNAL_SERVICE_TOKEN is too short, internal gRPC authentication is disabled")
	}
	return ""
}

// isExemptMethod reports whether a gRPC method can be called without the internal token (health probes).
func isExemptMethod(fullMethod string) bool {
	return strings.HasPrefix(fullMethod, "/grpc.health.v1.Health/")
}

// checkInternalToken validates the internal token found in the incoming context metadata.
func checkInternalToken(ctx context.Context, expected string) error {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "missing internal token")
	}
	for _, v := range md.Get(internalTokenMetadataKey) {
		if subtle.ConstantTimeCompare([]byte(v), []byte(expected)) == 1 {
			return nil
		}
	}
	return status.Error(codes.Unauthenticated, "invalid internal token")
}

// transportServerOptions returns the options shared by every server: OpenTelemetry tracing and, outside the
// monolith (which serves in memory), the TLS credentials configured by GRPC_TLS_*.
func transportServerOptions() []grpc.ServerOption {
	opts := []grpc.ServerOption{grpc.StatsHandler(otelgrpc.NewServerHandler())}
	if IsMonolith() {
		return opts
	}
	creds, err := LoadTLSConfig().ServerCredentials()
	if err != nil {
		zap.L().Fatal("Invalid gRPC TLS configuration", zap.Error(err))
	}
	if creds != nil {
		opts = append(opts, grpc.Creds(creds))
	}
	return opts
}

// NewServer creates a gRPC server that rejects calls lacking the shared internal service token.
func NewServer(opts ...grpc.ServerOption) *grpc.Server {
	opts = append(opts, transportServerOptions()...)
	token := internalToken()
	if token == "" {
		return grpc.NewServer(opts...)
	}

	unary := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if !isExemptMethod(info.FullMethod) {
			if err := checkInternalToken(ctx, token); err != nil {
				return nil, err
			}
		}
		return handler(ctx, req)
	}
	stream := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if !isExemptMethod(info.FullMethod) {
			if err := checkInternalToken(ss.Context(), token); err != nil {
				return err
			}
		}
		return handler(srv, ss)
	}

	opts = append(opts, grpc.ChainUnaryInterceptor(unary), grpc.ChainStreamInterceptor(stream))
	return grpc.NewServer(opts...)
}

// internalTokenDialOptions returns client options attaching the shared internal token to every call.
func internalTokenDialOptions() []grpc.DialOption {
	token := internalToken()
	if token == "" {
		return nil
	}
	unary := func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		return invoker(withInternalToken(ctx, token), method, req, reply, cc, opts...)
	}
	stream := func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		return streamer(withInternalToken(ctx, token), desc, cc, method, opts...)
	}
	return []grpc.DialOption{grpc.WithChainUnaryInterceptor(unary), grpc.WithChainStreamInterceptor(stream)}
}

// withInternalToken sets the internal token in the outgoing metadata, replacing any propagated value.
func withInternalToken(ctx context.Context, token string) context.Context {
	md, ok := metadata.FromOutgoingContext(ctx)
	if ok {
		md = md.Copy()
	} else {
		md = metadata.MD{}
	}
	md.Set(internalTokenMetadataKey, token)
	return metadata.NewOutgoingContext(ctx, md)
}
