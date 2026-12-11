package grpcutil

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/viper"
	"google.golang.org/grpc/credentials"
)

// TLSConfig is the transport security of the gRPC links between the microservices.
// It is disabled by default (plaintext), which is what the monolith and local development use.
type TLSConfig struct {
	// Enabled turns TLS on (GRPC_TLS_ENABLED).
	Enabled bool
	// CertFile and KeyFile are the PEM certificate and private key of this process (GRPC_TLS_CERT_FILE, GRPC_TLS_KEY_FILE).
	// Required by servers, and by clients when ClientAuth is set.
	CertFile, KeyFile string
	// CAFile is the PEM bundle used to verify the peer (GRPC_TLS_CA_FILE). Clients default to the system roots.
	CAFile string
	// ClientAuth enables mutual TLS: servers require and verify a client certificate, clients present theirs
	// (GRPC_TLS_CLIENT_AUTH).
	ClientAuth bool
	// ServerName overrides the name the client verifies in the server certificate (GRPC_TLS_SERVER_NAME).
	ServerName string
}

// LoadTLSConfig reads the gRPC TLS configuration.
func LoadTLSConfig() TLSConfig {
	return TLSConfig{
		Enabled:    viper.GetBool("GRPC_TLS_ENABLED"),
		CertFile:   viper.GetString("GRPC_TLS_CERT_FILE"),
		KeyFile:    viper.GetString("GRPC_TLS_KEY_FILE"),
		CAFile:     viper.GetString("GRPC_TLS_CA_FILE"),
		ClientAuth: viper.GetBool("GRPC_TLS_CLIENT_AUTH"),
		ServerName: viper.GetString("GRPC_TLS_SERVER_NAME"),
	}
}

func loadCertPool(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read GRPC_TLS_CA_FILE: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("GRPC_TLS_CA_FILE contains no valid PEM certificate")
	}
	return pool, nil
}

// ServerCredentials builds the server transport credentials; (nil, nil) when TLS is disabled.
func (c TLSConfig) ServerCredentials() (credentials.TransportCredentials, error) {
	if !c.Enabled {
		return nil, nil
	}
	if c.CertFile == "" || c.KeyFile == "" {
		return nil, errors.New("GRPC_TLS_CERT_FILE and GRPC_TLS_KEY_FILE are required when GRPC_TLS_ENABLED is set")
	}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load gRPC server certificate: %w", err)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	if c.ClientAuth {
		if c.CAFile == "" {
			return nil, errors.New("GRPC_TLS_CA_FILE is required when GRPC_TLS_CLIENT_AUTH is set")
		}
		if cfg.ClientCAs, err = loadCertPool(c.CAFile); err != nil {
			return nil, err
		}
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return credentials.NewTLS(cfg), nil
}

// ClientCredentials builds the client transport credentials; (nil, nil) when TLS is disabled.
func (c TLSConfig) ClientCredentials() (credentials.TransportCredentials, error) {
	if !c.Enabled {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: c.ServerName}
	if c.CAFile != "" {
		pool, err := loadCertPool(c.CAFile)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool
	}
	if c.ClientAuth {
		if c.CertFile == "" || c.KeyFile == "" {
			return nil, errors.New("GRPC_TLS_CERT_FILE and GRPC_TLS_KEY_FILE are required when GRPC_TLS_CLIENT_AUTH is set")
		}
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load gRPC client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return credentials.NewTLS(cfg), nil
}
