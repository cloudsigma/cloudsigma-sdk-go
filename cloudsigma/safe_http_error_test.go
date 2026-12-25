package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type safeRoundTripper func(*http.Request) (*http.Response, error)

func (f safeRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type safeBody struct {
	r      io.Reader
	closes int
}

func (b *safeBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *safeBody) Close() error               { b.closes++; return nil }

type endlessReader struct{ read int }

type countedReader struct{ remaining, total int }

func (r *countedReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if n > r.remaining {
		n = r.remaining
	}
	r.remaining -= n
	r.total += n
	return n, nil
}

func (r *endlessReader) Read(p []byte) (int, error) {
	r.read += len(p)
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

type dataErrorReader struct{ done bool }

func (r *dataErrorReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	copy(p, "secret-part")
	return len("secret-part"), errors.New("reader secret")
}

func safeClient(status int, body io.Reader, calls *int) (*Client, *safeBody) {
	owned := &safeBody{r: body}
	c := NewClient(NewTokenCredentialsProvider("token"), WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
		*calls++
		return &http.Response{StatusCode: status, Header: http.Header{"X-Request-Id": []string{"request-secret"}}, Body: owned, Request: r}, nil
	})}))
	c.baseURL, _ = url.Parse("https://safe.invalid/api/2.0/")
	return c, owned
}

func TestSafeHTTPErrorStatusesAndRedaction(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 429, 500, 503, 599} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			body := `[{"error_message":"body-secret","error_type":"hostile"}]`
			c, owned := safeClient(status, strings.NewReader(body), &calls)
			req, _ := c.NewRequest(http.MethodPost, "mutate?query-secret=yes", map[string]string{"request-secret": "value"})
			ctx := WithErrorDetails(context.Background())
			resp, err := c.Do(ctx, req, nil)
			var safe *SafeHTTPError
			if !errors.As(err, &safe) || safe.StatusCode() != status || !errors.Is(err, ErrSafeHTTPStatus) {
				t.Fatalf("error=%T %v", err, err)
			}
			if resp.RequestID != "request-secret" || calls != 1 || owned.closes != 1 {
				t.Fatalf("resp=%v calls=%d closes=%d", resp.RequestID, calls, owned.closes)
			}
			for _, rendered := range []string{fmt.Sprintf("%s", err), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err)} {
				if strings.Contains(rendered, "secret") || strings.Contains(rendered, "hostile") || !strings.Contains(rendered, fmt.Sprint(status)) {
					t.Fatalf("unsafe rendering %q", rendered)
				}
			}
			details := ErrorDetailsFromContext(ctx)
			if details == nil || string(details.RawBody()) != body {
				t.Fatalf("explicit capture=%v", details)
			}
			copyBody := details.RawBody()
			copyBody[0] = 'X'
			if string(details.RawBody()) != body {
				t.Fatal("capture aliases caller buffer")
			}
		})
	}
}

func TestSafeHTTPErrorBodyBoundsAndReadFailures(t *testing.T) {
	counted := &countedReader{remaining: SafeHTTPErrorBodyLimit + 100}
	_, _, overflow := readSafeErrorBody(counted)
	if !overflow || counted.total != SafeHTTPErrorBodyLimit+1 {
		t.Fatalf("read %d bytes, overflow=%v", counted.total, overflow)
	}
	for _, tc := range []struct {
		name     string
		reader   io.Reader
		overflow bool
		readErr  bool
	}{
		{"exact", strings.NewReader(strings.Repeat("a", SafeHTTPErrorBodyLimit)), false, false},
		{"over", strings.NewReader(strings.Repeat("b", SafeHTTPErrorBodyLimit+50)), true, false},
		{"endless", &endlessReader{}, true, false},
		{"partial", &dataErrorReader{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err, over := readSafeErrorBody(tc.reader)
			if len(b) > SafeHTTPErrorBodyLimit || over != tc.overflow || (err != nil) != tc.readErr {
				t.Fatalf("len=%d err=%v over=%v", len(b), err, over)
			}
			if tc.name == "endless" && len(b) != SafeHTTPErrorBodyLimit {
				t.Fatalf("unbounded read length %d", len(b))
			}
		})
	}
	calls := 0
	c, _ := safeClient(503, &dataErrorReader{}, &calls)
	req, _ := c.NewRequest("GET", ".", nil)
	ctx := WithErrorDetails(context.Background())
	_, err := c.Do(ctx, req, nil)
	if !errors.Is(err, ErrSafeHTTPStatus) {
		t.Fatal(err)
	}
	if ErrorDetailsFromContext(ctx).ReadError() == nil {
		t.Fatal("missing incomplete capture marker")
	}
}

func TestSafeHTTPErrorCanceledCapture(t *testing.T) {
	calls := 0
	c, _ := safeClient(500, strings.NewReader("payload"), &calls)
	req, _ := c.NewRequest("GET", ".", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ctx = WithErrorDetails(ctx)
	_, err := c.Do(ctx, req, nil)
	if !errors.Is(err, ErrSafeHTTPStatus) {
		t.Fatalf("status error lost: %v", err)
	}
	if details := ErrorDetailsFromContext(ctx); details == nil || details.ReadError() == nil {
		t.Fatal("canceled capture not marked incomplete")
	}
}

func TestSafeHTTPErrorNonconformingAndSuccess(t *testing.T) {
	for _, body := range []string{"", "null", `"string-secret"`, "not-json", "{"} {
		calls := 0
		c, _ := safeClient(403, strings.NewReader(body), &calls)
		req, _ := c.NewRequest("GET", ".", nil)
		_, err := c.Do(context.Background(), req, nil)
		if !errors.Is(err, ErrSafeHTTPStatus) {
			t.Fatalf("body %q: %v", body, err)
		}
	}
	calls := 0
	c, _ := safeClient(200, strings.NewReader(`{"ok":true}`), &calls)
	req, _ := c.NewRequest("GET", ".", nil)
	var v struct {
		OK bool `json:"ok"`
	}
	if _, err := c.Do(context.Background(), req, &v); err != nil || !v.OK || calls != 1 {
		t.Fatalf("success=%+v %v", v, err)
	}
}

func TestSafeHTTPErrorConcurrent(t *testing.T) {
	calls := 0
	var mu sync.Mutex
	c := NewClient(NewTokenCredentialsProvider("token"), WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("private")), Request: r}, nil
	})}))
	c.baseURL, _ = url.Parse("https://safe.invalid/api/2.0/")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := c.NewRequest("GET", ".", nil)
			_, err := c.Do(context.Background(), req, nil)
			if !errors.Is(err, ErrSafeHTTPStatus) {
				t.Errorf("%v", err)
			}
		}()
	}
	wg.Wait()
	if calls != 32 {
		t.Fatalf("dispatches=%d", calls)
	}
}
