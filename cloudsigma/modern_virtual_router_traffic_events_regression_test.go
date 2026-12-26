package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync/atomic"
	"testing"
)

type trafficEventsRegressionBody struct {
	read   func([]byte) (int, error)
	closes int
}

func (b *trafficEventsRegressionBody) Read(p []byte) (int, error) { return b.read(p) }
func (b *trafficEventsRegressionBody) Close() error               { b.closes++; return nil }

type trafficEventsRegressionTransport struct {
	calls atomic.Int32
	fn    func(*http.Request) (*http.Response, error)
}

func (tr *trafficEventsRegressionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.calls.Add(1)
	return tr.fn(r)
}

type trafficEventsRegressionPhaseContext struct {
	context.Context
	cancel context.CancelFunc
	after  atomic.Bool
	checks atomic.Int32
}

func (c *trafficEventsRegressionPhaseContext) Done() <-chan struct{} {
	if c.after.Load() && c.checks.Add(1) == 2 {
		c.cancel()
	}
	return c.Context.Done()
}

func trafficEventsRegressionResponse(r *http.Request, status int, body io.ReadCloser, h http.Header) *http.Response {
	return &http.Response{StatusCode: status, Header: h, Body: body, Request: r}
}

func TestModernTrafficEventsRegressionCancelDuringParse(t *testing.T) {
	for _, format := range []string{"csv", "ndjson"} {
		t.Run(format, func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &trafficEventsRegressionPhaseContext{Context: base, cancel: cancel}
			media, data := "text/csv", strings.Repeat("a,b\n", 128)
			if format == "ndjson" {
				media, data = "application/x-ndjson", strings.Repeat(`{"x":1}`+"\n", 128)
			}
			body := &trafficEventsRegressionBody{read: strings.NewReader(data).Read}
			tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
				return trafficEventsRegressionResponse(r, 200, &trafficEventsRegressionCloseBody{trafficEventsRegressionBody: body, afterClose: func() { ctx.after.Store(true) }}, http.Header{"Content-Type": {media}}), nil
			}}
			client := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr}))
			page, _, err := client.ModernVirtualRouters().TrafficEventsRaw(ctx, "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 200, Format: format})
			if page != nil || !errors.Is(err, context.Canceled) || tr.calls.Load() != 1 || body.closes != 1 || ctx.checks.Load() < 2 {
				t.Fatalf("page=%v err=%v calls=%d closes=%d checks=%d", page, err, tr.calls.Load(), body.closes, ctx.checks.Load())
			}
		})
	}
}

type trafficEventsRegressionCloseBody struct {
	*trafficEventsRegressionBody
	afterClose func()
}

func (b *trafficEventsRegressionCloseBody) Close() error {
	err := b.trafficEventsRegressionBody.Close()
	b.afterClose()
	return err
}

type trafficEventsRegressionCancelCredentials struct{ cancel context.CancelFunc }

func (p trafficEventsRegressionCancelCredentials) Retrieve() (Credentials, error) {
	p.cancel()
	return Credentials{}, errors.New("synthetic provider diagnostic")
}

func TestModernTrafficEventsRegressionCredentialCancelError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := &trafficEventsRegressionTransport{fn: func(*http.Request) (*http.Response, error) {
		t.Fatal("canceled credential retrieval dispatched")
		return nil, nil
	}}
	client := NewClient(trafficEventsRegressionCancelCredentials{cancel}, WithHTTPClient(&http.Client{Transport: tr}))
	_, _, err := client.ModernVirtualRouters().TrafficEventsRaw(ctx, "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if !errors.Is(err, context.Canceled) || tr.calls.Load() != 0 || strings.Contains(err.Error(), "synthetic provider") {
		t.Fatalf("err=%v calls=%d", err, tr.calls.Load())
	}
}

