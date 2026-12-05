package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testClient() (*Client, *[]time.Duration) {
	var slept []time.Duration
	c := New(0)
	c.Sleep = func(ctx context.Context, d time.Duration) error {
		if d > 0 {
			slept = append(slept, d)
		}
		return nil
	}
	return c, &slept
}

func get(url string) func(ctx context.Context) (*http.Request, error) {
	return func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := http.Header{}
	assert.Zero(t, RetryAfter(h, now))
	h.Set("Retry-After", "7")
	assert.Equal(t, 7*time.Second, RetryAfter(h, now))
	h.Set("Retry-After", now.Add(30*time.Second).Format(http.TimeFormat))
	assert.Equal(t, 30*time.Second, RetryAfter(h, now))
	h.Set("Retry-After", "soon")
	assert.Zero(t, RetryAfter(h, now))
}

func TestDoRetriesRateLimitedAndServerErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(`ok`))
		}
	}))
	defer srv.Close()

	c, slept := testClient()
	resp, err := c.Do(context.Background(), get(srv.URL+"/x?apikey=SECRET"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.Status)
	assert.Equal(t, "ok", string(resp.Body))
	assert.EqualValues(t, 3, calls.Load())
	assert.NotEmpty(t, *slept)
}

func TestDoGivesUpWithTransientErrorsWithoutTheURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c, _ := testClient()
	_, err := c.Do(context.Background(), get(srv.URL+"/x?apikey=SECRET"))
	e := connector.AsError(err)
	require.NotNil(t, e)
	assert.True(t, e.Transient)
	assert.Equal(t, connector.CodeRateLimited, e.Code)
	assert.NotContains(t, err.Error(), "SECRET")

	// long Retry-After: no in-place wait
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv2.Close()
	_, err = c.Do(context.Background(), get(srv2.URL))
	assert.Equal(t, connector.CodeRateLimited, connector.AsError(err).Code)

	// network error: the URL (and its api key) is not quoted
	_, err = c.Do(context.Background(), get("http://127.0.0.1:1/x?apikey=SECRET"))
	require.Error(t, err)
	assert.Equal(t, connector.CodeNetwork, connector.AsError(err).Code)
	assert.False(t, strings.Contains(err.Error(), "SECRET"))
}

func TestDoReturnsClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	c, _ := testClient()
	resp, err := c.Do(context.Background(), get(srv.URL))
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.Status)
}

func TestThrottleSpacesRequests(t *testing.T) {
	c, slept := testClient()
	c.MinInterval = time.Second
	require.NoError(t, c.throttle(context.Background()))
	require.NoError(t, c.throttle(context.Background()))
	require.Len(t, *slept, 1)
	assert.InDelta(t, float64(time.Second), float64((*slept)[0]), float64(100*time.Millisecond))
}
