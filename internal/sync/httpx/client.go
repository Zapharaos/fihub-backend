// Package httpx is the HTTP client of the synchronization connectors: per provider throttling, retries of
// rate limited (429/418, Retry-After honoured) and server (5xx) responses, and errors that never contain
// the request URL (it can carry an api key or a signature).
package httpx

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
)

// MaxBodySize bounds the size of a response body
const MaxBodySize = 32 << 20

// Client is a throttled HTTP client, safe for concurrent use
type Client struct {
	// HTTP is the underlying client
	HTTP *http.Client
	// MinInterval is the minimum delay between two requests
	MinInterval time.Duration
	// MaxRetries is the number of retries of a rate limited or failed (5xx, network) request
	MaxRetries int
	// MaxWait is the longest Retry-After honoured in place; longer waits fail with a transient error
	MaxWait time.Duration
	// AfterResponse returns an extra delay before the next request (e.g. Binance used weight)
	AfterResponse func(h http.Header) time.Duration
	// Sleep waits for d (replaced in tests)
	Sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time
}

// New returns a client with sensible defaults
func New(minInterval time.Duration) *Client {
	return &Client{
		HTTP:        &http.Client{Timeout: 30 * time.Second},
		MinInterval: minInterval,
		MaxRetries:  3,
		MaxWait:     2 * time.Minute,
	}
}

// SleepContext waits for d or until ctx is done
func SleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	return SleepContext(ctx, d)
}

// throttle waits for the next request slot
func (c *Client) throttle(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	wait := c.next.Sub(now)
	start := now
	if wait > 0 {
		start = c.next
	}
	c.next = start.Add(c.MinInterval)
	c.mu.Unlock()
	return c.sleep(ctx, wait)
}

// delayNext postpones the next request by d
func (c *Client) delayNext(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	if at := time.Now().Add(d); at.After(c.next) {
		c.next = at
	}
	c.mu.Unlock()
}

// Response is a read response
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// RetryAfter parses a Retry-After header (seconds or HTTP date); 0 when absent or invalid
func RetryAfter(h http.Header, now time.Time) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// Do sends the request built by build (called once per attempt). Rate limited (429, 418) and server error
// (5xx) responses and network errors are retried; other responses are returned as is.
func (c *Client) Do(ctx context.Context, build func(ctx context.Context) (*http.Request, error)) (Response, error) {
	var lastErr *connector.Error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if err := c.throttle(ctx); err != nil {
			return Response{}, connector.AsError(err)
		}
		req, err := build(ctx)
		if err != nil {
			return Response{}, connector.Permanent(connector.CodeInternal, "invalid request")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return Response{}, connector.AsError(ctx.Err())
			}
			// the error is not wrapped: *url.Error quotes the URL
			lastErr = connector.Transient(connector.CodeNetwork, "request to %s failed", req.URL.Host)
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return Response{}, connector.AsError(err)
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxBodySize))
		_ = resp.Body.Close()
		if c.AfterResponse != nil {
			c.delayNext(c.AfterResponse(resp.Header))
		}
		if readErr != nil {
			lastErr = connector.Transient(connector.CodeNetwork, "reading the response of %s failed", req.URL.Host)
			continue
		}

		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusTeapot:
			wait := RetryAfter(resp.Header, time.Now())
			if wait == 0 {
				wait = backoff(attempt)
			}
			lastErr = connector.Transient(connector.CodeRateLimited, "%s rate limit reached (HTTP %d)", req.URL.Host, resp.StatusCode)
			if wait > c.MaxWait {
				return Response{}, lastErr
			}
			c.delayNext(wait)
			continue
		case resp.StatusCode >= 500:
			lastErr = connector.Transient(connector.CodeProviderError, "%s answered HTTP %d", req.URL.Host, resp.StatusCode)
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return Response{}, connector.AsError(err)
			}
			continue
		}
		return Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
	}
	if lastErr == nil {
		lastErr = connector.Transient(connector.CodeNetwork, "request failed")
	}
	return Response{}, lastErr
}

// backoff is the delay before the retry of attempt (1s, 2s, 4s...)
func backoff(attempt int) time.Duration {
	return time.Duration(1<<min(attempt, 6)) * time.Second
}
