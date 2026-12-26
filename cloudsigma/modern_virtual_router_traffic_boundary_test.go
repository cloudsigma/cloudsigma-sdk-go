package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type trafficBoundaryBody struct {
	read   func([]byte) (int, error)
	closes int
}

func (b *trafficBoundaryBody) Read(p []byte) (int, error) { return b.read(p) }
func (b *trafficBoundaryBody) Close() error               { b.closes++; return nil }

type trafficBoundaryTransport struct {
	fn    func(*http.Request) (*http.Response, error)
	calls atomic.Int32
}

func (t *trafficBoundaryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return t.fn(r)
}
func trafficResponse(r *http.Request, status int, body io.ReadCloser, h http.Header) *http.Response {
	return &http.Response{StatusCode: status, Body: body, Header: h, Request: r}
}
func trafficBoundaryClient(t *testing.T, tr http.RoundTripper, hc *http.Client, cred CredentialsProvider) *Client {
	t.Helper()
	if hc == nil {
		hc = &http.Client{Transport: tr}
	}
	return NewClient(cred, WithHTTPClient(hc))
}

// A provider may cancel its context while returning an unrelated diagnostic.
type cancelErrorCredentials struct{ cancel context.CancelFunc }

func (c cancelErrorCredentials) Retrieve() (Credentials, error) {
	c.cancel()
	return Credentials{}, errors.New("SENSITIVE_PROVIDER_TEXT")
}

func TestModernTrafficBoundaryCancelledCredentialsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tr := &trafficBoundaryTransport{fn: func(*http.Request) (*http.Response, error) { t.Fatal("unexpected dispatch"); return nil, nil }}
	c := trafficBoundaryClient(t, tr, nil, cancelErrorCredentials{cancel})
	_, _, err := c.ModernVirtualRouters().TrafficSettingsRaw(ctx, "router-id")
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "SENSITIVE") || tr.calls.Load() != 0 {
		t.Fatalf("err=%v calls=%d", err, tr.calls.Load())
	}
}

func TestModernTrafficBoundaryReadLimitAndFinalEOF(t *testing.T) {
	for _, over := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact", true: "overflow"}[over], func(t *testing.T) {
			payload := `{}` + strings.Repeat(" ", modernRouterResponseLimit-2)
			if over {
				payload += " "
			}
			body := &trafficBoundaryBody{read: strings.NewReader(payload).Read}
			h := http.Header{"Content-Type": []string{"application/json"}}
			tr := &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) { return trafficResponse(r, 200, body, h), nil }}
			_, _, err := trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
			if over {
				var size *ModernVirtualRouterResponseError
				if !errors.As(err, &size) {
					t.Fatalf("expected bounded overflow error, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("exact limit rejected: %v", err)
			}
			if tr.calls.Load() != 1 || body.closes != 1 {
				t.Fatalf("calls=%d closes=%d", tr.calls.Load(), body.closes)
			}
		})
	}
	// Exercise data returned together with EOF at the final byte.
	body := &trafficBoundaryBody{read: func(p []byte) (int, error) { copy(p, `{}`); return 2, io.EOF }}
	tr := &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficResponse(r, 200, body, http.Header{"Content-Type": []string{"application/json"}}), nil
	}}
	_, _, err := trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	if err != nil || body.closes != 1 {
		t.Fatalf("n+EOF err=%v closes=%d", err, body.closes)
	}
}

func TestModernTrafficBoundaryStallAndSensitiveTransportError(t *testing.T) {
	reads := 0
	body := &trafficBoundaryBody{read: func([]byte) (int, error) {
		reads++
		if reads > 201 {
			return 0, errors.New("stall safety probe exceeded")
		}
		return 0, nil
	}}
	tr := &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficResponse(r, 200, body, http.Header{"Content-Type": []string{"application/json"}}), nil
	}}
	_, _, err := trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	if !errors.Is(err, io.ErrNoProgress) || body.closes != 1 || tr.calls.Load() != 1 || reads != 100 {
		t.Fatalf("stall err=%v closes=%d calls=%d reads=%d", err, body.closes, tr.calls.Load(), reads)
	}
	tr = &trafficBoundaryTransport{fn: func(*http.Request) (*http.Response, error) {
		return nil, errors.New("SECRET_URL credential SECRET_PROVIDER")
	}}
	_, _, err = trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	if err == nil || strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "router-id") {
		t.Fatalf("unsafe transport error: %v", err)
	}
}

func TestModernTrafficBoundaryRedirectHasNoCookieOrCallback(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	callbacks := 0
	var requestURL string
	body := &trafficBoundaryBody{read: func([]byte) (int, error) { t.Error("redirect body read"); return 0, io.EOF }}
	tr := &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) {
		requestURL = r.URL.String()
		h := http.Header{"Location": []string{"https://example.invalid/SECRET_TARGET"}, "Set-Cookie": []string{"unexpected=secret; Path=/"}}
		return trafficResponse(r, 302, body, h), nil
	}}
	hc := &http.Client{Transport: tr, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }}
	_, _, err := trafficBoundaryClient(t, tr, hc, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	if !errors.Is(err, ErrModernVirtualRouterRedirect) || tr.calls.Load() != 1 || callbacks != 0 || body.closes != 1 {
		t.Fatalf("err=%v calls=%d callbacks=%d closes=%d", err, tr.calls.Load(), callbacks, body.closes)
	}
	if requestURL == "" {
		t.Fatal("request URL not captured")
	}
	parsedURL, parseErr := http.NewRequest(http.MethodGet, requestURL, nil)
	if parseErr != nil || len(jar.Cookies(parsedURL.URL)) != 0 {
		t.Fatal("redirect cookie was stored")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("unsafe redirect error: %v", err)
	}
}
func TestModernTrafficBoundaryHTTPStatusAndConcurrentCalls(t *testing.T) {
	body := &trafficBoundaryBody{read: strings.NewReader("not json").Read}
	tr := &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) {
		return trafficResponse(r, 418, body, http.Header{"Content-Type": []string{"text/plain"}}), nil
	}}
	_, resp, err := trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	var safe *ModernVirtualRouterTrafficError
	if !errors.As(err, &safe) || safe.StatusCode != 418 || resp == nil || body.closes != 1 {
		t.Fatalf("response=%v err=%v closes=%d", resp, err, body.closes)
	}
	var mu sync.Mutex
	count := 0
	tr = &trafficBoundaryTransport{fn: func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		count++
		mu.Unlock()
		b := &trafficBoundaryBody{read: strings.NewReader(`{"count":1}`).Read}
		return trafficResponse(r, 200, b, http.Header{"Content-Type": []string{"application/json"}}), nil
	}}
	service := trafficBoundaryClient(t, tr, nil, NewTokenCredentialsProvider("offline")).ModernVirtualRouters()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, e := service.TrafficSettingsRaw(context.Background(), "router-id"); e != nil {
				t.Errorf("concurrent read: %v", e)
			}
		}()
	}
	wg.Wait()
	if count != 8 {
		t.Fatalf("count=%d", count)
	}
}
