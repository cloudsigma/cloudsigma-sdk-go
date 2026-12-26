package cloudsigma_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type snapCloneTransport struct {
	t                            *testing.T
	wantPath, wantBody, response string
	status, calls, closes        int
	readErr                      error
	redirect                     bool
}
type snapCloneBody struct {
	io.Reader
	close func()
}

func (b snapCloneBody) Close() error { b.close(); return nil }
func (w *snapCloneTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != "POST" || r.URL.RequestURI() != w.wantPath {
		w.t.Errorf("route %s %s", r.Method, r.URL.RequestURI())
	}
	if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
		w.t.Error("headers")
	}
	b, _ := io.ReadAll(r.Body)
	if !bytes.Equal(b, []byte(w.wantBody)) {
		w.t.Errorf("body %q want %q", b, w.wantBody)
	}
	if w.readErr != nil {
		return nil, w.readErr
	}
	if w.redirect {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"%zz"}}, Body: snapCloneBody{strings.NewReader("redirect"), func() { w.closes++ }}, Request: r}, nil
	}
	return &http.Response{StatusCode: w.status, Header: make(http.Header), Body: snapCloneBody{strings.NewReader(w.response), func() { w.closes++ }}, Request: r}, nil
}
func snapCloneClient(w *snapCloneTransport) *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
}
func ptr[T any](v T) *T { return &v }
func TestSnapshotCloneOptionsRoutesAndPresence(t *testing.T) {
	cases := []struct {
		remote bool
		body   string
		opts   *sdk.SnapshotCloneOptions
		path   string
	}{
		{false, "{}\n", nil, "/custom/api/2.0/snapshots/snap-1/action/?do=clone"},
		{true, "{\"name\":\"\",\"media\":\"disk\",\"affinities\":[]}\n", &sdk.SnapshotCloneOptions{Name: ptr(""), Media: ptr("disk"), Affinities: ptr([]string{})}, "/custom/api/2.0/remotesnapshots/snap-1/action/?do=clone"},
		{true, "{}\n", &sdk.SnapshotCloneOptions{Avoid: []string{"host-a", "host-b"}}, "/custom/api/2.0/remotesnapshots/snap-1/action/?do=clone&avoid=host-a%2Chost-b"},
	}
	for _, tc := range cases {
		w := &snapCloneTransport{t: t, wantPath: tc.path, wantBody: tc.body, response: `{"uuid":"drive-1","resource_uri":"/api/2.0/drives/drive-1/","n":9007199254740993,"x":null}`, status: 202}
		c := snapCloneClient(w)
		var v map[string]json.RawMessage
		var r *sdk.Response
		var e error
		if tc.remote {
			v, r, e = c.RemoteSnapshots.CloneWithOptions(context.Background(), "snap-1", tc.opts)
		} else {
			v, r, e = c.Snapshots.CloneWithOptions(context.Background(), "snap-1", tc.opts)
		}
		if e != nil || r == nil || r.StatusCode != 202 || w.calls != 1 || w.closes != 1 || string(v["n"]) != "9007199254740993" || string(v["x"]) != "null" {
			t.Fatalf("clone %v %v %v", v, r, e)
		}
	}
}
func TestSnapshotCloneOptionsPreflightAndUncertain(t *testing.T) {
	for _, id := range []string{"../x", "a/b", ""} {
		w := &snapCloneTransport{t: t}
		_, _, e := snapCloneClient(w).RemoteSnapshots.CloneWithOptions(context.Background(), id, nil)
		if e == nil || w.calls != 0 {
			t.Fatalf("id %q: %v", id, e)
		}
	}
	w := &snapCloneTransport{t: t}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, e := snapCloneClient(w).Snapshots.CloneWithOptions(ctx, "snap-1", nil)
	if !errors.Is(e, context.Canceled) || w.calls != 0 {
		t.Fatal("pre-cancel", e, w.calls)
	}
	for _, body := range []string{"null", "[]", "{} {}", `{"uuid":null}`, `{"uuid":"a","uuid":"b"}`, `{"uuid":"a","resource_uri":"/api/2.0/drives/b/"}`, strings.Repeat(" ", 4<<20) + "{}"} {
		w = &snapCloneTransport{t: t, wantPath: "/custom/api/2.0/remotesnapshots/snap-1/action/?do=clone", wantBody: "{}\n", response: body, status: 202}
		v, _, e := snapCloneClient(w).RemoteSnapshots.CloneWithOptions(context.Background(), "snap-1", nil)
		if e == nil || v != nil || w.calls != 1 || w.closes != 1 {
			t.Fatalf("bad ack len=%d err=%v", len(body), e)
		}
	}
	w = &snapCloneTransport{t: t, wantPath: "/custom/api/2.0/snapshots/snap-1/action/?do=clone", wantBody: "{}\n", redirect: true}
	_, _, e = snapCloneClient(w).Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
	if !errors.Is(e, sdk.ErrSnapshotCloneRedirect) || w.calls != 1 || w.closes != 1 {
		t.Fatal("redirect", e, w.calls, w.closes)
	}
	sentinel := errors.New("transport test sentinel")
	w = &snapCloneTransport{t: t, wantPath: "/custom/api/2.0/snapshots/snap-1/action/?do=clone", wantBody: "{}\n", readErr: sentinel}
	_, _, e = snapCloneClient(w).Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
	if !errors.Is(e, sentinel) || w.calls != 1 {
		t.Fatal("transport", e)
	}
}
