package cloudsigma

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ReadRetryPolicy opts a single Client.Do call into bounded retries for transient
// responses and pre-response network failures. Attempts includes the initial
// request. MaxElapsed covers attempts, waits, and Client.Do response consumption.
// Custom transports and bodies must honor request contexts; blocking custom I/O
// that ignores context cannot be preempted.
type ReadRetryPolicy struct {
	Attempts   int
	MaxElapsed time.Duration
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

type readRetryContextKey struct{}

// WithReadRetry returns a context enabling retries for bodyless GET/HEAD only.
// Invalid policies are ignored (the request remains a normal one-shot request).
func WithReadRetry(ctx context.Context, policy ReadRetryPolicy) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validReadRetryPolicy(policy) {
		return ctx
	}
	return context.WithValue(ctx, readRetryContextKey{}, policy)
}

func validReadRetryPolicy(p ReadRetryPolicy) bool {
	return p.Attempts >= 2 && p.Attempts <= 5 && p.MaxElapsed > 0 && p.MaxElapsed <= 2*time.Minute && p.BaseDelay > 0 && p.MaxDelay >= p.BaseDelay && p.MaxDelay <= 30*time.Second
}

func readRetryEligible(req *http.Request) bool {
	if req == nil || req.Response != nil || req.URL == nil || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
		return false
	}
	if req.Body != nil && req.Body != http.NoBody {
		return false
	}
	if req.ContentLength > 0 {
		return false
	}
	p := strings.ToLower(req.URL.EscapedPath())
	decodedPath, err := url.PathUnescape(p)
	if err != nil || strings.Contains(p, "%2f") || strings.Contains(p, "%5c") || strings.Contains(decodedPath, "..") {
		return false
	}
	if strings.Contains(p, "/auth/") || strings.Contains(p, "/login/") || strings.Contains(p, "/logout/") || strings.Contains(p, "/actions/") || strings.Contains(p, "/power/") || strings.Contains(p, "/clone/") || strings.Contains(p, "/start/") || strings.Contains(p, "/stop/") || strings.Contains(p, "/resize/") || strings.Contains(p, "/create/") || strings.Contains(p, "/open/") || strings.Contains(p, "/close/") || strings.Contains(p, "/download/") || strings.Contains(p, "/export/") || strings.Contains(p, "/content/") {
		return false
	}
	if req.Header.Get("X-HTTP-Method-Override") != "" {
		return false
	}
	query := req.URL.Query()
	for key := range query {
		key = strings.ToLower(key)
		if key == "action" || key == "action_type" || key == "method" || key == "_method" {
			return false
		}
	}
	return true
}

type readRetryTransport struct {
	next   http.RoundTripper
	policy ReadRetryPolicy
}

func (t readRetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !readRetryEligible(req) {
		return t.next.RoundTrip(req)
	}
	for attempt := 1; ; attempt++ {
		resp, err := t.next.RoundTrip(req)
		if attempt >= t.policy.Attempts || req.Context().Err() != nil {
			return resp, err
		}
		if err != nil {
			if !transientReadError(err) {
				return resp, err
			}
		} else if resp == nil || !retryableStatus(resp.StatusCode) {
			return resp, err
		}
		delay := retryDelay(t.policy, attempt, nil)
		if err == nil && resp.Header != nil {
			delay = retryDelay(t.policy, attempt, resp.Header)
		}
		remaining := time.Until(readRetryDeadline(req.Context()))
		if delay < 0 || delay >= remaining {
			return resp, err
		}
		if err == nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil, req.Context().Err()
		case <-timer.C:
		}
	}
}

func retryableStatus(code int) bool { return code == 429 || code == 502 || code == 503 || code == 504 }
func transientReadError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var u *url.Error
	if errors.As(err, &u) && (errors.Is(u.Err, context.Canceled) || errors.Is(u.Err, context.DeadlineExceeded)) {
		return false
	}
	var n net.Error
	if errors.As(err, &n) {
		return n.Timeout()
	}
	return errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrUnexpectedEOF)
}

// retry deadline is installed in the context by Client.Do.
type readRetryDeadlineKey struct{}

func readRetryDeadline(ctx context.Context) time.Time {
	d, _ := ctx.Value(readRetryDeadlineKey{}).(time.Time)
	return d
}
func retryDelay(p ReadRetryPolicy, attempt int, h http.Header) time.Duration {
	capDelay := p.BaseDelay
	for i := 1; i < attempt && capDelay < p.MaxDelay; i++ {
		if capDelay > p.MaxDelay/2 {
			capDelay = p.MaxDelay
		} else {
			capDelay *= 2
		}
	}
	if capDelay > p.MaxDelay {
		capDelay = p.MaxDelay
	}
	// Full jitter in [cap/2, cap], keeping every retry bounded and non-zero.
	d := capDelay/2 + time.Duration(rand.Int63n(int64(capDelay-capDelay/2)+1))
	if h == nil {
		return d
	}
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return d
	}
	var floor time.Duration
	if seconds, err := strconv.ParseUint(raw, 10, 64); err == nil {
		if seconds > uint64((2*time.Minute)/time.Second) {
			return -1
		}
		floor = time.Duration(seconds) * time.Second
	} else if when, err := http.ParseTime(raw); err == nil {
		floor = time.Until(when)
		if floor < 0 {
			floor = 0
		}
		if floor > 2*time.Minute {
			return -1
		}
	} else {
		return -1
	}
	if floor > d {
		return floor
	}
	return d
}

func retryContext(ctx context.Context, p ReadRetryPolicy) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(p.MaxElapsed)
	child, cancel := context.WithDeadline(ctx, deadline)
	return context.WithValue(child, readRetryDeadlineKey{}, deadline), cancel
}

func retryPolicy(ctx context.Context) (ReadRetryPolicy, bool) {
	p, ok := ctx.Value(readRetryContextKey{}).(ReadRetryPolicy)
	return p, ok && validReadRetryPolicy(p)
}