func TestModernTrafficEventsRegressionFramingAndEncoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		head http.Header
		data string
		auto bool
	}{
		{"mixed-case-conflicting-content-type", http.Header{"cOnTeNt-TyPe": {"application/json", "text/plain"}}, `{}`, false},
		{"uncompressed", http.Header{"Content-Type": {"application/json"}}, `{}`, true},
		{"encoded", http.Header{"Content-Type": {"application/json"}, "cOnTeNt-EnCoDiNg": {"identity"}}, `{}`, false},
		{"null-boolean", http.Header{"Content-Type": {"application/json"}}, `{"has_more":null}`, false},
		{"bad-ndjson-tail", http.Header{"Content-Type": {"application/x-ndjson"}}, "{\"ok\":true}\n{broken", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := "json"
			if strings.Contains(tc.name, "ndjson") {
				format = "ndjson"
			}
			body := &trafficEventsRegressionBody{read: strings.NewReader(tc.data).Read}
			tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
				resp := trafficEventsRegressionResponse(r, 200, body, tc.head)
				resp.Uncompressed = tc.auto
				return resp, nil
			}}
			page, _, err := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: format})
			if page != nil || err == nil || tr.calls.Load() != 1 || body.closes != 1 {
				t.Fatalf("page=%v err=%v calls=%d closes=%d", page, err, tr.calls.Load(), body.closes)
			}
		})
	}
	long := `{"x":"` + strings.Repeat("a", 70<<10) + `"}`
	body := &trafficEventsRegressionBody{read: strings.NewReader(long).Read}
	tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficEventsRegressionResponse(r, 200, body, http.Header{"Content-Type": {"application/x-ndjson"}}), nil
	}}
	page, _, err := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "ndjson"})
	if err != nil || page == nil || string(page.Data) != long || body.closes != 1 {
		t.Fatalf("large NDJSON failed: err=%v page=%v closes=%d", err, page != nil, body.closes)
	}
}

func TestModernTrafficEventsRegressionSafeFailures(t *testing.T) {
	for _, transportError := range []bool{false, true} {
		body := &trafficEventsRegressionBody{read: strings.NewReader("PRIVATE_PROVIDER_BODY").Read}
		tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
			if transportError {
				return nil, errors.New("https://user:pass@example.invalid/router-id?token=PRIVATE transport failure")
			}
			return trafficEventsRegressionResponse(r, 503, body, http.Header{"Content-Type": {"text/plain"}}), nil
		}}
		_, _, err := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
		if err == nil || strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), "user:pass") || strings.Contains(err.Error(), "router-id") || tr.calls.Load() != 1 || body.closes != boolInt(!transportError) {
			t.Fatalf("transport=%t err=%v calls=%d closes=%d", transportError, err, tr.calls.Load(), body.closes)
		}
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestModernTrafficEventsRegressionRedirectHasNoSideEffects(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	callbacks := 0
	body := &trafficEventsRegressionBody{read: func([]byte) (int, error) { t.Error("redirect body read"); return 0, io.EOF }}
	var requestURL string
	tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
		requestURL = r.URL.String()
		return trafficEventsRegressionResponse(r, 302, body, http.Header{"Location": {"https://example.invalid/private"}, "Set-Cookie": {"unexpected=1; Path=/"}}), nil
	}}
	hc := &http.Client{Transport: tr, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }}
	_, _, err := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(hc)).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "csv"})
	u, parseErr := http.NewRequest(http.MethodGet, requestURL, nil)
	if !errors.Is(err, ErrModernVirtualRouterRedirect) || tr.calls.Load() != 1 || callbacks != 0 || body.closes != 1 || parseErr != nil || len(jar.Cookies(u.URL)) != 0 {
		t.Fatalf("err=%v calls=%d callbacks=%d closes=%d parse=%v", err, tr.calls.Load(), callbacks, body.closes, parseErr)
	}
}

