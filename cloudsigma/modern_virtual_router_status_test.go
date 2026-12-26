package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
)

func TestModernVirtualRouterStatusRawMethods(t *testing.T) {
	tests := []struct {
		name, suffix, body string
		call               func(*ModernVirtualRouterService, context.Context, string) (map[string]json.RawMessage, *Response, error)
	}{
		{"application-catalogue", "application-catalogue/", `{"applications":[{"key":"http","enabled":false}],"unknown":9007199254740993}`, (*ModernVirtualRouterService).ApplicationCatalogueRaw},
		{"backups", "backups/", `{"backups":[{"backup_uuid":"b-1","created_at":"2026-01-02T03:04:05Z"}],"items":null}`, (*ModernVirtualRouterService).BackupsRaw},
		{"domain-filtering-report", "domain-filtering/report/", `{"rules":[{"name":"r","count":0}],"available":false,"stale":true}`, (*ModernVirtualRouterService).DomainFilteringReportRaw},
		{"ha", "ha/", `{"enabled":false,"private_service_ready":false,"public_service_ready":true,"operation_history":[],"unknown":null}`, (*ModernVirtualRouterService).HARaw},
		{"ipsec-capabilities", "ipsec/capabilities/", `{"ike_versions":["v2"],"esp_proposals":[],"extensions":{"n":9007199254740993}}`, (*ModernVirtualRouterService).IPSecCapabilitiesRaw},
		{"ipsec-status", "ipsec/status/", `{"ike_connected":true,"esp_installed":false,"counters":{"packets":0,"bytes":9007199254740993},"available":false,"stale":true,"observed_at":null}`, (*ModernVirtualRouterService).IPSecStatusRaw},
		{"policy-objects", "policy-objects/", `{"objects":[{"name":"named","id":"opaque"}],"meta":null}`, (*ModernVirtualRouterService).PolicyObjectsRaw},
		{"routing-status", "routing/status/", `{"status":"unavailable","observed_at":"2026-01-02T03:04:05Z","stale":true,"configuration_in_sync":false,"routes":{"rows":[],"truncated":true},"bgp":null}`, (*ModernVirtualRouterService).RoutingStatusRaw},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/router-id/" + tc.suffix, body: tc.body}
			obj, _, err := tc.call(modernRouterTestClient(w).ModernVirtualRouters(), context.Background(), "router-id")
			if err != nil || w.calls != 1 || w.closed != 1 {
				t.Fatalf("err=%v dispatches=%d closes=%d", err, w.calls, w.closed)
			}
			for _, field := range []string{"unknown", "stale", "available", "configuration_in_sync", "observed_at", "counters", "private_service_ready", "public_service_ready"} {
				if want, ok := rawField(tc.body, field); ok {
					if got, exists := obj[field]; !exists || string(got) != string(want) {
						t.Errorf("field %s changed: got %s want %s", field, got, want)
					}
				}
			}
			if tc.name == "ipsec-status" && string(obj["counters"]) != `{"packets":0,"bytes":9007199254740993}` {
				t.Errorf("large/zero counter values changed: %s", obj["counters"])
			}
		})
	}
}

func rawField(body, field string) (json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &m) != nil {
		return nil, false
	}
	v, ok := m[field]
	return v, ok
}

func TestModernVirtualRouterStatusRawCustomBaseAndRefusals(t *testing.T) {
	w := &modernRouterWire{t: t, path: "/custom/api/virtual_routers/router-id/ha/", body: `{"enabled":false}`}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/custom/api/"), WithHTTPClient(&http.Client{Transport: w}))
	if _, _, err := c.ModernVirtualRouters().HARaw(context.Background(), "router-id"); err != nil || w.calls != 1 || w.closed != 1 {
		t.Fatalf("custom base err=%v calls=%d closes=%d", err, w.calls, w.closed)
	}
	for _, id := range []string{"", "detail", "schema", "packages", "../x", "a/b", "x?y", "%2f"} {
		if _, _, err := c.ModernVirtualRouters().HARaw(context.Background(), id); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.ModernVirtualRouters().HARaw(ctx, "router-id"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if w.calls != 1 {
		t.Fatalf("invalid/canceled call dispatched; calls=%d", w.calls)
	}
}

func TestModernVirtualRouterStatusRawRedirectErrorIsolationAndConcurrency(t *testing.T) {
	redirect := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/r/ha/", redirect: true}
	if _, _, err := modernRouterTestClient(redirect).ModernVirtualRouters().HARaw(context.Background(), "r"); !errors.Is(err, ErrModernVirtualRouterRedirect) || redirect.calls != 1 {
		t.Fatalf("redirect err=%v calls=%d", err, redirect.calls)
	}
	failed := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/r/ipsec/capabilities/", status: http.StatusServiceUnavailable, body: `[{"error_type":"synthetic","error_message":"unavailable","error_point":"catalogue"}]`}
	_, response, err := modernRouterTestClient(failed).ModernVirtualRouters().IPSecCapabilitiesRaw(context.Background(), "r")
	var apiErr *ErrorResponse
	if !errors.As(err, &apiErr) || response == nil || response.StatusCode != http.StatusServiceUnavailable || failed.calls != 1 || failed.closed != 1 {
		t.Fatalf("503 err=%v response=%v calls=%d closes=%d", err, response, failed.calls, failed.closed)
	}

	w := &modernStatusConcurrentWire{body: `{"status":"unknown","observed_at":null,"routes":{"rows":[]}}`}
	s := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters()
	first, _, err := s.RoutingStatusRaw(context.Background(), "r")
	if err != nil {
		t.Fatal(err)
	}
	first["status"] = json.RawMessage(`"mutated"`)
	second, _, err := s.RoutingStatusRaw(context.Background(), "r")
	if err != nil || string(second["status"]) != `"unknown"` {
		t.Fatalf("response alias err=%v value=%s", err, second["status"])
	}

	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := make([]map[string]json.RawMessage, n)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, _, e := s.RoutingStatusRaw(context.Background(), "r")
			if e != nil {
				t.Errorf("read: %v", e)
				return
			}
			mu.Lock()
			results[i] = v
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if got := w.callCount(); got != n+2 {
		t.Fatalf("concurrent independent reads calls=%d", got)
	}
	results[0]["status"] = json.RawMessage(`"only-first"`)
	for i := 1; i < n; i++ {
		if string(results[i]["status"]) != `"unknown"` {
			t.Fatal("concurrent responses alias")
		}
	}
}

type modernStatusConcurrentWire struct {
	mu    sync.Mutex
	calls int
	body  string
}

func (w *modernStatusConcurrentWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/2.0/virtual_routers/r/routing/status/" || r.Header.Get("Accept") != mediaType || (r.Body != nil && r.Body != http.NoBody) {
		return nil, errors.New("unexpected concurrent status request")
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: &modernStatusConcurrentBody{Buffer: *bytes.NewBufferString(w.body)}, Request: r}, nil
}
func (w *modernStatusConcurrentWire) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

type modernStatusConcurrentBody struct{ bytes.Buffer }

func (*modernStatusConcurrentBody) Close() error { return nil }
