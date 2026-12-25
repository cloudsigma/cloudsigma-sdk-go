package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func retryResponse(r *http.Request, status int, payload string, closed *atomic.Int32) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Request: r,
		Body: countedBody{Reader: strings.NewReader(payload), closed: closed}}
}

func TestReadRetryOneShotSelectors(t *testing.T) {
	for _, tc := range []struct{ path, override string }{
		{"servers/id/action/?do=start", ""}, {"servers/id/action/", ""}, {"servers/id/%61ction/", ""},
		{"profile/?do=change", ""}, {"profile/?%64o=change", ""}, {"profile/?do=go;bad=1", ""},
		{"accounts/action/?do=login", ""}, {"drives/upload/", ""}, {"drives/id/download/", ""},
		{"profile/", "X-HTTP-Method"}, {"profile/", "X-Method-Override"}, {"profile/", "x-http-method-override"},
	} {
		t.Run(tc.path+tc.override, func(t *testing.T) {
			var calls, closed atomic.Int32
			c, _ := retryClient(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return retryResponse(r, 503, `[]`, &closed), nil
			})
			req, err := c.NewRequest(http.MethodGet, tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.override != "" {
				req.Header[tc.override] = []string{"POST"}
			}
			resp, err := c.Do(shortRetryContext(), req, nil)
			if err == nil || resp == nil || calls.Load() != 1 || closed.Load() != 1 {
				t.Fatalf("calls=%d closes=%d, expected one of each", calls.Load(), closed.Load())
			}
		})
	}
}

func TestReadRetryInvalidNestedPolicyIsNotInherited(t *testing.T) {
	var calls, closed atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return retryResponse(r, 503, `[]`, &closed), nil
	})
	for _, ctx := range []context.Context{context.Background(), shortRetryContext()} {
		resp, err := c.Do(WithReadRetry(ctx, ReadRetryPolicy{}), req, nil)
		if resp != nil || err == nil || calls.Load() != 0 {
			t.Fatalf("invalid options must fail before dispatch: %d calls", calls.Load())
		}
	}
}

func TestReadRetryAfterDoesNotOverrideBudget(t *testing.T) {
	for _, v := range []string{"2", "18446744073709551616", "invalid", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)} {
		h := make(http.Header)
		h.Set("Retry-After", v)
		if retryDelay(ReadRetryPolicy{BaseDelay: time.Millisecond, MaxDelay: time.Second}, 1, h) >= 0 {
			t.Errorf("cannot honor Retry-After %s within max delay", v)
		}
	}
	var calls, closed atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		res := retryResponse(r, 429, `[]`, &closed)
		res.Header.Set("Retry-After", "2")
		res.Header.Set("X-Request-ID", "last")
		return res, nil
	})
	parent, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	p := ReadRetryPolicy{Attempts: 2, BaseDelay: time.Millisecond, MaxDelay: 3 * time.Second, MaxElapsed: 10 * time.Second}
	resp, err := c.Do(WithReadRetry(parent, p), req, nil)
	var api *ErrorResponse
	if !errors.As(err, &api) || resp == nil || resp.StatusCode != 429 || resp.RequestID != "last" || parent.Err() != nil || calls.Load() != 1 || closed.Load() != 1 {
		t.Fatal("must return original HTTP error when parent deadline precludes waiting")
	}
}

func TestReadRetryNoAmbiguousWrites(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE", "START", "CLONE"} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int32
			c, _ := retryClient(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return nil, io.ErrUnexpectedEOF })
			ctx := shortRetryContext()
			var err error
			switch method {
			case "START":
				_, _, err = c.Servers.Start(ctx, "test-id")
			case "CLONE":
				_, _, err = c.Servers.Clone(ctx, "test-id", nil)
			default:
				req, e := c.NewRequest(method, "profile/", nil)
				if e != nil {
					t.Fatal(e)
				}
				req.Header.Set("Idempotency-Key", "synthetic")
				_, err = c.Do(ctx, req, nil)
			}
			if err == nil || calls.Load() != 1 {
				t.Fatalf("err=%T calls=%d", err, calls.Load())
			}
		})
	}
}

func TestReadRetryAfterRedirectCannotRearm(t *testing.T) {
	var calls, closed atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			res := retryResponse(r, 302, "", &closed)
			res.Header.Set("Location", "/api/2.0/locations/")
			return res, nil
		}
		return retryResponse(r, 503, `[]`, &closed), nil
	})
	c.httpClient.CheckRedirect = func(r *http.Request, via []*http.Request) error { r.Response = nil; return nil }
	_, err := c.Do(shortRetryContext(), req, nil)
	if err == nil || calls.Load() != 2 || closed.Load() != 2 {
		t.Fatalf("expected first request and one redirect, got %d sends, %d closes", calls.Load(), closed.Load())
	}
}