func TestModernTrafficEventsRegressionExactLimitAndStall(t *testing.T) {
	payload := `{}` + strings.Repeat(" ", modernRouterResponseLimit-2)
	body := &trafficEventsRegressionBody{read: strings.NewReader(payload).Read}
	tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficEventsRegressionResponse(r, 200, body, http.Header{"Content-Type": {"application/json"}}), nil
	}}
	page, _, err := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if err != nil || page == nil || len(page.Data) != modernRouterResponseLimit || body.closes != 1 {
		t.Fatalf("exact limit err=%v page=%v closes=%d", err, page != nil, body.closes)
	}
	reads := 0
	body = &trafficEventsRegressionBody{read: func([]byte) (int, error) {
		reads++
		// Terminate independently if the SDK ever loses its no-progress guard.
		if reads > 201 {
			return 0, errors.New("stall fixture safety limit reached")
		}
		return 0, nil
	}}
	tr = &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficEventsRegressionResponse(r, 200, body, http.Header{"Content-Type": {"application/json"}}), nil
	}}
	_, _, err = NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if !errors.Is(err, io.ErrNoProgress) || reads != 100 || body.closes != 1 || tr.calls.Load() != 1 {
		t.Fatalf("stall err=%v reads=%d closes=%d calls=%d", err, reads, body.closes, tr.calls.Load())
	}
}

func TestModernTrafficEventsRegressionOverflowProbe(t *testing.T) {
	// The prefix alone would be a valid page. Count bytes consumed, not just
	// the bytes retained, including the read that crosses the limit.
	prefix := `{}` + strings.Repeat(" ", modernRouterResponseLimit-2)
	for _, tc := range []struct {
		name string
		tail string
		err  error
	}{
		{"overflow-with-eof", " ", io.EOF},
		{"overflow-with-error", " ", errors.New("synthetic read failure")},
		{"unread-remainder", strings.Repeat(" ", 65536), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.NewReader(prefix + tc.tail)
			consumed := 0
			body := &trafficEventsRegressionBody{read: func(p []byte) (int, error) {
				n, err := src.Read(p)
				consumed += n
				if n > 0 && src.Len() == 0 && tc.err != nil {
					return n, tc.err
				}
				return n, err
			}}
			tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
				return trafficEventsRegressionResponse(r, http.StatusOK, body, http.Header{"Content-Type": {"application/json"}}), nil
			}}
			client := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr}))
			page, _, err := client.ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
			var size *ModernVirtualRouterResponseError
			if page != nil || !errors.As(err, &size) || consumed != modernRouterResponseLimit+1 || body.closes != 1 || tr.calls.Load() != 1 {
				t.Fatalf("page=%t err=%T bytes=%d closes=%d calls=%d", page != nil, err, consumed, body.closes, tr.calls.Load())
			}
		})
	}
}

func TestModernTrafficEventsRegressionOnePageIndependentResults(t *testing.T) {
	var closes atomic.Int32
	tr := &trafficEventsRegressionTransport{fn: func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("after") != "0" {
			t.Errorf("implicit cursor change: %s", r.URL.RawQuery)
		}
		data := `{"has_more":false,"next_cursor":0}`
		body := &trafficEventsRegressionCloseBody{trafficEventsRegressionBody: &trafficEventsRegressionBody{read: strings.NewReader(data).Read}, afterClose: func() { closes.Add(1) }}
		return trafficEventsRegressionResponse(r, 200, body, http.Header{"Content-Type": {"application/json"}}), nil
	}}
	client := NewClient(NewTokenCredentialsProvider("offline"), WithHTTPClient(&http.Client{Transport: tr}))
	first, _, err1 := client.ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	second, _, err2 := client.ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if err1 != nil || err2 != nil || first == nil || second == nil || tr.calls.Load() != 2 || closes.Load() != 2 {
		t.Fatalf("first=%v second=%v err1=%v err2=%v calls=%d closes=%d", first != nil, second != nil, err1, err2, tr.calls.Load(), closes.Load())
	}
	first.Data[0] = '!'
	*first.NextCursor = "changed"
	if string(second.Data) != `{"has_more":false,"next_cursor":0}` || *second.NextCursor != "0" {
		t.Fatal("separate page results alias")
	}
}
