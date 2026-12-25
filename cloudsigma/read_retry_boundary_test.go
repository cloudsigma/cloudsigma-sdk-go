package cloudsigma

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// strings.Cut keeps the entire remainder. The segment check must reject any
// further slash, not just validate the initial object identifier.
func TestReadRetryNoNestedResources(t *testing.T) {
	for _, path := range []string{"servers/id/drives/", "servers/id/nics/", "tags/tag-1/servers/", "jobs/id/children/", "drives/id/child/other/", "servers/id%2Fdrives/"} {
		t.Run(path, func(t *testing.T) {
			var calls, closes atomic.Int32
			c, _ := retryClient(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return retryResponse(r, 503, `[]`, &closes), nil
			})
			req, err := c.NewRequest(http.MethodGet, path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.readRetryEligible(req) {
				t.Fatal("nested route admitted")
			}
			resp, err := c.Do(shortRetryContext(), req, nil)
			if err == nil || resp == nil || resp.StatusCode != 503 || calls.Load() != 1 || closes.Load() != 1 {
				t.Fatalf("expected one response, sends=%d closes=%d", calls.Load(), closes.Load())
			}
		})
	}
}

func TestReadRetryClientDeadlineWins(t *testing.T) {
	var calls, closes atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		d, ok := r.Context().Deadline()
		if !ok || time.Until(d) > time.Second {
			t.Fatal("client deadline missing from request")
		}
		resp := retryResponse(r, 429, `[]`, &closes)
		resp.Header.Set("Retry-After", "3")
		return resp, nil
	})
	c.httpClient.Timeout = time.Second
	ctx := WithReadRetry(context.Background(), ReadRetryPolicy{Attempts: 2, BaseDelay: time.Millisecond, MaxDelay: 4 * time.Second, MaxElapsed: 10 * time.Second})
	resp, err := c.Do(ctx, req, nil)
	var api *ErrorResponse
	if !errors.As(err, &api) || resp == nil || resp.StatusCode != 429 || calls.Load() != 1 || closes.Load() != 1 {
		t.Fatalf("original 429 not preserved: err=%T calls=%d closes=%d", err, calls.Load(), closes.Load())
	}
}

type retryCancelOnClose struct {
	cancel context.CancelFunc
	closed *atomic.Int32
}

func (b retryCancelOnClose) Read([]byte) (int, error) {
	panic("intermediate body must not be consumed")
}
func (b retryCancelOnClose) Close() error { b.closed.Add(1); b.cancel(); return nil }

func TestReadRetryCanceledAtDiscardBoundary(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := WithReadRetry(parent, ReadRetryPolicy{Attempts: 3, BaseDelay: time.Second, MaxDelay: time.Second, MaxElapsed: 10 * time.Second})
	var calls, closes atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: retryCancelOnClose{cancel, &closes}, Request: r}, nil
	})
	resp, err := c.Do(ctx, req, nil)
	if !errors.Is(err, context.Canceled) || resp != nil || calls.Load() != 1 || closes.Load() != 1 {
		t.Fatalf("err=%T calls=%d closes=%d", err, calls.Load(), closes.Load())
	}
}

func TestReadRetryAfterDecimalBounds(t *testing.T) {
	policy := ReadRetryPolicy{Attempts: 2, BaseDelay: time.Millisecond, MaxDelay: 30 * time.Second, MaxElapsed: time.Minute}
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{
		{"0001", time.Second}, {"30", 30 * time.Second}, {"31", -1},
		{"+1", -1}, {"-0", -1}, {"1.5", -1}, {"1e3", -1},
		{"2147483647", -1}, {"2147483648", -1}, {"9223372036854775807", -1},
		{"9223372036854775808", -1}, {"18446744073709551615", -1},
		{"18446744073709551616", -1},
	} {
		h := make(http.Header)
		h.Set("Retry-After", tc.raw)
		if got := retryDelay(policy, 1, h); got != tc.want {
			t.Errorf("Retry-After %q produced %s, want %s", tc.raw, got, tc.want)
		}
	}
}
