package cloudsigma

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSnapshotReadPagesParentBoundaries(t *testing.T) {
	for _, body := range []string{
		`{"objects":[null]}`, `{"objects":[4]}`, `{"objects":[[]]}`,
		`{"objects":[],"objects":[]}`, `{"objects":[]} trailing`, `{"objects":[]} {}`,
	} {
		w := &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", code: 200, body: body}
		initial := SnapshotCollectionRaw{"keep": []byte(`true`)}
		err := initial.UnmarshalJSON([]byte(body))
		if err == nil || string(initial["keep"]) != "true" || len(initial) != 1 {
			t.Fatalf("receiver not atomic for %s: %v %#v", body, err, initial)
		}
		got, _, callErr := snapshotReadClient(w).RemoteSnapshots.ListSummaryPage(context.Background(), nil)
		if callErr == nil || got != nil || w.calls != 1 || w.closed != 1 {
			t.Fatalf("accepted malformed body %s: %#v %v calls=%d", body, got, callErr, w.calls)
		}
	}
	for _, location := range []string{"/api/2.0/snapshots/", "https://other.invalid/api/2.0/remotesnapshots/"} {
		w := &snapshotReadTransport{t: t, path: "/custom/api/2.0/remotesnapshots/", code: 302, body: `{"objects":[]}`}
		w.t = t
		w.body = `{"objects":[]}`
		// The first transport returns its Location and must never be followed.
		c := snapshotReadClient(w)
		c.httpClient = &http.Client{Transport: snapshotRedirectTransport{base: w, location: location}}
		got, resp, err := c.RemoteSnapshots.ListSummaryPage(context.Background(), nil)
		if err == nil || got != nil || resp == nil || resp.StatusCode != 302 || w.calls != 1 || w.closed != 1 {
			t.Fatalf("redirect followed: %v %v calls=%d", got, err, w.calls)
		}
	}
}

type snapshotRedirectTransport struct {
	base     *snapshotReadTransport
	location string
}

func (r snapshotRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.base.calls++
	if r.base.calls > 1 {
		return nil, errors.New("redirect was dispatched")
	}
	h := make(http.Header)
	h.Set("Location", r.location)
	return &http.Response{StatusCode: 302, Header: h, Body: &snapshotReadBody{strings.NewReader(`{"objects":[]}`), func() { r.base.closed++ }}, Request: req}, nil
}

func TestSnapshotSummaryQuerySemantics(t *testing.T) {
	for _, tc := range []struct {
		name, path, query string
		opts              *SnapshotSummaryPageOptions
	}{
		{"local-default", "/custom/api/2.0/snapshots/", "", nil},
		{"remote-default", "/custom/api/2.0/remotesnapshots/", "", nil},
		{"explicit-zero", "/custom/api/2.0/snapshots/", "fields=uuid%2Cname&limit=0&offset=0", &SnapshotSummaryPageOptions{Limit: ptrInt(0), Offset: ptrInt(0), Fields: []string{"uuid", "name"}}},
		{"projection-only", "/custom/api/2.0/remotesnapshots/", "fields=uuid", &SnapshotSummaryPageOptions{Fields: []string{"uuid"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &snapshotReadTransport{t: t, path: tc.path, query: tc.query, code: 200, body: `{"objects":[]}`}
			o := tc.opts
			var limit, offset int
			var fields []string
			if o != nil && o.Limit != nil {
				limit = *o.Limit
			}
			if o != nil && o.Offset != nil {
				offset = *o.Offset
			}
			if o != nil {
				fields = append(fields, o.Fields...)
			}
			c := snapshotReadClient(w)
			var got *SnapshotCollectionRaw
			var resp *Response
			var err error
			if strings.Contains(tc.path, "remotesnapshots") {
				got, resp, err = c.RemoteSnapshots.ListSummaryPage(context.Background(), o)
			} else {
				got, resp, err = c.Snapshots.ListSummaryPage(context.Background(), o)
			}
			if err != nil || got == nil || resp == nil || w.calls != 1 || w.closed != 1 {
				t.Fatalf("wire count: %+v", w)
			}
			if o != nil && ((o.Limit != nil && *o.Limit != limit) || (o.Offset != nil && *o.Offset != offset) || strings.Join(o.Fields, ",") != strings.Join(fields, ",")) {
				t.Fatal("options mutated")
			}
		})
	}
	w := &snapshotReadTransport{t: t, path: "/custom/api/2.0/snapshots/", code: 200, body: `{"objects":[]}`}
	_, _, err := snapshotReadClient(w).Snapshots.ListSummaryPage(context.Background(), &SnapshotSummaryPageOptions{Fields: []string{"bad.value"}})
	if err == nil || w.calls != 0 {
		t.Fatalf("invalid summary options dispatched: %v", err)
	}
}
