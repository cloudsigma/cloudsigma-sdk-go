package cloudsigma

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestModernTrafficEventsJSONCursorNumberAndExactBytes(t *testing.T) {
	body := `{"next_cursor":900719925474099312345678,"has_more":false,"cursor_gap":false,"event":{"n":1.2300}}`
	w := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?after=0&format=json&limit=1", body: body, headers: http.Header{"content-type": {"application/json"}}}
	p, _, err := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if err != nil || p == nil || string(p.Data) != body || p.NextCursor == nil || *p.NextCursor != "900719925474099312345678" || w.calls != 1 || w.closes != 1 {
		t.Fatalf("page=%#v err=%v calls=%d closes=%d", p, err, w.calls, w.closes)
	}
}
func TestModernTrafficEventsCSVExactAndConflictingGap(t *testing.T) {
	body := "a,b\n=1,\"x,y\"\r\n"
	w := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?after=0&format=csv&limit=1", body: body, headers: http.Header{"CONTENT-TYPE": {"text/csv"}, "X-Cursor-Gap": {"false"}, "X-Has-More": {"false"}}}
	p, _, err := NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "csv"})
	if err != nil || p == nil || string(p.Data) != body || w.calls != 1 || w.closes != 1 {
		t.Fatalf("page=%#v err=%v", p, err)
	}
	w2 := &trafficEventsWire{t: t, want: "/api/2.0/virtual_routers/router-id/traffic-reporting/events/?after=0&format=json&limit=1", body: `{"cursor_gap":true}`, headers: http.Header{"Content-Type": {"application/json"}, "X-Cursor-Gap": {"false"}}}
	_, _, err = NewClient(NewTokenCredentialsProvider("offline-token"), WithHTTPClient(&http.Client{Transport: w2})).ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router-id", ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json"})
	if err == nil || strings.Contains(err.Error(), "true") {
		t.Fatalf("conflict not rejected safely: %v", err)
	}
}
