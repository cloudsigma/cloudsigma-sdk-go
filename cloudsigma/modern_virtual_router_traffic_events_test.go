package cloudsigma

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type trafficEventsWire struct {
	t             *testing.T
	want          string
	headers       http.Header
	body          string
	calls, closes int
}
type trafficEventsBody struct {
	r io.Reader
	w *trafficEventsWire
}

func (b *trafficEventsBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *trafficEventsBody) Close() error               { b.w.closes++; return nil }
func (w *trafficEventsWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != "GET" || r.URL.RequestURI() != w.want || r.Body != http.NoBody {
		w.t.Errorf("wire mismatch: %s %s", r.Method, r.URL.RequestURI())
	}
	h := w.headers.Clone()
	if h == nil {
		h = make(http.Header)
	}
	return &http.Response{StatusCode: 200, Header: h, Body: &trafficEventsBody{strings.NewReader(w.body), w}, Request: r}, nil
}
func TestModernTrafficEventsOnePagePreservesBytes(t *testing.T) {
	app := "alpha+beta&gamma/雪,ok"
	q := "after=0&application=alpha%2Bbeta%26gamma%2F%E9%9B%AA%2Cok&format=ndjson&limit=2"
	w := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?" + q, body: "{\"future\":9007199254740993}\r\n{\"x\":1}", headers: http.Header{"Content-Type": {"application/x-ndjson"}, "X-Next-Cursor": {"900719925474099312345678"}, "X-Has-More": {"true"}, "X-Cursor-Gap": {"false"}, "X-Source-Gaps": {"0"}}}
	p, _, err := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 2, Format: "ndjson", Application: app})
	if err != nil || p == nil || string(p.Data) != w.body || p.NextCursor == nil || *p.NextCursor != "900719925474099312345678" || p.HasMore == nil || !*p.HasMore || p.CursorGap == nil || *p.CursorGap || p.SourceGaps == nil || *p.SourceGaps != "0" || w.calls != 1 || w.closes != 1 {
		t.Fatalf("page=%#v err=%v calls=%d closes=%d", p, err, w.calls, w.closes)
	}
}
func TestModernTrafficEventsRejectBeforeDispatch(t *testing.T) {
	w := &trafficEventsWire{t: t}
	s := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters()
	base := ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"}
	for _, o := range []ModernVirtualRouterTrafficEventsOptions{{Limit: 0, Format: "json"}, {Limit: 1, Format: "bad"}, {Limit: 1, Format: "json", After: "+1"}, {Limit: 1, Format: "json", After: "01"}, {Limit: 1, Format: "json", Application: "x\ny"}} {
		if _, _, e := s.TrafficEventsRaw(context.Background(), "router-id", o); e == nil {
			t.Errorf("accepted %#v", o)
		}
	}
	_ = base
	if w.calls != 0 {
		t.Fatalf("invalid input dispatched %d", w.calls)
	}
}
func TestModernTrafficEventsRejectMetadataConflictAndAmbiguousHeader(t *testing.T) {
	cases := []struct {
		body    string
		headers http.Header
	}{{`{"has_more":false}`, http.Header{"Content-Type": {"application/json"}, "X-Has-More": {"true"}}}, {`{"has_more":false}`, http.Header{"Content-Type": {"application/json"}, "X-Has-More": {"false", "true"}}}, {`{"next_cursor":"8","has_more":true}`, http.Header{"Content-Type": {"application/json"}, "X-Next-Cursor": {"9"}}}}
	for i, c := range cases {
		w := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?after=0&format=json&limit=1", headers: c.headers, body: c.body}
		_, _, e := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
		if e == nil || w.calls != 1 || w.closes != 1 {
			t.Errorf("case %d err=%v calls=%d closes=%d", i, e, w.calls, w.closes)
		}
	}
}
func TestModernTrafficEventsCursorMustAdvance(t *testing.T) {
	for _, cursor := range []string{"0", "4"} {
		w := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?after=4&format=json&limit=1", body: `{"next_cursor":"` + cursor + `","has_more":true}`, headers: http.Header{"Content-Type": {"application/json"}}}
		_, _, e := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{After: "4", Limit: 1, Format: "json"})
		if e == nil {
			t.Errorf("accepted non-advancing cursor %s", cursor)
		}
	}
}
