package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// These fixtures are synthetic and assert preservation only, not provider schema.
type modernStatusHardeningBody struct {
	*bytes.Reader
	closes int
}

func (b *modernStatusHardeningBody) Close() error { b.closes++; return nil }

type modernStatusHardeningWire struct {
	calls        int
	wantPath     string
	body         string
	status       int
	location     string
	requestID    string
	seen         *http.Request
	responseBody *modernStatusHardeningBody
}

func (w *modernStatusHardeningWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	w.seen = r
	if w.responseBody == nil {
		w.responseBody = &modernStatusHardeningBody{Reader: bytes.NewReader([]byte(w.body))}
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	h := make(http.Header)
	if w.location != "" {
		h.Set("Location", w.location)
	}
	if w.requestID != "" {
		h.Set("X-Request-ID", w.requestID)
	}
	return &http.Response{StatusCode: status, Header: h, Body: w.responseBody, Request: r}, nil
}

func TestModernVirtualRouterStatusHardeningAllMethodsWireContract(t *testing.T) {
	cases := []struct {
		name, suffix, body string
		call               func(*ModernVirtualRouterService, context.Context, string) (map[string]json.RawMessage, *Response, error)
	}{
		{"application catalogue", "application-catalogue/", `{"catalogue":{"http":false},"key":"raw","count":9007199254740993}`, (*ModernVirtualRouterService).ApplicationCatalogueRaw},
		{"backups", "backups/", `{"records":[{"opaque":"identity","timestamp":"raw"}],"unknown":null}`, (*ModernVirtualRouterService).BackupsRaw},
		{"domain filter report", "domain-filtering/report/", `{"rules":[{"action":"observe","domains":["example.invalid"],"count":0}],"available":false}`, (*ModernVirtualRouterService).DomainFilteringReportRaw},
		{"HA", "ha/", `{"state":"unknown","operation_history":[{"phase":"synthetic"}],"private_service_ready":false,"public_service_ready":true,"desired_revision":4,"applied_revision":3,"configuration_in_sync":false}`, (*ModernVirtualRouterService).HARaw},
		{"IPsec capabilities", "ipsec/capabilities/", `{"ike_versions":["v2"],"ike_proposals":["synthetic"],"esp_proposals":[],"lifetime":0}`, (*ModernVirtualRouterService).IPSecCapabilitiesRaw},
		{"IPsec status", "ipsec/status/", `{"ike":{"state":"unknown"},"esp":{"state":"down"},"counters":{"packets":0,"bytes":9007199254740993},"observed_at":null,"stale":true}`, (*ModernVirtualRouterService).IPSecStatusRaw},
		{"policy objects", "policy-objects/", `{"objects":[{"opaque_key":"preserve-me","kind":"synthetic"}],"revision":0}`, (*ModernVirtualRouterService).PolicyObjectsRaw},
		{"routing status", "routing/status/", `{"status":"unavailable","observed_at":null,"stale":true,"configuration_in_sync":false,"routes":{"rows":[{"prefix":"192.0.2.0/24","metric":0}],"truncated":true},"bgp":null}`, (*ModernVirtualRouterService).RoutingStatusRaw},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernStatusHardeningWire{wantPath: "/custom/api/virtual_routers/router-id/" + tc.suffix, body: tc.body}
			c := NewClient(NewTokenCredentialsProvider("synthetic-token"), WithEndpoint("https://example.invalid/custom/api/"), WithHTTPClient(&http.Client{Transport: w}))
			got, _, err := tc.call(c.ModernVirtualRouters(), context.Background(), "router-id")
			if err != nil || got == nil {
				t.Fatalf("read failed: %v", err)
			}
			if w.calls != 1 || w.responseBody.closes != 1 {
				t.Fatalf("dispatches=%d closes=%d", w.calls, w.responseBody.closes)
			}
			r := w.seen
			if r == nil || r.Method != http.MethodGet || r.URL.RequestURI() != w.wantPath {
				t.Fatalf("request method/path mismatch: %#v", r)
			}
			if r.Header.Get("Accept") != mediaType || r.Header.Get("Authorization") != "Bearer synthetic-token" {
				t.Fatalf("required headers absent or incorrect")
			}
			if r.Body != nil && r.Body != http.NoBody {
				b, readErr := io.ReadAll(r.Body)
				if readErr != nil || len(b) != 0 {
					t.Fatalf("GET request body not empty")
				}
			}
			for k, want := range decodeHardeningFixture(t, tc.body) {
				if raw, ok := got[k]; !ok || !bytes.Equal(raw, want) {
					t.Errorf("fixture field %q changed: got %s want %s", k, raw, want)
				}
			}
		})
	}
}

