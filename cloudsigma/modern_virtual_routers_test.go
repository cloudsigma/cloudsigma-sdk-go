package cloudsigma

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

type modernRouterWire struct {
	t             *testing.T
	path, body    string
	calls, closed int
	status        int
	redirect      bool
}
type modernRouterWireBody struct {
	io.Reader
	owner *modernRouterWire
}

func (b *modernRouterWireBody) Close() error { b.owner.closed++; return nil }
func (w *modernRouterWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.RequestURI() != w.path || r.Header.Get("Accept") != mediaType {
		w.t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
	}
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) != 0 {
			w.t.Errorf("unexpected GET body")
		}
	}
	status := w.status
	if status == 0 {
		status = 200
	}
	if w.redirect {
		status = http.StatusFound
	}
	h := make(http.Header)
	if w.redirect {
		h.Set("Location", "/api/2.0/virtual_routers/elsewhere/")
	}
	return &http.Response{StatusCode: status, Header: h, Body: &modernRouterWireBody{Reader: bytes.NewBufferString(w.body), owner: w}, Request: r}, nil
}
func modernRouterTestClient(w *modernRouterWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
}

func TestModernVirtualRouterMethods(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		call       func(*ModernVirtualRouterService) error
		body       string
	}{
		{"summary", "/api/2.0/virtual_routers/?limit=0&offset=0", func(s *ModernVirtualRouterService) error {
			_, _, e := s.ListRaw(context.Background(), &ModernVirtualRouterPageOptions{Limit: modernRouterPtrInt(0), Offset: modernRouterPtrInt(0)})
			return e
		}, `{"meta":{},"objects":[{"n":9007199254740993,"flag":false,"null":null}],"next":"https://elsewhere.invalid/"}`},
		{"detail", "/api/2.0/virtual_routers/detail/", func(s *ModernVirtualRouterService) error {
			_, _, e := s.ListDetailRaw(context.Background(), nil)
			return e
		}, `{"meta":{},"objects":[]}`},
		{"item", "/api/2.0/virtual_routers/router-id/", func(s *ModernVirtualRouterService) error {
			_, _, e := s.GetRaw(context.Background(), "router-id")
			return e
		}, `{"uuid":"router-id","configuration":{},"desired_configuration_version":9007199254740993,"applied_configuration_version":0}`},
		{"schema", "/api/2.0/virtual_routers/schema/", func(s *ModernVirtualRouterService) error { _, _, e := s.SchemaRaw(context.Background()); return e }, `{"fields":[]}`},
		{"packages", "/api/2.0/virtual_routers/packages/", func(s *ModernVirtualRouterService) error { _, _, e := s.PackagesRaw(context.Background()); return e }, `{"subscription":{"amount":0,"used_quantity":0,"available_quantity":0}}`},
		{"capabilities", "/api/2.0/virtual_routers/router-id/service-capabilities/", func(s *ModernVirtualRouterService) error {
			_, _, e := s.ServiceCapabilitiesRaw(context.Background(), "router-id")
			return e
		}, `{"features":{},"workflow_revision":7}`},
		{"profile", "/api/2.0/virtual_routers/router-id/resource-profile/", func(s *ModernVirtualRouterService) error {
			_, _, e := s.ResourceProfileRaw(context.Background(), "router-id")
			return e
		}, `{"resources":{},"traffic_reporting_revision":9}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &modernRouterWire{t: t, path: tc.path, body: tc.body}
			c := modernRouterTestClient(w)
			if err := tc.call(c.ModernVirtualRouters()); err != nil || w.calls != 1 || w.closed != 1 {
				t.Fatalf("err=%v calls=%d closes=%d", err, w.calls, w.closed)
			}
		})
	}
}
func modernRouterPtrInt(n int) *int { return &n }

func TestModernVirtualRouterRefusals(t *testing.T) {
	w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/", body: `{"meta":{},"objects":[]}`}
	s := modernRouterTestClient(w).ModernVirtualRouters()
	for _, id := range []string{"", "detail", "schema", "packages", "../x", "a/b", "a?x", "a#x", "a\\b", "%2f", "x\n"} {
		if _, _, err := s.GetRaw(context.Background(), id); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}
	for _, opts := range []*ModernVirtualRouterPageOptions{{Limit: modernRouterPtrInt(-1)}, {Offset: modernRouterPtrInt(-1)}} {
		if _, _, err := s.ListRaw(context.Background(), opts); err == nil {
			t.Error("accepted negative pagination")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.ListRaw(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("pre-cancel: %v", err)
	}
	if w.calls != 0 {
		t.Fatalf("invalid/pre-canceled call dispatched %d times", w.calls)
	}
}
func TestModernVirtualRouterMalformedAndRedirect(t *testing.T) {
	for _, body := range []string{`{"meta":{},"objects":[]} {}`, `{"meta":{},"objects":[],"objects":[]}`, `{"meta":null,"objects":[]}`} {
		w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/", body: body}
		_, _, err := modernRouterTestClient(w).ModernVirtualRouters().ListRaw(context.Background(), nil)
		if err == nil || w.calls != 1 || w.closed != 1 {
			t.Errorf("malformed %q err=%v calls=%d closes=%d", body, err, w.calls, w.closed)
		}
	}
	w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/", redirect: true}
	_, _, err := modernRouterTestClient(w).ModernVirtualRouters().ListRaw(context.Background(), nil)
	if !errors.Is(err, ErrModernVirtualRouterRedirect) || w.calls != 1 {
		t.Fatalf("redirect err=%v calls=%d", err, w.calls)
	}
	w = &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/x/", body: `{"uuid":"different"}`}
	_, _, err = modernRouterTestClient(w).ModernVirtualRouters().GetRaw(context.Background(), "x")
	var malformed *ModernVirtualRouterResponseError
	if !errors.As(err, &malformed) {
		t.Fatalf("identity err=%v", err)
	}
}

func TestModernVirtualRouterPreservesAPIError(t *testing.T) {
	w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/", status: http.StatusServiceUnavailable, body: `[{"error_type":"synthetic","error_message":"denied","error_point":"router"}]`}
	_, response, err := modernRouterTestClient(w).ModernVirtualRouters().ListRaw(context.Background(), nil)
	var apiErr *ErrorResponse
	if !errors.As(err, &apiErr) || response == nil || response.StatusCode != http.StatusServiceUnavailable || w.calls != 1 || w.closed != 1 {
		t.Fatalf("API error lost: err=%T %v response=%v calls=%d closes=%d", err, err, response, w.calls, w.closed)
	}
}
