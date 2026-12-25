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
	"sync/atomic"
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

// ErrInvalidReadRetryPolicy is returned by Client.Do before sending an
// operation when an explicitly supplied policy is out of bounds.
var ErrInvalidReadRetryPolicy = errors.New("cloudsigma-sdk-go: invalid read retry policy")

// WithReadRetry associates a read policy with ctx. An invalid policy masks any
// previous policy and makes Client.Do fail before dispatch. Use a context with a
// shorter deadline if the whole operation has less time remaining.
func WithReadRetry(ctx context.Context, policy ReadRetryPolicy) context.Context {
	return context.WithValue(ctx, readRetryContextKey{}, policy)
}

func validReadRetryPolicy(p ReadRetryPolicy) bool {
	return p.Attempts >= 2 && p.Attempts <= 5 && p.MaxElapsed > 0 && p.MaxElapsed <= 2*time.Minute &&
		p.BaseDelay > 0 && p.MaxDelay >= p.BaseDelay && p.MaxDelay <= 30*time.Second
}

func retryPolicy(ctx context.Context) (ReadRetryPolicy, bool) {
	p, present := ctx.Value(readRetryContextKey{}).(ReadRetryPolicy)
	return p, present && validReadRetryPolicy(p)
}

// Limit retry admission to known read paths, not arbitrary incoming URLs.
// New endpoints remain single-shot until their read semantics are reviewed.
func (c *Client) readRetryEligible(req *http.Request) bool {
	if req == nil || req.Response != nil || req.URL == nil || c.baseURL == nil ||
		(req.Method != http.MethodGet && req.Method != http.MethodHead) ||
		(req.Body != nil && req.Body != http.NoBody) || req.ContentLength != 0 ||
		len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 {
		return false
	}
	for key := range req.Header {
		switch strings.ToLower(key) {
		case "x-http-method-override", "x-http-method", "x-method-override", "range", "upgrade", "if-range":
			return false
		}
	}
	if req.URL.RawPath != "" || req.URL.EscapedPath() != req.URL.Path ||
		!strings.HasPrefix(req.URL.Path, c.baseURL.Path) || !strings.HasSuffix(req.URL.Path, "/") {
		return false
	}
	path := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, c.baseURL.Path), "/")
	resource, id, _ := strings.Cut(path, "/")
	switch resource {
	case "acls", "backupschedulers", "bservers", "drives", "driveusers", "ips", "jobs", "keypairs", "libdrives", "pubkeys", "remotesnapshots", "servers", "snapshots", "tags", "vlans":
		if strings.Contains(path, "/") && !retryReadSegment(id) {
			return false
		}
	case "balance", "burstusage", "capabilities", "currentusage", "dailyburstusage", "discount", "global_context", "groupedsubscriptions", "ledger", "licenses", "locations", "logs", "notification_contacts", "notification_preferences", "pricing", "profile", "subscriptions", "usage", "vmware_servers":
		if resource != path {
			return false
		}
	default:
		return false
	}
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		switch strings.ToLower(key) {
		case "do", "action", "action_type", "method", "_method", "operation", "upload", "download", "export":
			return false
		}
	}
	return true
}

func retryReadSegment(id string) bool {
	switch strings.ToLower(id) {
	case "", "action", "actions", "auth", "login", "logout", "download", "upload", "export", "content", "power", "clone", "resize", "start", "stop", "create", "close", "open":
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

// The wrapper belongs to one Client.Do. Only the first dispatch is eligible;
// later redirect hops must not re-arm it, even if a callback edits req.Response.
type readRetryTransport struct {
	next    http.RoundTripper
	policy  ReadRetryPolicy
	started atomic.Bool
}

func (t *readRetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.started.Swap(true) || req.Response != nil {
		return t.next.RoundTrip(req)
	}
	ctx := req.Context()
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return t.next.RoundTrip(req)
	}
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, context.DeadlineExceeded
		}
		// Clone before handing the request to a transport that may still read
		// its headers asynchronously. Every dispatch passes the origin guard.
		resp, err := t.next.RoundTrip(req.Clone(ctx))
		if err != nil && resp != nil {
			// A non-conforming transport delivered an ambiguous response.
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
			return nil, err
		}
		if attempt >= t.policy.Attempts || ctx.Err() != nil {
			return resp, err
		}
		var headers http.Header
		if err != nil {
			if !transientReadError(err) {
				return nil, err
			}
		} else {
			if resp == nil || !retryableStatus(resp.StatusCode) {
				return resp, nil
			}
			headers = resp.Header
		}
		delay := retryDelay(t.policy, attempt, headers)
		if delay < 0 || delay >= time.Until(deadline) {
			return resp, err
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err := waitReadRetry(ctx, delay); err != nil {
			return nil, err
		}
	}
}

func waitReadRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func retryableStatus(code int) bool { return code == 429 || code == 502 || code == 503 || code == 504 }

func transientReadError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var n net.Error
	if errors.As(err, &n) {
		return n.Timeout()
	}
	return errors.Is(err, io.ErrUnexpectedEOF)
}

func retryDelay(p ReadRetryPolicy, attempt int, h http.Header) time.Duration {
	capDelay := p.BaseDelay
	for i := 1; i < attempt && capDelay < p.MaxDelay; i++ {
		capDelay = min(capDelay*2, p.MaxDelay)
	}
	// Equal jitter, with a positive minimum even for a one-nanosecond base.
	delay := capDelay - time.Duration(rand.Int63n(int64(capDelay/2)+1))
	hints := h.Values("Retry-After")
	if len(hints) == 0 {
		return delay
	}
	if len(hints) != 1 {
		return -1
	}
	raw := strings.TrimSpace(hints[0])
	var floor time.Duration
	if len(raw) > 0 && raw[0] >= '0' && raw[0] <= '9' {
		// The HTTP grammar is decimal digits only. A signed, narrow parse
		// leaves ample headroom for conversion to nanoseconds, even before
		// the configured (at most 30 s) delay ceiling is applied.
		seconds, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || seconds > int64(p.MaxDelay/time.Second) {
			return -1
		}
		floor = time.Duration(seconds) * time.Second
	} else if when, err := http.ParseTime(raw); err == nil {
		floor = time.Until(when)
	} else {
		return -1
	}
	if floor > p.MaxDelay {
		return -1
	}
	return max(delay, floor)
}
