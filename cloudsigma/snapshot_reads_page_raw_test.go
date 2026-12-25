package cloudsigma

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type snapshotReadTransport struct {
	t                 *testing.T
	path, query, body string
	calls, closed     int
	code              int
}
type snapshotReadBody struct {
	*strings.Reader
	close func()
}

func (b *snapshotReadBody) Close() error { b.close(); return nil }
func (w *snapshotReadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if r.Method != http.MethodGet || r.URL.Path != w.path || r.URL.RawQuery != w.query || r.Body != nil && r.Body != http.NoBody {
		w.t.Fatalf("wire %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
	}
	if r.Header.Get("Authorization") != "Bearer synthetic" {
		w.t.Fatal("authorization")
	}
	return &http.Response{StatusCode: w.code, Header: make(http.Header), Body: &snapshotReadBody{strings.NewReader(w.body), func() { w.closed++ }}, Request: r}, nil
}
func snapshotReadClient(w *snapshotReadTransport) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/custom/api/2.0/"), WithHTTPClient(&http.Client{Transport: w}))
}
func TestSnapshotReadPagesWireAndRaw(t *testing.T) {
	large := `{"meta":{"limit":2,"offset":0,"total_count":9007199254740993,"next":"https://evil.invalid/"},"objects":[{"n":9007199254740993.0001,"empty":"","nil":null}],"future":null}`
	for _, tc := range []struct {
		name, path, query string
		remote, detail    bool
		opts              *SnapshotDetailPageOptions
	}{
		{"local-summary", "/custom/api/2.0/snapshots/", "", false, false, nil},
		{"remote-summary", "/custom/api/2.0/remotesnapshots/", "", true, false, nil},
		{"local-detail-filter", "/custom/api/2.0/snapshots/detail/", "drive=drive-1&fields=uuid%2Cname&limit=0&offset=4", false, true, &SnapshotDetailPageOptions{Limit: ptrInt(0), Offset: ptrInt(4), Fields: []string{"uuid", "name"}, Drive: "drive-1"}},
		{"remote-detail-filter", "/custom/api/2.0/remotesnapshots/detail/", "drive=drive-1&fields=uuid%2Cname&limit=0&offset=4", true, true, &SnapshotDetailPageOptions{Limit: ptrInt(0), Offset: ptrInt(4), Fields: []string{"uuid", "name"}, Drive: "drive-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &snapshotReadTransport{t: t, path: tc.path, query: tc.query, body: large, code: 200}
			c := snapshotReadClient(w)
			var got *SnapshotCollectionRaw
			var resp *Response
			var err error
			if tc.detail {
				if tc.remote {
					got, resp, err = c.RemoteSnapshots.ListDetailPage(context.Background(), tc.opts)
				} else {
					got, resp, err = c.Snapshots.ListDetailPage(context.Background(), tc.opts)
				}
			} else {
				var o *SnapshotSummaryPageOptions
				if tc.remote {
					got, resp, err = c.RemoteSnapshots.ListSummaryPage(context.Background(), o)
				} else {
					got, resp, err = c.Snapshots.ListSummaryPage(context.Background(), o)
				}
			}
			if err != nil || resp == nil || resp.StatusCode != 200 || got == nil || w.calls != 1 || w.closed != 1 {
				t.Fatalf("result %v %v %v %+v", got, resp, err, w)
			}
			if string((*got)["meta"]) != `{"limit":2,"offset":0,"total_count":9007199254740993,"next":"https://evil.invalid/"}` || string((*got)["objects"]) != `[{"n":9007199254740993.0001,"empty":"","nil":null}]` {
				t.Fatal("raw response changed", got)
			}
		})
	}
}
func ptrInt(i int) *int { return &i }
func TestSnapshotReadPagesInvalidAndErrors(t *testing.T) {
	w := &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", code: 200, body: `{"objects":[]}`}
	c := snapshotReadClient(w)
	for _, o := range []*SnapshotDetailPageOptions{{Limit: ptrInt(-1)}, {Offset: ptrInt(-1)}, {Drive: "../x"}, {Drive: "a?b"}, {Fields: []string{"uuid,meta"}}, {Fields: []string{"uuid", "uuid"}}} {
		if v, r, e := c.RemoteSnapshots.ListDetailPage(context.Background(), o); e == nil || v != nil || r != nil || w.calls != 0 {
			t.Fatal("invalid request dispatched", o, e)
		}
	}
	for _, body := range []string{`null`, `[]`, `{}`, `{"objects":null}`, `{"objects":{}}`, `{"objects":[],"meta":[]}`} {
		w = &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", body: body, code: 200}
		if v, _, e := snapshotReadClient(w).RemoteSnapshots.ListSummaryPage(context.Background(), nil); e == nil || v != nil || w.calls != 1 || w.closed != 1 {
			t.Fatal("malformed envelope", body, e)
		}
	}
	w = &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", body: `[]`, code: 503}
	v, r, e := snapshotReadClient(w).RemoteSnapshots.ListSummaryPage(context.Background(), nil)
	if v != nil || r == nil || r.StatusCode != 503 || e == nil || w.closed != 1 {
		t.Fatal("http error", v, r, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w = &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", code: 200}
	_, _, e = snapshotReadClient(w).RemoteSnapshots.ListSummaryPage(ctx, nil)
	if !errors.Is(e, context.Canceled) || w.calls > 1 {
		t.Fatal("cancellation", e, w.calls)
	}
}
