package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type modernReviewBody struct {
	r             io.Reader
	closes, reads int
}

func (b *modernReviewBody) Read(p []byte) (int, error) { b.reads++; return b.r.Read(p) }
func (b *modernReviewBody) Close() error               { b.closes++; return nil }

type modernReviewTransport struct {
	mu     sync.Mutex
	status int
	body   string
	loc    string
	stall  bool
	calls  int
	reqs   []string
}
type modernReviewStallReader struct{ reads int }

func (r *modernReviewStallReader) Read([]byte) (int, error) { r.reads++; return 0, nil }
func (w *modernReviewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	w.reqs = append(w.reqs, r.Method+" "+r.URL.RequestURI())
	if r.Method != http.MethodGet || r.Header.Get("Accept") != mediaType || r.Header.Get("Authorization") == "" {
		return nil, errors.New("request contract")
	}
	h := make(http.Header)
	if w.loc != "" {
		h.Set("Location", w.loc)
	}
	code := w.status
	if code == 0 {
		code = 200
	}
	var body io.Reader = strings.NewReader(w.body)
	if w.stall {
		body = &modernReviewStallReader{}
	}
	return &http.Response{StatusCode: code, Header: h, Body: &modernReviewBody{r: body}, Request: r}, nil
}
func TestModernRouterReviewSevenDefects(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		wantErr    bool
		loc        string
	}{
		{"valid", `{"meta":{},"objects":[]}`, 200, false, ""},
		{"null-row", `{"meta":{},"objects":[null]}`, 200, true, ""},
		{"scalar-row", `{"meta":{},"objects":[2]}`, 200, true, ""},
		{"huge-exponent", `{"meta":{},"objects":[{"n":1e400}]}`, 200, false, ""},
		{"no-progress-success", "", 200, true, ""},
		{"no-progress-error", "", 503, true, ""},
		{"bad-redirect", "", 302, true, "https://bad%2fsecret.invalid/x"},
		{"same-origin-redirect", "", 307, true, "/api/2.0/virtualrouters/"},
		{"moved-permanently", "", 301, true, "/virtual_routers/"},
		{"see-other", "", 303, true, "/virtual_routers/"},
		{"permanent-redirect", "", 308, true, "/virtual_routers/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernReviewTransport{status: tc.status, body: tc.body, loc: tc.loc}
			if strings.HasPrefix(tc.name, "no-progress") {
				w.stall = true
			}
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
			_, _, err := c.ModernVirtualRouters().ListRaw(context.Background(), nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v", err)
			}
			w.mu.Lock()
			calls := w.calls
			w.mu.Unlock()
			if calls != 1 {
				t.Fatalf("dispatches=%d", calls)
			}
			if tc.loc != "" && (!errors.Is(err, ErrModernVirtualRouterRedirect) || strings.Contains(err.Error(), "secret")) {
				t.Fatalf("redirect leaked/accepted: %v", err)
			}
		})
	}
}
func TestModernRouterResponseSizeBound(t *testing.T) {
	w := &modernReviewTransport{body: `{"meta":{},"objects":[]}` + strings.Repeat(" ", modernRouterResponseLimit+1)}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
	_, _, err := c.ModernVirtualRouters().ListRaw(context.Background(), nil)
	var responseErr *ModernVirtualRouterResponseError
	if !errors.As(err, &responseErr) {
		t.Fatalf("wanted size error, got %v", err)
	}
}
func TestModernRouterDocumentedRawValues(t *testing.T) {
	cases := []struct {
		path, body string
		check      func(map[string]json.RawMessage) bool
	}{
		{"/api/2.0/virtual_routers/packages/", `{"subscriptions":[{"id":"sub-x","amount":0,"used_quantity":0,"available_quantity":0},{"id":"sub-y","amount":1,"used_quantity":1}]}`, func(m map[string]json.RawMessage) bool {
			return string(m["subscriptions"]) == `[{"id":"sub-x","amount":0,"used_quantity":0,"available_quantity":0},{"id":"sub-y","amount":1,"used_quantity":1}]`
		}},
		{"/api/2.0/virtual_routers/r-1/", `{"uuid":"r-1","configuration":{},"state":"x","status":"x","registration_status":"x","config_status":"x","desired_configuration_version":12,"applied_configuration_version":0,"unknown":1e400}`, func(m map[string]json.RawMessage) bool {
			return string(m["desired_configuration_version"]) == "12" && string(m["applied_configuration_version"]) == "0" && string(m["unknown"]) == "1e400"
		}},
		{"/api/2.0/virtual_routers/r-1/service-capabilities/", `{"workflow_revision":2,"ready":false}`, func(m map[string]json.RawMessage) bool {
			return string(m["workflow_revision"]) == "2" && string(m["ready"]) == "false"
		}},
		{"/api/2.0/virtual_routers/r-1/resource-profile/", `{"traffic_reporting_revision":9,"capacity":0}`, func(m map[string]json.RawMessage) bool {
			return string(m["traffic_reporting_revision"]) == "9" && string(m["capacity"]) == "0"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			w := &modernReviewTransport{body: tc.body}
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
			var m map[string]json.RawMessage
			var err error
			if strings.Contains(tc.path, "packages") {
				m, _, err = c.ModernVirtualRouters().PackagesRaw(context.Background())
			} else if strings.Contains(tc.path, "service-capabilities") {
				m, _, err = c.ModernVirtualRouters().ServiceCapabilitiesRaw(context.Background(), "r-1")
			} else if strings.Contains(tc.path, "resource-profile") {
				m, _, err = c.ModernVirtualRouters().ResourceProfileRaw(context.Background(), "r-1")
			} else {
				m, _, err = c.ModernVirtualRouters().GetRaw(context.Background(), "r-1")
			}
			if err != nil || !tc.check(m) {
				t.Fatalf("err=%v map=%v", err, m)
			}
		})
	}
}
func TestModernRouterPackageMissingIsNotZero(t *testing.T) {
	w := &modernReviewTransport{body: `{"subscriptions":[{"id":"sub-a","amount":0,"used_quantity":0,"available_quantity":0},{"id":"sub-b","amount":2,"used_quantity":1}]}`}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
	m, _, err := c.ModernVirtualRouters().PackagesRaw(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]json.RawMessage
	if err = json.Unmarshal(m["subscriptions"], &rows); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"amount", "used_quantity", "available_quantity"} {
		if string(rows[0][k]) != "0" {
			t.Errorf("explicit zero %s=%s", k, rows[0][k])
		}
	}
	if _, ok := rows[1]["available_quantity"]; ok {
		t.Fatal("missing available_quantity was synthesized")
	}
}

func TestModernRouterConcurrentOwnedResults(t *testing.T) {
	w := &modernReviewTransport{body: `{"meta":{},"objects":[{"v":1}]}`}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
	s := c.ModernVirtualRouters()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, _, e := s.ListRaw(context.Background(), nil)
			if e == nil {
				m["local"] = json.RawMessage(`true`)
			}
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.calls != 8 {
		t.Fatalf("calls=%d", w.calls)
	}
}