func decodeHardeningFixture(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestModernVirtualRouterStatusHardeningRedirectEveryMethod(t *testing.T) {
	methods := []struct {
		name, suffix string
		call         func(*ModernVirtualRouterService, context.Context, string) (map[string]json.RawMessage, *Response, error)
	}{
		{"catalogue", "application-catalogue/", (*ModernVirtualRouterService).ApplicationCatalogueRaw}, {"backups", "backups/", (*ModernVirtualRouterService).BackupsRaw}, {"domain", "domain-filtering/report/", (*ModernVirtualRouterService).DomainFilteringReportRaw}, {"ha", "ha/", (*ModernVirtualRouterService).HARaw}, {"capabilities", "ipsec/capabilities/", (*ModernVirtualRouterService).IPSecCapabilitiesRaw}, {"ipsec status", "ipsec/status/", (*ModernVirtualRouterService).IPSecStatusRaw}, {"policy", "policy-objects/", (*ModernVirtualRouterService).PolicyObjectsRaw}, {"routing", "routing/status/", (*ModernVirtualRouterService).RoutingStatusRaw},
	}
	for _, tc := range methods {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernStatusHardeningWire{body: `{"ignored":true}`, status: http.StatusFound, location: "https://secret.invalid/private/path?token=never-report"}
			c := NewClient(NewTokenCredentialsProvider("synthetic-token"), WithHTTPClient(&http.Client{Transport: w}))
			got, _, err := tc.call(c.ModernVirtualRouters(), context.Background(), "router-id")
			if got != nil || !errors.Is(err, ErrModernVirtualRouterRedirect) || w.calls != 1 || w.responseBody.closes != 1 {
				t.Fatalf("redirect result=%v error=%v dispatches=%d closes=%d", got, err, w.calls, w.responseBody.closes)
			}
			if strings.Contains(fmt.Sprint(err), "secret.invalid") || strings.Contains(fmt.Sprint(err), "token=never-report") {
				t.Fatal("redirect error disclosed Location")
			}
		})
	}
}

func TestModernVirtualRouterStatusHardeningErrorAndBodyFailures(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		body          string
		wantMalformed bool
	}{
		{"empty", http.StatusOK, "", true}, {"null", http.StatusOK, "null", true}, {"malformed", http.StatusOK, "{", true}, {"oversized", http.StatusOK, `{"padding":"` + strings.Repeat("x", modernRouterResponseLimit) + `"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernStatusHardeningWire{status: tc.status, body: tc.body}
			_, _, err := modernRouterHardeningClient(w).ModernVirtualRouters().RoutingStatusRaw(context.Background(), "router-id")
			var malformed *ModernVirtualRouterResponseError
			if !errors.As(err, &malformed) || w.calls != 1 || w.responseBody.closes != 1 {
				t.Fatalf("err=%v dispatches=%d closes=%d", err, w.calls, w.responseBody.closes)
			}
		})
	}
	for _, tc := range []struct {
		name, suffix string
		call         func(*ModernVirtualRouterService, context.Context, string) (map[string]json.RawMessage, *Response, error)
	}{
		{"capabilities", "ipsec/capabilities/", (*ModernVirtualRouterService).IPSecCapabilitiesRaw}, {"status", "ipsec/status/", (*ModernVirtualRouterService).IPSecStatusRaw},
	} {
		t.Run("503 "+tc.name, func(t *testing.T) {
			w := &modernStatusHardeningWire{status: http.StatusServiceUnavailable, body: `[{"error_type":"SYNTHETIC_UNAVAILABLE","error_message":"fixture","error_point":"read"}]`, requestID: "request-fixture"}
			_, resp, err := tc.call(modernRouterHardeningClient(w).ModernVirtualRouters(), context.Background(), "router-id")
			var api *ErrorResponse
			if !errors.As(err, &api) || resp == nil || resp.StatusCode != http.StatusServiceUnavailable || resp.RequestID != "request-fixture" || len(api.Errors) != 1 || api.Errors[0].Type != "SYNTHETIC_UNAVAILABLE" || w.calls != 1 || w.responseBody.closes != 1 {
				t.Fatalf("typed API error/response not preserved: err=%v response=%+v calls=%d closes=%d", err, resp, w.calls, w.responseBody.closes)
			}
		})
	}
}

func modernRouterHardeningClient(w *modernStatusHardeningWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic-token"), WithHTTPClient(&http.Client{Transport: w}))
}

func TestModernVirtualRouterStatusHardeningCanceledContextNoDispatch(t *testing.T) {
	w := &modernStatusHardeningWire{body: `{"status":"ok"}`}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := modernRouterHardeningClient(w).ModernVirtualRouters().RoutingStatusRaw(ctx, "router-id")
	if !errors.Is(err, context.Canceled) || w.calls != 0 {
		t.Fatalf("canceled status request: err=%v dispatches=%d", err, w.calls)
	}
}
