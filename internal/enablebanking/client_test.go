package enablebanking

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return key
}

func TestParsePrivateKey(t *testing.T) {
	key := testKey(t)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	for _, data := range [][]byte{pkcs1, pkcs8} {
		parsed, err := ParsePrivateKey(data)
		require.NoError(t, err)
		assert.True(t, parsed.Equal(key))
	}
	_, err = ParsePrivateKey([]byte("not a key"))
	assert.ErrorIs(t, err, ErrInvalidPrivateKey)
}

func TestSignJWT(t *testing.T) {
	key := testKey(t)
	now := time.Now().Truncate(time.Second)
	signed, err := SignJWT(Credentials{ApplicationID: "app-123", PrivateKey: key}, now)
	require.NoError(t, err)

	claims := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(signed, claims, func(token *jwt.Token) (any, error) {
		return &key.PublicKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience("api.enablebanking.com"), jwt.WithIssuer("enablebanking.com"))
	require.NoError(t, err)
	assert.True(t, token.Valid)
	assert.Equal(t, "app-123", token.Header["kid"])
	assert.Equal(t, now.Add(-30*time.Second).Unix(), claims.IssuedAt.Unix())
	assert.Equal(t, now.Add(TokenTTL).Unix(), claims.ExpiresAt.Unix())
	assert.LessOrEqual(t, claims.ExpiresAt.Sub(claims.IssuedAt.Time), 24*time.Hour)

	_, err = SignJWT(Credentials{ApplicationID: "app"}, now)
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	assert.NotContains(t, Credentials{ApplicationID: "app", PrivateKey: key}.String(), key.D.String())
}

func TestTokenCache(t *testing.T) {
	key := testKey(t)
	now := time.Now()
	c := NewClient("http://unused", time.Second)
	c.Now = func() time.Time { return now }
	creds := Credentials{ApplicationID: "app", PrivateKey: key}

	first, err := c.token(creds)
	require.NoError(t, err)
	now = now.Add(30 * time.Minute)
	second, err := c.token(creds)
	require.NoError(t, err)
	assert.Equal(t, first, second, "reused within its lifetime")
	now = now.Add(28 * time.Minute) // within the renewal margin
	third, err := c.token(creds)
	require.NoError(t, err)
	assert.NotEqual(t, first, third, "signed again before its expiry")
}

func newTestServer(t *testing.T, handler http.HandlerFunc) (*Client, Credentials) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewClient(server.URL, 5*time.Second), Credentials{ApplicationID: "app", PrivateKey: testKey(t)}
}

func TestClient_AuthorizationHeader(t *testing.T) {
	client, creds := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		assert.True(t, strings.HasPrefix(auth, "Bearer "))
		assert.Equal(t, "/application", r.URL.Path)
		_ = json.NewEncoder(w).Encode(Application{Name: "fihub", Active: true})
	})
	app, err := client.GetApplication(context.Background(), creds)
	require.NoError(t, err)
	assert.Equal(t, "fihub", app.Name)
}

func TestClient_Errors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		call   func(c *Client, creds Credentials) error
		want   error
	}{
		{"application 401 is invalid credentials", 401, `{"error":"UNAUTHORIZED_ACCESS"}`, func(c *Client, creds Credentials) error {
			_, err := c.GetApplication(context.Background(), creds)
			return err
		}, ErrInvalidCredentials},
		{"transactions 401 is an expired session", 401, `{}`, func(c *Client, creds Credentials) error {
			_, err := c.Transactions(context.Background(), creds, "uid", time.Time{})
			return err
		}, ErrSessionExpired},
		{"transactions 403 is an expired session", 403, ``, func(c *Client, creds Credentials) error {
			_, err := c.Balances(context.Background(), creds, "uid")
			return err
		}, ErrSessionExpired},
		{"EXPIRED_SESSION code", 422, `{"code":422,"message":"expired","error":"EXPIRED_SESSION"}`, func(c *Client, creds Credentials) error {
			_, err := c.Transactions(context.Background(), creds, "uid", time.Time{})
			return err
		}, ErrSessionExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, creds := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			assert.ErrorIs(t, tt.call(client, creds), tt.want)
		})
	}

	t.Run("server error is an APIError", func(t *testing.T) {
		client, creds := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			_, _ = w.Write([]byte(`{"error":"ASPSP_ERROR","message":"down"}`))
		})
		_, err := client.ListASPSPs(context.Background(), creds, "fr")
		var apiErr *APIError
		require.True(t, errors.As(err, &apiErr))
		assert.Equal(t, 500, apiErr.Status)
		assert.Equal(t, "ASPSP_ERROR", apiErr.Code)
	})
}

func TestClient_TransactionsPagination(t *testing.T) {
	var calls atomic.Int32
	client, creds := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/accounts/acc-1/transactions", r.URL.Path)
		assert.Equal(t, "2024-01-02", r.URL.Query().Get("date_from"))
		switch r.URL.Query().Get("continuation_key") {
		case "":
			_, _ = w.Write([]byte(`{"transactions":[{"entry_reference":"a"},{"entry_reference":"b"}],"continuation_key":"k1"}`))
		case "k1":
			_, _ = w.Write([]byte(`{"transactions":[{"entry_reference":"c"}],"continuation_key":"k2"}`))
		case "k2":
			_, _ = w.Write([]byte(`{"transactions":[],"continuation_key":null}`))
		default:
			t.Errorf("unexpected key %q", r.URL.Query().Get("continuation_key"))
		}
	})
	txs, err := client.Transactions(context.Background(), creds, "acc-1", time.Date(2024, 1, 2, 15, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Len(t, txs, 3)
	assert.Equal(t, "c", txs[2].EntryReference)
	assert.Equal(t, int32(3), calls.Load())
}

func TestClient_ListASPSPsAndSession(t *testing.T) {
	client, creds := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/aspsps":
			assert.Equal(t, "FR", r.URL.Query().Get("country"))
			_, _ = w.Write([]byte(`{"aspsps":[{"name":"Mock ASPSP","country":"FR","maximum_consent_validity":15552000}]}`))
		case r.URL.Path == "/auth" && r.Method == http.MethodPost:
			var body AuthRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "state-1", body.State)
			assert.Equal(t, "Mock ASPSP", body.ASPSP.Name)
			_, _ = w.Write([]byte(`{"url":"https://bank.example/auth"}`))
		case r.URL.Path == "/sessions" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"session_id":"s-1","accounts":[{"uid":"u-1","account_id":{"iban":"FR7612345"},"currency":"EUR"}],"access":{"valid_until":"2025-06-30T00:00:00Z"}}`))
		case r.URL.Path == "/sessions/s-1" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	ctx := context.Background()
	aspsps, err := client.ListASPSPs(ctx, creds, "fr")
	require.NoError(t, err)
	require.Len(t, aspsps, 1)
	assert.Equal(t, int64(15552000), aspsps[0].MaximumConsentValidity)

	auth, err := client.StartAuth(ctx, creds, AuthRequest{State: "state-1", ASPSP: ASPSPRef{Name: "Mock ASPSP", Country: "FR"}})
	require.NoError(t, err)
	assert.Equal(t, "https://bank.example/auth", auth.URL)

	session, err := client.CreateSession(ctx, creds, "code")
	require.NoError(t, err)
	assert.Equal(t, "s-1", session.SessionID)
	assert.Equal(t, "FR7612345", session.Accounts[0].AccountID.IBAN)
	assert.Equal(t, 2025, session.Access.ValidUntil.Year())

	assert.NoError(t, client.DeleteSession(ctx, creds, "s-1"))
}
