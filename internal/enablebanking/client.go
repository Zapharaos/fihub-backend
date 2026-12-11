package enablebanking

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	jwtIssuer   = "enablebanking.com"
	jwtAudience = "api.enablebanking.com"
	// TokenTTL is the lifetime of the signed JWT (the API accepts at most 24h)
	TokenTTL = time.Hour
	// tokenRenewMargin renews a cached token before its expiry
	tokenRenewMargin = 5 * time.Minute
	// maxPages bounds the pagination of the transactions (continuation_key)
	maxPages = 200
	// maxErrorBody bounds the error bodies read
	maxErrorBody = 64 << 10
)

// Credentials authenticate an application. String never prints the key.
type Credentials struct {
	ApplicationID string
	PrivateKey    *rsa.PrivateKey
}

func (c Credentials) String() string   { return "Credentials{" + c.ApplicationID + ", [REDACTED]}" }
func (c Credentials) GoString() string { return c.String() }

// ParsePrivateKey parses a PEM RSA private key (PKCS#1 or PKCS#8)
func ParsePrivateKey(pemData []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, ErrInvalidPrivateKey
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrInvalidPrivateKey
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, ErrInvalidPrivateKey
	}
	return key, nil
}

// SignJWT signs the application JWT (RS256, kid = application id) valid from now for TokenTTL
func SignJWT(creds Credentials, now time.Time) (string, error) {
	if creds.PrivateKey == nil || creds.ApplicationID == "" {
		return "", ErrInvalidCredentials
	}
	// aud must be a plain string: Enable Banking rejects the array form
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": jwtIssuer,
		"aud": jwtAudience,
		"iat": now.Add(-30 * time.Second).Unix(),
		"exp": now.Add(TokenTTL).Unix(),
	})
	token.Header["kid"] = creds.ApplicationID
	return token.SignedString(creds.PrivateKey)
}

type cachedToken struct {
	value     string
	expiresAt time.Time
}

// Client calls the Enable Banking API
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Now is the clock (time.Now by default)
	Now func() time.Time

	mu     sync.Mutex
	tokens map[string]cachedToken
}

// NewClient returns a client of the API (DefaultBaseURL when baseURL is empty)
func NewClient(baseURL string, timeout time.Duration) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: timeout},
		Now:     time.Now,
		tokens:  map[string]cachedToken{},
	}
}

// cacheKey identifies a key pair without keeping the key itself
func cacheKey(creds Credentials) string {
	sum := sha256.Sum256(creds.PrivateKey.N.Bytes())
	return creds.ApplicationID + ":" + hex.EncodeToString(sum[:8])
}

// token returns a cached JWT, signed again shortly before its expiry
func (c *Client) token(creds Credentials) (string, error) {
	if creds.PrivateKey == nil {
		return "", ErrInvalidCredentials
	}
	now := c.Now()
	key := cacheKey(creds)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokens == nil {
		c.tokens = map[string]cachedToken{}
	}
	if t, ok := c.tokens[key]; ok && now.Add(tokenRenewMargin).Before(t.expiresAt) {
		return t.value, nil
	}
	value, err := SignJWT(creds, now)
	if err != nil {
		return "", err
	}
	c.tokens[key] = cachedToken{value: value, expiresAt: now.Add(TokenTTL)}
	return value, nil
}

// errorBody is the error format of the API
type errorBody struct {
	Code    any    `json:"code"`
	Message string `json:"message"`
	Error   string `json:"error"`
}

// do sends a request; sessionScoped tells that 401/403 mean an expired session (and not refused credentials)
func (c *Client) do(ctx context.Context, creds Credentials, method, path string, query url.Values, body, out any, sessionScoped bool) error {
	token, err := c.token(creds)
	if err != nil {
		return err
	}
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || resp.StatusCode == http.StatusNoContent {
			_, _ = io.Copy(io.Discard, resp.Body)
			return nil
		}
		return json.NewDecoder(resp.Body).Decode(out)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	return classifyError(resp.StatusCode, raw, sessionScoped)
}

