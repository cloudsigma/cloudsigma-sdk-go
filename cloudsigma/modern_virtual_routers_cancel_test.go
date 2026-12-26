package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

type modernCancelProvider struct {
	cancel context.CancelFunc
	calls  int
}

func (p *modernCancelProvider) Retrieve() (Credentials, error) {
	p.calls++
	p.cancel()
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type modernCancelRT func(*http.Request) (*http.Response, error)

func (f modernCancelRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type modernCancelBody struct {
	ctx    context.Context
	cancel context.CancelFunc
	mode   string
	closes int
	sent   bool
}

func (b *modernCancelBody) Read(p []byte) (int, error) {
	if b.sent {
		return 0, io.EOF
	}
	b.sent = true
	const payload = `{"capabilities":true}`
	if b.mode == "read" {
		b.cancel()
	}
	return copy(p, payload), io.EOF
}
func (b *modernCancelBody) Close() error {
	b.closes++
	if b.mode == "close" {
		b.cancel()
	}
	return nil
}

func TestModernRouterCancellationStopsSuccessAndDispatch(t *testing.T) {
	for _, tc := range []struct{ name, mode string }{{"final read with EOF", "read"}, {"close before return", "close"}, {"live control", "live"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := &modernCancelBody{ctx: ctx, cancel: cancel, mode: tc.mode}
			sends := 0
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: modernCancelRT(func(r *http.Request) (*http.Response, error) {
				sends++
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: body}, nil
			})}))
			v, resp, err := c.ModernVirtualRouters().ServiceCapabilitiesRaw(ctx, "r-1")
			if tc.mode == "live" {
				if err != nil || v == nil || resp == nil {
					t.Fatalf("live control failed: %v", err)
				}
			} else if !errors.Is(err, context.Canceled) || v != nil {
				t.Fatalf("cancellation returned data: value=%v error=%v", v != nil, err)
			}
			if sends != 1 || body.closes != 1 {
				t.Fatalf("dispatches=%d closes=%d", sends, body.closes)
			}
		})
	}
}

func TestModernRouterCancellationDuringCredentialsDoesNotDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &modernCancelProvider{cancel: cancel}
	sends := 0
	c := NewClient(p, WithHTTPClient(&http.Client{Transport: modernCancelRT(func(*http.Request) (*http.Response, error) { sends++; return nil, errors.New("unexpected dispatch") })}))
	v, _, err := c.ModernVirtualRouters().ServiceCapabilitiesRaw(ctx, "r-1")
	if v != nil || !errors.Is(err, context.Canceled) || sends != 0 || p.calls != 1 {
		t.Fatalf("value=%v err=%v dispatches=%d credentials=%d", v != nil, err, sends, p.calls)
	}
}

func TestModernRouterPreCanceledDoesNotRetrieveCredentials(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &modernCancelProvider{cancel: func() {}}
	c := NewClient(p, WithHTTPClient(&http.Client{Transport: modernCancelRT(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected dispatch"); return nil, nil })}))
	_, _, err := c.ModernVirtualRouters().ServiceCapabilitiesRaw(ctx, "r-1")
	if !errors.Is(err, context.Canceled) || p.calls != 0 {
		t.Fatalf("err=%v credentials=%d", err, p.calls)
	}
}
