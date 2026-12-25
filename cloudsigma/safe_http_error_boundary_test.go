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
	"time"
)

type boundaryReader func([]byte) (int, error)

func (r boundaryReader) Read(p []byte) (int, error) { return r(p) }

type boundaryWire struct {
	status, calls, closes int
	method, uri, body     string
}
type boundaryBody struct {
	io.Reader
	w *boundaryWire
}

func (b *boundaryBody) Close() error { b.w.closes++; return nil }

type boundaryTransport struct{ w *boundaryWire }

func (tr boundaryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.w.calls++
	tr.w.method = req.Method
	tr.w.uri = req.URL.RequestURI()
	if req.Body != nil {
		p, _ := io.ReadAll(req.Body)
		tr.w.body = string(p)
	}
	return &http.Response{StatusCode: tr.w.status, Header: make(http.Header), Body: &boundaryBody{strings.NewReader("response-secret"), tr.w}, Request: req}, nil
}
func boundaryClient(w *boundaryWire) *Client {
	c := NewClient(NewTokenCredentialsProvider("token"), WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: boundaryTransport{w}}))
	c.baseURL, _ = url.Parse("https://safe.invalid/api/2.0/")
	return c
}

func TestSafeHTTPErrorBoundaryPublicDoAndCombinedCauses(t *testing.T) {
	for _, size := range []int{SafeHTTPErrorBodyLimit, SafeHTTPErrorBodyLimit + 1} {
		c := NewClient(nil, WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(strings.Repeat("x", size))), Request: r}, nil
		})}))
		c.baseURL, _ = url.Parse("https://safe.invalid/")
		req, _ := http.NewRequest("GET", "https://safe.invalid/", nil)
		ctx := WithErrorDetails(context.Background())
		_, err := c.Do(ctx, req, nil)
		if !errors.Is(err, ErrSafeHTTPStatus) {
			t.Fatal(err)
		}
		d := ErrorDetailsFromContext(ctx)
		if d == nil || len(d.RawBody()) != min(size, SafeHTTPErrorBodyLimit) {
			t.Fatalf("size=%d capture=%v", size, d)
		}
		if (size > SafeHTTPErrorBodyLimit) != errors.Is(err, ErrSafeHTTPBodyTooLarge) {
			t.Fatalf("size=%d overflow classification %v", size, err)
		}
	}
	readerSentinel := errors.New("private-reader-sentinel")
	c := NewClient(NewTokenCredentialsProvider("token"), WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: &safeBody{r: boundaryReader(func(p []byte) (int, error) {
			for i := range p {
				p[i] = 'x'
			}
			if len(p) == 1 {
				return len(p), readerSentinel
			}
			return len(p), nil
		})}, Request: r}, nil
	})}))
	c.baseURL, _ = url.Parse("https://safe.invalid/api/2.0/")
	req, _ := c.NewRequest("GET", ".", nil)
	ctx := WithErrorDetails(context.Background())
	_, err := c.Do(ctx, req, nil)
	if !errors.Is(err, ErrSafeHTTPBodyTooLarge) || !errors.Is(ErrorDetailsFromContext(ctx).ReadError(), readerSentinel) {
		t.Fatalf("combined causes: %v / %v", err, ErrorDetailsFromContext(ctx).ReadError())
	}
	if got := strings.Count(ErrorDetailsFromContext(ctx).ReadError().Error(), ErrSafeHTTPBodyTooLarge.Error()); got != 1 {
		t.Fatalf("overflow sentinel occurrences=%d", got)
	}
	if len(ErrorDetailsFromContext(ctx).RawBody()) != SafeHTTPErrorBodyLimit {
		t.Fatal("capture not bounded")
	}
}

type stalledBody struct {
	entered chan struct{}
	unblock chan struct{}
}

func (b *stalledBody) Read([]byte) (int, error) {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	<-b.unblock
	return 0, io.EOF
}
func (b *stalledBody) Close() error { return nil }
func TestSafeHTTPErrorCooperativeBlockingCancellation(t *testing.T) {
	body := &stalledBody{entered: make(chan struct{}, 1), unblock: make(chan struct{})}
	c := NewClient(nil, WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Header: make(http.Header), Body: body, Request: r}, nil
	})}))
	c.baseURL, _ = url.Parse("https://safe.invalid/")
	req, _ := http.NewRequest("GET", "https://safe.invalid/", nil)
	ctx, cancel := context.WithCancel(context.Background())
	ctx = WithErrorDetails(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = c.Do(ctx, req, nil) }()
	select {
	case <-body.entered:
	case <-time.After(time.Second):
		t.Fatal("reader did not enter")
	}
	cancel()
	close(body.unblock)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cooperative reader did not unblock")
	}
	if d := ErrorDetailsFromContext(ctx); d == nil || d.ReadError() == nil || !errors.Is(d.ReadError(), context.Canceled) {
		t.Fatalf("capture cancellation: %+v", d)
	}
}
func TestSafeHTTPErrorStalledReaderBounded(t *testing.T) {
	reads := 0
	_, err, over := readSafeErrorBody(boundaryReader(func([]byte) (int, error) { reads++; return 0, nil }))
	if over || !errors.Is(err, io.ErrNoProgress) || reads != 100 {
		t.Fatalf("reads=%d err=%v overflow=%v", reads, err, over)
	}
}
func TestSafeHTTPErrorConcurrentDistinctCaptures(t *testing.T) {
	var mu sync.Mutex
	n := 0
	c := NewClient(nil, WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: safeRoundTripper(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return &http.Response{StatusCode: 400, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(r.Header.Get("X-Capture"))), Request: r}, nil
	})}))
	c.baseURL, _ = url.Parse("https://safe.invalid/")
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			tag := fmt.Sprintf("capture-%d", i)
			ctx := WithErrorDetails(context.Background())
			req, _ := http.NewRequest("GET", "https://safe.invalid/", nil)
			req.Header.Set("X-Capture", tag)
			_, e := c.Do(ctx, req, nil)
			if !errors.Is(e, ErrSafeHTTPStatus) {
				t.Errorf("status: %v", e)
				return
			}
			d := ErrorDetailsFromContext(ctx)
			if d == nil || string(d.RawBody()) != tag {
				t.Errorf("capture %d: %q", i, d.RawBody())
			}
			b := d.RawBody()
			b[0] = '!'
			if string(d.RawBody()) != tag {
				t.Errorf("capture aliases storage")
			}
		}()
	}
	wg.Wait()
	if n != 24 {
		t.Fatalf("calls=%d", n)
	}
}

func TestSafeHTTPErrorGuardedServerStartRedirectOnce(t *testing.T) {
	w := &boundaryWire{status: 307}
	c := boundaryClient(w)
	_, resp, err := c.Servers.Start(context.Background(), "server-1")
	if !errors.Is(err, ErrServerPowerRedirect) || resp != nil || w.calls != 1 || w.closes != 1 || w.method != "POST" || w.uri != "/api/2.0/servers/server-1/action/?do=start" || w.body != "{}\n" {
		t.Fatalf("resp=%v err=%v wire=%+v", resp, err, w)
	}
}