// classifyError maps an error response to ErrSessionExpired, ErrInvalidCredentials or an *APIError
func classifyError(status int, raw []byte, sessionScoped bool) error {
	var body errorBody
	_ = json.Unmarshal(raw, &body)
	code := strings.ToUpper(body.Error)
	if strings.Contains(code, "SESSION") && (strings.Contains(code, "EXPIRED") || strings.Contains(code, "REVOKED") ||
		strings.Contains(code, "CLOSED") || strings.Contains(code, "NOT_EXIST") || strings.Contains(code, "INVALID")) {
		return ErrSessionExpired
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if sessionScoped && !strings.Contains(code, "JWT") && !strings.Contains(code, "APPLICATION") {
			return ErrSessionExpired
		}
		return fmt.Errorf("%w: status %d: %s", ErrInvalidCredentials, status, strings.TrimSpace(string(raw)))
	}
	return &APIError{Status: status, Code: body.Error, Message: body.Message}
}

// GetApplication returns the application of the credentials (validates the key)
func (c *Client) GetApplication(ctx context.Context, creds Credentials) (Application, error) {
	var app Application
	err := c.do(ctx, creds, http.MethodGet, "/application", nil, nil, &app, false)
	return app, err
}

// ListASPSPs returns the banks of a country
func (c *Client) ListASPSPs(ctx context.Context, creds Credentials, country string) ([]ASPSP, error) {
	query := url.Values{}
	if country != "" {
		query.Set("country", strings.ToUpper(country))
	}
	var out struct {
		ASPSPs []ASPSP `json:"aspsps"`
	}
	if err := c.do(ctx, creds, http.MethodGet, "/aspsps", query, nil, &out, false); err != nil {
		return nil, err
	}
	return out.ASPSPs, nil
}

// StartAuth starts an authorization and returns the URL of the bank
func (c *Client) StartAuth(ctx context.Context, creds Credentials, request AuthRequest) (AuthResponse, error) {
	var out AuthResponse
	err := c.do(ctx, creds, http.MethodPost, "/auth", nil, request, &out, false)
	return out, err
}

// CreateSession exchanges the authorization code for a session
func (c *Client) CreateSession(ctx context.Context, creds Credentials, code string) (Session, error) {
	var out Session
	err := c.do(ctx, creds, http.MethodPost, "/sessions", nil, map[string]string{"code": code}, &out, false)
	return out, err
}

// GetSession returns the status of a session
func (c *Client) GetSession(ctx context.Context, creds Credentials, sessionID string) (SessionStatus, error) {
	var out SessionStatus
	err := c.do(ctx, creds, http.MethodGet, "/sessions/"+url.PathEscape(sessionID), nil, nil, &out, true)
	return out, err
}

// DeleteSession revokes a session
func (c *Client) DeleteSession(ctx context.Context, creds Credentials, sessionID string) error {
	return c.do(ctx, creds, http.MethodDelete, "/sessions/"+url.PathEscape(sessionID), nil, nil, nil, true)
}

// Transactions returns the transactions of an account since a day (every page, continuation_key)
func (c *Client) Transactions(ctx context.Context, creds Credentials, accountUID string, from time.Time) ([]Transaction, error) {
	var all []Transaction
	continuation := ""
	for page := 0; page < maxPages; page++ {
		query := url.Values{}
		if !from.IsZero() {
			query.Set("date_from", from.UTC().Format(time.DateOnly))
		}
		if continuation != "" {
			query.Set("continuation_key", continuation)
		}
		var out struct {
			Transactions    []Transaction `json:"transactions"`
			ContinuationKey string        `json:"continuation_key"`
		}
		if err := c.do(ctx, creds, http.MethodGet, "/accounts/"+url.PathEscape(accountUID)+"/transactions", query, nil, &out, true); err != nil {
			return nil, err
		}
		all = append(all, out.Transactions...)
		if out.ContinuationKey == "" || out.ContinuationKey == continuation {
			return all, nil
		}
		continuation = out.ContinuationKey
	}
	return all, nil
}

// Balances returns the balances of an account
func (c *Client) Balances(ctx context.Context, creds Credentials, accountUID string) ([]Balance, error) {
	var out struct {
		Balances []Balance `json:"balances"`
	}
	if err := c.do(ctx, creds, http.MethodGet, "/accounts/"+url.PathEscape(accountUID)+"/balances", nil, nil, &out, true); err != nil {
		return nil, err
	}
	return out.Balances, nil
}