func TestReadRetryNetworkAndFinalBody(t *testing.T) {
	var calls, closed atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, &net.DNSError{IsTimeout: true}
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("caller budget absent")
		}
		return retryResponse(r, 200, `{"ack":true}`, &closed), nil
	})
	var data map[string]bool
	resp, err := c.Do(shortRetryContext(), req, &data)
	if err != nil || resp == nil || !data["ack"] || calls.Load() != 2 || closed.Load() != 1 {
		t.Fatal("final success not preserved")
	}
	for _, code := range []int{400, 401, 403, 404, 409, 500, 501, 502, 503, 504, 429} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var sent, closes atomic.Int32
			cl, rq := retryClient(t, func(r *http.Request) (*http.Response, error) {
				n := sent.Add(1)
				result := retryResponse(r, code, fmt.Sprintf(`[{"error_type":"%d"}]`, n), &closes)
				result.Header.Set("X-Request-ID", fmt.Sprint(n))
				return result, nil
			})
			ctx := WithErrorDetails(shortRetryContext())
			last, e := cl.Do(ctx, rq, nil)
			want := int32(1)
			if code == 429 || code == 502 || code == 503 || code == 504 {
				want = 3
			}
			if e == nil || last == nil || last.RequestID != fmt.Sprint(want) || sent.Load() != want || closes.Load() != want || ErrorDetailsFromContext(ctx) == nil || !strings.Contains(string(ErrorDetailsFromContext(ctx).RawBody()), fmt.Sprint(want)) {
				t.Fatalf("status=%d sends=%d closes=%d", code, sent.Load(), closes.Load())
			}
		})
	}
}

// A successful response must remain usable while decoding. The operation, not
// the round trip wrapper, owns its cancellation and closes the final body.
type retryReadFunc func([]byte) (int, error)

func (f retryReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestReadRetryDeadlineCoversBody(t *testing.T) {
	var calls, closes atomic.Int32
	c, r := retryClient(t, func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		body := retryReadFunc(func([]byte) (int, error) {
			select {
			case <-req.Context().Done():
				return 0, req.Context().Err()
			case <-time.After(2 * time.Second):
				return 0, errors.New("request context did not bound the body")
			}
		})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: countedBody{body, &closes}, Request: req}, nil
	})
	ctx := WithReadRetry(context.Background(), ReadRetryPolicy{Attempts: 2, MaxElapsed: 100 * time.Millisecond, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
	var value any
	_, err := c.Do(ctx, r, &value)
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 || closes.Load() != 1 || ctx.Err() != nil {
		t.Fatalf("err=%v calls=%d closes=%d", err, calls.Load(), closes.Load())
	}
}

func TestReadRetryNoRetryAfterConsumptionOrForStreams(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		code      int
		dst       any
	}{
		{"partial", `{"value":`, 200, new(map[string]any)}, {"malformed", "<bad>", 200, new(map[string]any)},
		{"writer", `[]`, 503, io.Discard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n, closed atomic.Int32
			c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
				n.Add(1)
				return retryResponse(r, tc.code, tc.raw, &closed), nil
			})
			if _, err := c.Do(shortRetryContext(), req, tc.dst); err == nil || n.Load() != 1 || closed.Load() != 1 {
				t.Fatalf("err=%v, calls=%d closes=%d", err, n.Load(), closed.Load())
			}
		})
	}
}

func TestReadRetryHeaderFloorsAndJitter(t *testing.T) {
	p := ReadRetryPolicy{Attempts: 5, BaseDelay: time.Millisecond, MaxDelay: 10 * time.Second, MaxElapsed: time.Minute}
	for _, tc := range []struct {
		raw      []string
		min, max time.Duration
		stop     bool
	}{
		{[]string{"0"}, 500 * time.Microsecond, time.Millisecond, false},
		{[]string{"3"}, 3 * time.Second, 3 * time.Second, false},
		{[]string{time.Now().Add(7 * time.Second).UTC().Format(http.TimeFormat)}, 4 * time.Second, 7 * time.Second, false},
		{[]string{"0", "5"}, 0, 0, true}, {[]string{""}, 0, 0, true}, {[]string{"-4"}, 0, 0, true},
		{[]string{"18446744073709551616"}, 0, 0, true},
	} {
		h := make(http.Header)
		for _, x := range tc.raw {
			h.Add("Retry-After", x)
		}
		got := retryDelay(p, 1, h)
		if (tc.stop && got >= 0) || (!tc.stop && (got < tc.min || got > tc.max)) {
			t.Errorf("delay %s for %q", got, tc.raw)
		}
	}
	p.MaxDelay = 3 * time.Millisecond
	for i, cap := range []time.Duration{time.Millisecond, 2 * time.Millisecond, 3 * time.Millisecond, 3 * time.Millisecond} {
		if got := retryDelay(p, i+1, nil); got < cap/2 || got > cap {
			t.Errorf("attempt %d jitter=%s", i+1, got)
		}
	}
}

func TestReadRetryAmbiguousTransportClosesAndStops(t *testing.T) {
	var calls, closes atomic.Int32
	c, req := retryClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return retryResponse(r, 503, `[]`, &closes), io.ErrUnexpectedEOF
	})
	_, err := c.Do(shortRetryContext(), req, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) || calls.Load() != 1 || closes.Load() != 1 {
		t.Fatalf("err=%v calls=%d closes=%d", err, calls.Load(), closes.Load())
	}
}

func TestReadRetryConcurrentPoliciesAndHeaderOwnership(t *testing.T) {
	const workers = 12
	var calls, closes atomic.Int32
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: retryFixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("X-Canary") != "initial" {
			t.Error("caller header mutated across attempts")
		}
		r.Header.Set("X-Canary", "transport-local")
		return retryResponse(r, 503, `[]`, &closes), nil
	})}))
	done := make(chan struct{}, workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			req, err := c.NewRequest("GET", "jobs/", nil)
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("X-Canary", "initial")
			_, err = c.Do(shortRetryContext(), req, nil)
			if err == nil || req.Header.Get("X-Canary") != "initial" {
				t.Error("unexpected success or caller header mutation")
			}
		}()
	}
	for i := 0; i < workers; i++ {
		<-done
	}
	if calls.Load() != 3*workers || closes.Load() != 3*workers {
		t.Fatalf("calls=%d closes=%d", calls.Load(), closes.Load())
	}
}
