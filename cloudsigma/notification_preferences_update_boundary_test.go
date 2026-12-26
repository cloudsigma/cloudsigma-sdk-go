package cloudsigma_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type preferenceBoundaryBody struct {
	text                      string
	finish                    error
	reads, closes, bytes      int
	cancelDuring, cancelClose context.CancelFunc
}

func (b *preferenceBoundaryBody) Read(p []byte) (int, error) {
	b.reads++
	if b.cancelDuring != nil && b.reads == 1 {
		b.cancelDuring()
		return copy(p, " "), nil
	}
	n := copy(p, b.text)
	b.bytes += n
	b.text = b.text[n:]
	if len(b.text) == 0 {
		return n, b.finish
	}
	return n, nil
}
func (b *preferenceBoundaryBody) Close() error {
	b.closes++
	if b.cancelClose != nil {
		b.cancelClose()
	}
	return nil
}

type preferenceBoundaryTransport func(*http.Request) (*http.Response, error)

func (f preferenceBoundaryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type preferenceBoundaryCredentials struct {
	cancel context.CancelFunc
	calls  int
}

func (p *preferenceBoundaryCredentials) Retrieve() (sdk.Credentials, error) {
	p.calls++
	p.cancel()
	return sdk.NewTokenCredentialsProvider("synthetic").Retrieve()
}
func preferenceBoundaryInput(t *testing.T) sdk.NotificationPreferencesUpdateRequest {
	t.Helper()
	v, err := sdk.SingleNotificationPreference(json.RawMessage(`{"value":false}`))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestNotificationPreferencesUpdateBoundaryCancellation(t *testing.T) {
	for _, when := range []string{"between reads", "at close", "during credentials", "positive control"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := &preferenceBoundaryBody{text: `{"objects":[]}`, finish: io.EOF}
			send := 0
			if when == "between reads" {
				body.cancelDuring = cancel
			}
			if when == "at close" {
				body.cancelClose = cancel
			}
			rt := preferenceBoundaryTransport(func(r *http.Request) (*http.Response, error) {
				send++
				return &http.Response{StatusCode: 200, Request: r, Body: body, Header: make(http.Header)}, nil
			})
			hc := sdk.WithHTTPClient(&http.Client{Transport: rt})
			c := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), hc)
			provider := &preferenceBoundaryCredentials{cancel: cancel}
			if when == "during credentials" {
				c = sdk.NewClient(provider, hc)
			}
			v, resp, err := c.NotificationPreferences.UpdateRaw(ctx, preferenceBoundaryInput(t))
			if when == "positive control" {
				if err != nil || v == nil || resp == nil || body.closes != 1 || send != 1 {
					t.Fatal("positive control failed")
				}
				return
			}
			if v != nil || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled result error=%T", err)
			}
			if when == "during credentials" {
				if provider.calls != 1 || send != 0 || body.closes != 0 {
					t.Fatal("credential cancellation dispatched")
				}
				return
			}
			if body.reads != 1 || body.closes != 1 || send != 1 {
				t.Fatalf("cancellation: reads=%d closes=%d sends=%d", body.reads, body.closes, send)
			}
		})
	}
}
func TestNotificationPreferencesUpdateBoundaryUntrustedResponse(t *testing.T) {
	for _, tc := range []struct{ name, body string }{{"invalid utf8 value", "{\"key\":\"\xff\"}"}, {"invalid utf8 key", "{\"\xfe\":false}"}, {"over-depth", `{"key":` + strings.Repeat("[", 128) + `1` + strings.Repeat("]", 128) + `}`}} {
		t.Run(tc.name, func(t *testing.T) {
			b := &preferenceBoundaryBody{text: tc.body, finish: io.EOF}
			calls := 0
			rt := preferenceBoundaryTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 202, Body: b, Request: r, Header: make(http.Header)}, nil
			})
			c := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithHTTPClient(&http.Client{Transport: rt}))
			v, _, e := c.NotificationPreferences.UpdateRaw(context.Background(), preferenceBoundaryInput(t))
			if e == nil || v != nil || calls != 1 || b.closes != 1 {
				t.Fatalf("invalid acknowledgement: error=%T sends=%d closes=%d", e, calls, b.closes)
			}
		})
	}
}
func TestNotificationPreferencesUpdateBoundaryErrorAndOwnership(t *testing.T) {
	for _, kind := range []string{"partial failure", "orphan", "non-replayable PUT", "malformed redirect", "error overflow"} {
		t.Run(kind, func(t *testing.T) {
			sentinel := errors.New("private read failure")
			b := &preferenceBoundaryBody{text: `[{"error_type":"partial"}]`, finish: sentinel}
			jar, _ := cookiejar.New(nil)
			sends, callbacks := 0, 0
			ctx := sdk.WithErrorDetails(context.Background())
			rt := preferenceBoundaryTransport(func(r *http.Request) (*http.Response, error) {
				sends++
				if sends > 1 {
					t.Fatal("follow-up dispatched")
				}
				h := make(http.Header)
				h.Set("X-Request-Id", "reference")
				resp := &http.Response{StatusCode: 429, Request: r, Header: h, Body: b}
				switch kind {
				case "orphan":
					return resp, sentinel
				case "non-replayable PUT":
					if r.GetBody != nil {
						t.Error("mutation permits body replay")
					}
					b.text = `{"objects":[]}`
					b.finish = io.EOF
					resp.StatusCode = 202
				case "malformed redirect":
					h.Set("Location", "https://bad%2fprivate.invalid/")
					h.Set("Set-Cookie", "changed=yes; Path=/")
					resp.StatusCode = 307
				case "error overflow":
					b.text = strings.Repeat("x", (8<<20)+1)
					b.finish = io.EOF
				}
				return resp, nil
			})
			hc := &http.Client{Transport: rt, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }}
			c := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithHTTPClient(hc), sdk.WithEndpoint("https://example.invalid/api/2.0/"))
			v, r, e := c.NotificationPreferences.UpdateRaw(ctx, preferenceBoundaryInput(t))
			if sends != 1 || b.closes != 1 || callbacks != 0 {
				t.Fatalf("calls=%d closes=%d callbacks=%d", sends, b.closes, callbacks)
			}
			if kind == "non-replayable PUT" {
				if e != nil || v == nil || r == nil || r.StatusCode != 202 {
					t.Fatal("missing acknowledgement")
				}
				return
			}
			if v != nil || e == nil {
				t.Fatal("unexpected success")
			}
			switch kind {
			case "orphan":
				if !errors.Is(e, sentinel) || b.reads != 0 || r != nil {
					t.Fatal("orphan ownership")
				}
			case "malformed redirect":
				origin, _ := url.Parse("https://example.invalid/api/2.0/")
				if len(jar.Cookies(origin)) != 0 || b.reads != 0 || r != nil || strings.Contains(e.Error(), "private") {
					t.Fatal("redirect side effect")
				}
			default:
				var api *sdk.ErrorResponse
				details := sdk.ErrorDetailsFromContext(ctx)
				if !errors.As(e, &api) || r == nil || r.StatusCode != 429 || r.RequestID != "reference" || details == nil || details.ReadError() == nil {
					t.Fatal("loss of error status or partial read details")
				}
				if kind == "partial failure" && (!errors.Is(details.ReadError(), sentinel) || string(details.RawBody()) != `[{"error_type":"partial"}]`) {
					t.Fatal("lost partial body/cause")
				}
				if kind == "error overflow" && (b.bytes != (8<<20)+1 || len(details.RawBody()) != 8<<20) {
					t.Fatalf("bytes consumed=%d retained=%d", b.bytes, len(details.RawBody()))
				}
			}
		})
	}
}
