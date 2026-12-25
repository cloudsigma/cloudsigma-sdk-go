package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type retryFixtureTransport func(*http.Request) (*http.Response, error)

func (f retryFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type countedBody struct {
	io.Reader
	closed *atomic.Int32
}

func (b countedBody) Close() error { b.closed.Add(1); return nil }

func retryClient(t *testing.T, transport retryFixtureTransport) (*Client, *http.Request) {
	t.Helper()
	c := NewClient(&endpointCredentials{}, WithHTTPClient(&http.Client{Transport: transport}))
	r, err := c.NewRequest(http.MethodGet, "profile/", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, r
}
func shortRetryContext() context.Context {
	return WithReadRetry(context.Background(), ReadRetryPolicy{Attempts: 3, MaxElapsed: time.Second, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
}
func TestReadRetryClientDoLifecycle(t *testing.T) {
	var calls, closes atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n < 3 {
			h := make(http.Header)
			h.Set("Retry-After", "0")
			return &http.Response{StatusCode: 503, Header: h, Body: countedBody{strings.NewReader(`[]`), &closes}, Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})
	resp, err := c.Do(shortRetryContext(), req, nil)
	if err != nil || resp == nil || calls.Load() != 3 || closes.Load() != 2 {
		t.Fatalf("resp=%v err=%v calls=%d closes=%d", resp, err, calls.Load(), closes.Load())
	}
	if req.Context().Err() != nil {
		t.Fatal("caller request context changed")
	}
}
func TestReadRetryRepresentativeServiceMethods(t *testing.T) {
	for _, tc := range []struct {
		name   string
		invoke func(*Client, context.Context) error
		body   string
	}{
		{"jobs", func(c *Client, ctx context.Context) error { _, _, e := c.Jobs.Get(ctx, "job-id"); return e }, `{}`},
		{"licenses", func(c *Client, ctx context.Context) error { _, _, e := c.Licenses.List(ctx); return e }, `{"objects":[]}`},
		{"locations", func(c *Client, ctx context.Context) error { _, _, e := c.Locations.List(ctx); return e }, `{"objects":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := NewClient(&endpointCredentials{}, WithHTTPClient(&http.Client{Transport: retryFixtureTransport(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`[]`)), Request: r}, nil
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})}))
			if err := tc.invoke(c, shortRetryContext()); err != nil || calls.Load() != 2 {
				t.Fatalf("err=%v calls=%d", err, calls.Load())
			}
		})
	}
}
func TestReadRetryEligibilityAndFinalResponse(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		body               io.Reader
		want               int
	}{
		{"get", "GET", "profile/", nil, 2}, {"head", "HEAD", "profile/", nil, 2}, {"post", "POST", "profile/", nil, 1}, {"put", "PUT", "profile/", nil, 1}, {"patch", "PATCH", "profile/", nil, 1}, {"delete", "DELETE", "profile/", nil, 1},
		{"body", "GET", "profile/", strings.NewReader("x"), 1}, {"action", "GET", "servers/x/power/", nil, 1}, {"query-action", "GET", "profile/?action=run", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := NewClient(&endpointCredentials{}, WithHTTPClient(&http.Client{Transport: retryFixtureTransport(func(r *http.Request) (*http.Response, error) {
				n := calls.Add(1)
				status := 503
				if n > 1 {
					status = 200
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`[]`)), Request: r}, nil
			})}))
			body := tc.body
			if body != nil {
				body = io.NopCloser(body)
			}
			r, _ := http.NewRequest(tc.method, "https://zrh.cloudsigma.com/api/2.0/"+tc.path, body)
			_, _ = c.Do(shortRetryContext(), r, nil)
			if int(calls.Load()) != tc.want {
				t.Fatalf("calls %d want %d", calls.Load(), tc.want)
			}
		})
	}
}
func TestReadRetryInvalidPolicyAndRetryAfter(t *testing.T) {
	for _, raw := range []string{"0", "999999999999999999999999999999", "Wed, 21 Oct 2015 07:28:00 GMT", "not-a-date"} {
		h := make(http.Header)
		h.Set("Retry-After", raw)
		d := retryDelay(ReadRetryPolicy{BaseDelay: time.Second, MaxDelay: time.Second}, 1, h)
		if raw == "999999999999999999999999999999" && d >= 0 {
			t.Fatalf("unsafe Retry-After %q yielded %v", raw, d)
		}
	}
	if _, ok := retryPolicy(WithReadRetry(context.Background(), ReadRetryPolicy{Attempts: 0, MaxElapsed: time.Second, BaseDelay: time.Millisecond, MaxDelay: time.Second})); ok {
		t.Fatal("invalid policy accepted")
	}
}
func TestReadRetryCancellationDuringWait(t *testing.T) {
	var calls atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		h := make(http.Header)
		h.Set("Retry-After", "0")
		return &http.Response{StatusCode: 503, Header: h, Body: io.NopCloser(strings.NewReader(`[]`)), Request: r}, nil
	})
	base, cancel := context.WithCancel(context.Background())
	ctx := WithReadRetry(base, ReadRetryPolicy{Attempts: 3, MaxElapsed: time.Second * 5, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
	go func() {
		for calls.Load() == 0 {
			time.Sleep(time.Microsecond)
		}
		cancel()
	}()
	_, err := c.Do(ctx, req, nil)
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}
func TestReadRetryTransientWhitelist(t *testing.T) {
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.New("permanent"), &url.Error{Op: "Get", URL: "safe", Err: context.Canceled}} {
		if transientReadError(err) {
			t.Fatalf("retrying %v", err)
		}
	}
	if !transientReadError(&net.DNSError{IsTimeout: true}) {
		t.Fatal("timeout not transient")
	}
}
