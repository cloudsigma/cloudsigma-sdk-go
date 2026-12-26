package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type trafficWire struct {
	t             *testing.T
	want          string
	status        int
	body          string
	contentType   string
	contentTypes  []string
	calls, closes int
}
type trafficBody struct {
	r io.Reader
	w *trafficWire
}

func (b *trafficBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *trafficBody) Close() error               { b.w.closes++; return nil }
func (w *trafficWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.RequestURI() != w.want || r.Body == nil || r.Body != http.NoBody {
		w.t.Errorf("request mismatch: %s %s", r.Method, r.URL.RequestURI())
	}
	status := w.status
	if status == 0 {
		status = 200
	}
	h := make(http.Header)
	if w.contentType != "" {
		h.Set("Content-Type", w.contentType)
	}
	for _, v := range w.contentTypes {
		h.Add("Content-Type", v)
	}
	return &http.Response{StatusCode: status, Header: h, Body: &trafficBody{strings.NewReader(w.body), w}, Request: r}, nil
}
func trafficClient(w *trafficWire) *Client {
	return NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w}))
}

func TestModernTrafficSettingsSummaryRaw(t *testing.T) {
	cases := []struct {
		name, path, body string
		call             func(*ModernVirtualRouterService) (map[string]json.RawMessage, *Response, error)
	}{
		{"settings", "/api/2.0/virtual_routers/router-id/traffic-reporting/", `{"revision":"opaque","count":9007199254740993,"future":null}`, func(s *ModernVirtualRouterService) (map[string]json.RawMessage, *Response, error) {
			return s.TrafficSettingsRaw(context.Background(), "router-id")
		}},
		{"summary", "/api/2.0/virtual_routers/router-id/traffic-reporting/summary/?since=2026-03-01T10%3A20%3A30.123456789%2B05%3A30&top=1&until=2026-03-01T10%3A20%3A30Z", `{"count":9007199254740993,"ratio":1.2300,"enabled":false,"none":null}`, func(s *ModernVirtualRouterService) (map[string]json.RawMessage, *Response, error) {
			top := 1
			return s.TrafficSummaryRaw(context.Background(), "router-id", &ModernVirtualRouterTrafficSummaryOptions{Since: "2026-03-01T10:20:30.123456789+05:30", Until: "2026-03-01T10:20:30Z", Top: &top})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &trafficWire{t: t, want: tc.path, body: tc.body, contentType: "application/json; charset=utf-8"}
			m, r, e := tc.call(trafficClient(w).ModernVirtualRouters())
			if e != nil || r == nil || string(m["count"]) != "9007199254740993" || w.calls != 1 || w.closes != 1 {
				t.Fatalf("result=%v response=%v err=%v calls=%d closes=%d", m, r, e, w.calls, w.closes)
			}
		})
	}
}

func TestModernTrafficOptionsRejectBeforeDispatch(t *testing.T) {
	bad := []string{"2026-03-01T10:20:30", "2026-03-01 10:20:30Z", "2026-03-01T10:20:30+24:00", "2026-03-01T10:20:30+05:60", "2026-03-01T10:20:30,1Z", "2026-03-01T10:20:30.1234567890Z", " 2026-03-01T10:20:30Z"}
	w := &trafficWire{t: t}
	s := trafficClient(w).ModernVirtualRouters()
	for _, v := range bad {
		if _, _, e := s.TrafficSummaryRaw(context.Background(), "router-id", &ModernVirtualRouterTrafficSummaryOptions{Since: v}); e == nil {
			t.Errorf("accepted %q", v)
		}
	}
	for _, n := range []int{0, 51, -1} {
		if _, _, e := s.TrafficSummaryRaw(context.Background(), "router-id", &ModernVirtualRouterTrafficSummaryOptions{Top: &n}); e == nil {
			t.Errorf("accepted top %d", n)
		}
	}
	if _, _, e := s.TrafficSummaryRaw(context.Background(), "router-id", &ModernVirtualRouterTrafficSummaryOptions{Since: "2026-03-02T00:00:00Z", Until: "2026-03-01T00:00:00Z"}); e == nil {
		t.Error("accepted reversed period")
	}
	if _, _, e := s.TrafficSummaryRaw(context.Background(), "router-id", &ModernVirtualRouterTrafficSummaryOptions{Since: "0001-01-02T00:00:00Z", Until: "0001-01-01T00:00:00Z"}); e == nil {
		t.Error("accepted reversed year-one period")
	}
	if w.calls != 0 {
		t.Fatalf("invalid input dispatched %d times", w.calls)
	}
}

func TestModernTrafficConflictingContentTypes(t *testing.T) {
	w := &trafficWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/", body: `{}`, contentTypes: []string{"application/json", "text/plain"}}
	_, _, err := trafficClient(w).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
	if err == nil || w.calls != 1 || w.closes != 1 || !strings.Contains(err.Error(), "content type") {
		t.Fatalf("err=%v calls=%d closes=%d", err, w.calls, w.closes)
	}
}

func TestModernTrafficSafeFailuresAndOwnership(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body, ct string
		redirect bool
	}{
		{"status", 400, `{"error_message":"SECRET_PAYLOAD"}`, "application/json", false},
		{"media", 200, `{"x":1}`, "text/plain", false},
		{"malformed", 200, `{"x":1,"x":2}`, "application/json", false},
		{"redirect", 302, `SECRET_BODY`, "application/json", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &trafficWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/", status: tc.status, body: tc.body, contentType: tc.ct}
			if tc.redirect {
				w.want = "/api/2.0/virtual_routers/router-id/traffic-reporting/"
			}
			_, _, err := trafficClient(w).ModernVirtualRouters().TrafficSettingsRaw(context.Background(), "router-id")
			if err == nil || w.calls != 1 || w.closes != 1 {
				t.Fatalf("err=%v calls=%d closes=%d", err, w.calls, w.closes)
			}
			if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "router-id") {
				t.Fatalf("unsafe error: %v", err)
			}
			if tc.redirect && !errors.Is(err, ErrModernVirtualRouterRedirect) {
				t.Fatalf("redirect err=%v", err)
			}
		})
	}
}
