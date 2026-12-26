package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type modernBoundaryRT func(*http.Request) (*http.Response, error)

func (f modernBoundaryRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestModernRouterReservedAndUnsafeIDsBeforeCredentials(t *testing.T) {
	credentials := new(endpointCredentials)
	calls := 0
	c := NewClient(credentials, WithHTTPClient(&http.Client{Transport: modernBoundaryRT(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("unexpected send") })}))
	s := c.ModernVirtualRouters()
	for _, id := range []string{"Schema", "DETAIL", "Packages", "not an id", " ", "user@host", "x;do=start", "../x", "a%2fb", "\x7f", "\xff"} {
		for _, read := range []func(context.Context, string) (map[string]json.RawMessage, *Response, error){s.GetRaw, s.ServiceCapabilitiesRaw, s.ResourceProfileRaw} {
			if _, _, err := read(context.Background(), id); err == nil {
				t.Error("invalid or reserved ID accepted")
			}
		}
	}
	if credentials.calls != 0 || calls != 0 {
		t.Fatalf("unsafe inputs retrieved credentials %d times and sent %d requests", credentials.calls, calls)
	}
}

func TestModernRouterIdentityAliasesAndRawCustody(t *testing.T) {
	for _, body := range []string{`{"uuid":"r-1","UUID":"r-2"}`, `{"UUID":"r-1"}`, `{"uuid":null}`, `{"uuid":"r-1","uuid":"r-1"}`, `{"uuid":"r-1","resource_uri":"/api/2.0/virtualrouters/r-1/"}`} {
		w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/r-1/", body: body}
		got, _, err := modernRouterTestClient(w).ModernVirtualRouters().GetRaw(context.Background(), "r-1")
		var malformed *ModernVirtualRouterResponseError
		if got != nil || !errors.As(err, &malformed) || w.calls != 1 || w.closed != 1 {
			t.Errorf("ambiguous identity: accepted=%v error=%T", got != nil, err)
		}
	}
	w := &modernRouterWire{t: t, path: "/api/2.0/virtual_routers/r-1/", body: `{"uuid":"r-1","resource_uri":"/api/2.0/virtual_routers/r-1/","configuration":{"services":{"X":1,"x":2}},"state":"started","status":"started","registration_status":"registered","config_status":"in_sync","desired_configuration_version":12,"applied_configuration_version":11}`}
	s := modernRouterTestClient(w).ModernVirtualRouters()
	a, _, err := s.GetRaw(context.Background(), "r-1")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.GetRaw(context.Background(), "r-1")
	if err != nil {
		t.Fatal(err)
	}
	a["configuration"][0] = '!'
	if string(b["configuration"]) != `{"services":{"X":1,"x":2}}` || string(b["state"]) != `"started"` || string(b["status"]) != `"started"` || string(b["registration_status"]) != `"registered"` || string(b["config_status"]) != `"in_sync"` || string(b["desired_configuration_version"]) != "12" || string(b["applied_configuration_version"]) != "11" || w.calls != 2 || w.closed != 2 {
		t.Fatal("raw configuration, versions or independent results lost")
	}
}

func TestModernRouterTransportBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		code                      int
		nilBody, transportFailure bool
	}{
		{"empty redirect", 302, true, false}, {"empty success", 200, true, false}, {"response with error", 200, false, true}, {"private redirect", 307, false, false}, {"pending capabilities", 503, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() != nil {
					t.Fatal("panic while handling a custom transport response")
				}
			}()
			calls := 0
			body := &modernReviewBody{r: strings.NewReader(`[{"error_type":"SERVICE_CAPABILITIES_UNAVAILABLE","error_message":"pending"}]`)}
			cause := errors.New("synthetic transport")
			tr := modernBoundaryRT(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.RequestURI() != "/api/2.0/virtual_routers/private-id/service-capabilities/" {
					t.Fatal("unexpected action path")
				}
				h := make(http.Header)
				h.Set("Location", "/api/2.0/virtualrouters/private-id/")
				h.Set("X-Request-ID", "receipt")
				resp := &http.Response{StatusCode: tc.code, Header: h, Request: r}
				if !tc.nilBody {
					resp.Body = body
				}
				if tc.transportFailure {
					return resp, cause
				}
				return resp, nil
			})
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: tr}))
			v, resp, err := c.ModernVirtualRouters().ServiceCapabilitiesRaw(context.Background(), "private-id")
			if calls != 1 || v != nil || err == nil || (!tc.nilBody && body.closes != 1) {
				t.Fatalf("sends=%d closes=%d err=%T", calls, body.closes, err)
			}
			if tc.code/100 == 3 && (err != ErrModernVirtualRouterRedirect || body.reads != 0 || strings.Contains(err.Error(), "private-id")) {
				t.Error("redirect not refused without disclosure")
			}
			if tc.transportFailure && !errors.Is(err, cause) {
				t.Fatal("lost transport cause")
			}
			if tc.code == 503 {
				var api *ErrorResponse
				if !errors.As(err, &api) || resp == nil || resp.StatusCode != 503 || resp.RequestID != "receipt" || len(api.Errors) != 1 || api.Errors[0].Type != "SERVICE_CAPABILITIES_UNAVAILABLE" {
					t.Fatal("pending capability status lost")
				}
			}
		})
	}
}

func TestModernRouterExactReadBound(t *testing.T) {
	for _, extra := range []int{0, 1, 100} {
		start := `{"objects":[],"meta":{}}`
		reader := strings.NewReader(start + strings.Repeat(" ", modernRouterResponseLimit-len(start)+extra))
		body := &modernReviewBody{r: reader}
		calls := 0
		tr := modernBoundaryRT(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 200, Body: body, Header: make(http.Header), Request: r, ContentLength: -1}, nil
		})
		c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: tr}))
		v, _, err := c.ModernVirtualRouters().ListRaw(context.Background(), nil)
		var malformed *ModernVirtualRouterResponseError
		if (extra == 0 && (err != nil || v == nil)) || (extra > 0 && (!errors.As(err, &malformed) || v != nil)) || calls != 1 || body.closes != 1 || reader.Len() != max(0, extra-1) {
			t.Fatalf("extra=%d unread=%d sends=%d closes=%d err=%T", extra, reader.Len(), calls, body.closes, err)
		}
	}
}
