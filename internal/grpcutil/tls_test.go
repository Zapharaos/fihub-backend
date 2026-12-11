package grpcutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

// testPKI holds a throwaway CA with a server and a client certificate written in dir.
type testPKI struct {
	CA, ServerCert, ServerKey, ClientCert, ClientKey string
}

func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600))
}

func newTestPKI(t *testing.T) testPKI {
	t.Helper()
	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fihub-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	issue := func(serial int64, name string, usage x509.ExtKeyUsage) (certPath, keyPath string) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: name},
			DNSNames:     []string{name},
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
		require.NoError(t, err)
		keyDER, err := x509.MarshalECPrivateKey(key)
		require.NoError(t, err)
		certPath, keyPath = filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key")
		writePEM(t, certPath, "CERTIFICATE", der)
		writePEM(t, keyPath, "EC PRIVATE KEY", keyDER)
		return certPath, keyPath
	}

	pki := testPKI{CA: filepath.Join(dir, "ca.crt")}
	writePEM(t, pki.CA, "CERTIFICATE", caDER)
	pki.ServerCert, pki.ServerKey = issue(2, "fihub-server", x509.ExtKeyUsageServerAuth)
	pki.ClientCert, pki.ClientKey = issue(3, "fihub-client", x509.ExtKeyUsageClientAuth)
	return pki
}

// startHealthServer serves the standard health service with the given transport options.
func startHealthServer(t *testing.T, opts ...grpc.ServerOption) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := grpc.NewServer(opts...)
	grpc_health_v1.RegisterHealthServer(s, health.NewServer())
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	return lis.Addr().String()
}

func check(addr string, opt grpc.DialOption) error {
	conn, err := grpc.NewClient(addr, opt)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{})
	return err
}

func TestTLSDisabledByDefault(t *testing.T) {
	cfg := LoadTLSConfig()
	require.False(t, cfg.Enabled)

	sc, err := cfg.ServerCredentials()
	require.NoError(t, err)
	require.Nil(t, sc)
	cc, err := cfg.ClientCredentials()
	require.NoError(t, err)
	require.Nil(t, cc)
}

func TestTLSConfigErrors(t *testing.T) {
	pki := newTestPKI(t)

	_, err := TLSConfig{Enabled: true}.ServerCredentials()
	require.Error(t, err, "server needs a certificate")
	_, err = TLSConfig{Enabled: true, CertFile: pki.ServerCert, KeyFile: pki.ServerKey, ClientAuth: true}.ServerCredentials()
	require.Error(t, err, "mTLS server needs a CA")
	_, err = TLSConfig{Enabled: true, CAFile: filepath.Join(t.TempDir(), "missing.crt")}.ClientCredentials()
	require.Error(t, err, "missing CA file")
	_, err = TLSConfig{Enabled: true, ClientAuth: true, CAFile: pki.CA}.ClientCredentials()
	require.Error(t, err, "mTLS client needs a certificate")
	_, err = TLSConfig{Enabled: true, CAFile: pki.ServerCert + ".none"}.ClientCredentials()
	require.Error(t, err)
}

func TestTLSHandshake(t *testing.T) {
	pki := newTestPKI(t)

	serverCreds, err := TLSConfig{Enabled: true, CertFile: pki.ServerCert, KeyFile: pki.ServerKey}.ServerCredentials()
	require.NoError(t, err)
	addr := startHealthServer(t, grpc.Creds(serverCreds))

	clientCreds, err := TLSConfig{Enabled: true, CAFile: pki.CA, ServerName: "fihub-server"}.ClientCredentials()
	require.NoError(t, err)
	require.NoError(t, check(addr, grpc.WithTransportCredentials(clientCreds)), "trusted CA")

	// Wrong server name is rejected
	badName, err := TLSConfig{Enabled: true, CAFile: pki.CA, ServerName: "other"}.ClientCredentials()
	require.NoError(t, err)
	require.Error(t, check(addr, grpc.WithTransportCredentials(badName)))

	// Plaintext client cannot talk to a TLS server
	require.Error(t, check(addr, grpc.WithTransportCredentials(insecure.NewCredentials())))
}

func TestMutualTLS(t *testing.T) {
	pki := newTestPKI(t)

	serverCreds, err := TLSConfig{Enabled: true, CertFile: pki.ServerCert, KeyFile: pki.ServerKey, CAFile: pki.CA, ClientAuth: true}.ServerCredentials()
	require.NoError(t, err)
	addr := startHealthServer(t, grpc.Creds(serverCreds))

	withCert, err := TLSConfig{Enabled: true, CAFile: pki.CA, ServerName: "fihub-server", ClientAuth: true, CertFile: pki.ClientCert, KeyFile: pki.ClientKey}.ClientCredentials()
	require.NoError(t, err)
	require.NoError(t, check(addr, grpc.WithTransportCredentials(withCert)), "client certificate presented")

	withoutCert, err := TLSConfig{Enabled: true, CAFile: pki.CA, ServerName: "fihub-server"}.ClientCredentials()
	require.NoError(t, err)
	require.Error(t, check(addr, grpc.WithTransportCredentials(withoutCert)), "client certificate required")
}
