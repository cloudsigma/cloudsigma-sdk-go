package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type usageBoundaryBody struct {
	text                 string
	calls, total, closed int
	finish               error
	cancel               context.CancelFunc
}

func (b *usageBoundaryBody) Read(p []byte) (int, error) {
	b.calls++
	if b.cancel != nil {
		b.cancel()
	}
	n := copy(p, b.text)
	b.total += n
	b.text = b.text[n:]
	if len(b.text) == 0 {
		return n, b.finish
	}
	return n, nil
}
func (b *usageBoundaryBody) Close() error { b.closed++; return nil }
func usageBoundaryOptions() UsageListOptions {
	return UsageListOptions{PollTimeGT: "2024-02-29", PollTimeLT: "2024-03-01"}
}

func TestUsagePublicLimitWithFinalEOF(t *testing.T) {
	for _, extra := range []int{0, 1, 100} {
		valid := `{"meta":{},"objects":[]}`
		body := &usageBoundaryBody{text: valid + strings.Repeat(" ", usageMaxResponseBytes-len(valid)+extra), finish: io.EOF}
		sends := 0
		client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			sends++
			return &http.Response{Request: req, StatusCode: 200, Header: make(http.Header), Body: body, ContentLength: -1}, nil
		})}))
		obj, _, err := client.Usage().ListRaw(context.Background(), usageBoundaryOptions())
		if (extra == 0) != (err == nil && obj != nil) || extra > 0 && err == nil || body.total > usageMaxResponseBytes+1 || body.closed != 1 || sends != 1 {
			t.Errorf("extra=%d accepted=%t bytes=%d closed=%d sends=%d", extra, err == nil, body.total, body.closed, sends)
		}
	}
}
func TestUsageNoRedirectCookiesOrBody(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	body := &usageBoundaryBody{text: `[{"error_message":"private"}]`, finish: io.EOF}
	sends, callbacks := 0, 0
	client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }, Transport: usageRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		sends++
		h := make(http.Header)
		h.Set("Location", "https://bad%2fprivate.invalid/x")
		h.Add("Set-Cookie", "unexpected=1; Path=/")
		h.Set("X-Request-ID", "reference")
		return &http.Response{Request: req, StatusCode: 302, Header: h, Body: body}, nil
	})}))
	value, resp, err := client.Usage().ListRaw(context.Background(), usageBoundaryOptions())
	origin, _ := url.Parse("https://zrh.cloudsigma.com/api/2.0/usage/")
	if value != nil || err == nil || resp == nil || resp.StatusCode != 302 || resp.RequestID != "reference" || resp.Header.Get("Location") != "" || len(jar.Cookies(origin)) != 0 || callbacks != 0 || sends != 1 || body.calls != 0 || body.closed != 1 || strings.Contains(err.Error(), "private") {
		t.Fatalf("redirect result err=%T reads=%d closes=%d cookies=%d sends=%d", err, body.calls, body.closed, len(jar.Cookies(origin)), sends)
	}
}
func TestUsageCancellationOnFinalRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body := &usageBoundaryBody{text: `{"meta":{},"objects":[]}`, finish: io.EOF, cancel: cancel}
	client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{Request: req, StatusCode: 200, Header: make(http.Header), Body: body}, nil
	})}))
	page, _, err := client.Usage().ListRaw(ctx, usageBoundaryOptions())
	if !errors.Is(err, context.Canceled) || page != nil || body.closed != 1 {
		t.Errorf("cancellation err=%T closed=%d", err, body.closed)
	}
}
func TestUsageNoNilContextOrOrphan(t *testing.T) {
	body := &usageBoundaryBody{finish: io.EOF}
	sentinel := errors.New("read unavailable")
	calls := 0
	client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: body, Request: r}, sentinel
	})}))
	_, _, err := client.Usage().ListRaw(context.Background(), usageBoundaryOptions())
	if !errors.Is(err, sentinel) || body.closed != 1 || calls != 1 {
		t.Errorf("err=%T sends=%d closes=%d", err, calls, body.closed)
	}
	defer func() {
		if recover() != nil {
			t.Error("nil context panicked")
		}
	}()
	var missing context.Context
	if _, _, err = client.Usage().ListRaw(missing, usageBoundaryOptions()); err == nil || calls != 1 {
		t.Fatal("nil context not rejected")
	}
}
func TestUsagePositiveLimitAndConcurrentOwnership(t *testing.T) {
	const fixture = `{"meta":{"next":"https://ignored.invalid/"},"objects":[{"amount":"0.0000000000001","token":1e400}]}`
	client := NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/prefix/api/2.0/"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.RequestURI() != "/prefix/api/2.0/usage/?limit=1500&poll_time__gt=2024-02-29&poll_time__lt=2024-03-01" || r.Body != nil && r.Body != http.NoBody {
			t.Error("unexpected request")
		}
		return &http.Response{Request: r, StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(fixture))}, nil
	})}))
	opts := usageBoundaryOptions()
	limit := 1500
	opts.Limit = &limit
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, _, e := client.Usage().ListRaw(context.Background(), opts)
			if e != nil || p == nil || string((*p)["objects"]) != `[{"amount":"0.0000000000001","token":1e400}]` {
				t.Error("did not preserve amounts or tokens")
				return
			}
			(*p)["objects"][0] = 'x'
		}()
	}
	wg.Wait()
	if limit != 1500 {
		t.Fatal("caller option mutated")
	}
}
