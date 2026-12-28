package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type placementWire struct {
	status                           int
	body                             string
	seen                             int
	method, path, query, requestBody string
	closed                           int
}

func (w *placementWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.seen++
	w.method = r.Method
	w.path = r.URL.Path
	w.query = r.URL.RawQuery
	b, _ := io.ReadAll(r.Body)
	w.requestBody = string(b)
	return &http.Response{StatusCode: w.status, Header: http.Header{"Content-Type": []string{"application/json; charset=utf-8"}, http.CanonicalHeaderKey(headerRequestID): []string{"synthetic-request"}}, Body: &placementBody{Reader: strings.NewReader(w.body), wire: w}, Request: r}, nil
}

type placementBody struct {
	io.Reader
	wire *placementWire
}

func (b *placementBody) Close() error { b.wire.closed++; return nil }

type placementCred struct{ calls int }

func (p *placementCred) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}
func placementClient(w *placementWire, p *placementCred) *Client {
	return NewClient(p, WithEndpoint("https://example.invalid/custom/api/2.0/"), WithHTTPClient(&http.Client{Transport: w}))
}

func TestDrivePlacementCreateExact(t *testing.T) {
	w := &placementWire{status: 201, body: `{"objects":[{"uuid":"drive-a"},{"uuid":"drive-b"}]}`}
	p := new(placementCred)
	c := placementClient(w, p)
	got, resp, err := c.Drives.CreateWithAvoid(context.Background(), &DriveCreateRequest{Drives: []Drive{{Name: "data"}, {Name: "second"}}}, []string{"host-a", "drive-b", "host-a"})
	if err != nil || resp == nil || resp.RequestID != "synthetic-request" || resp.Request != nil || len(got) != 2 || got[1].UUID != "drive-b" {
		t.Fatal("create acknowledgement mismatch")
	}
	if w.seen != 1 || w.closed != 1 || w.method != "POST" || w.path != "/custom/api/2.0/drives/" || w.query != "avoid=host-a%2Cdrive-b%2Chost-a" || p.calls != 1 || !strings.Contains(w.requestBody, `"objects"`) {
		t.Fatal("create wire mismatch")
	}
}
func TestDrivePlacementCloneExact(t *testing.T) {
	w := &placementWire{status: 202, body: `{"objects":[{"uuid":"drive-c"}]}`}
	p := new(placementCred)
	c := placementClient(w, p)
	yes := true
	options := &DriveCloneOptions{Definition: &Drive{Name: "copy"}, AllowMultimount: &yes}
	got, resp, err := c.Drives.CloneWithAvoid(context.Background(), "source-id", options, []string{"host-b", "host-a"})
	if err != nil || resp == nil || got == nil || got.UUID != "drive-c" {
		t.Fatal("clone acknowledgement mismatch")
	}
	if w.seen != 1 || w.closed != 1 || w.method != "POST" || w.path != "/custom/api/2.0/drives/source-id/action/" || w.query != "do=clone&avoid=host-b%2Chost-a" || p.calls != 1 || !strings.Contains(w.requestBody, `"allow_multimount":true`) {
		t.Fatal("clone wire mismatch")
	}
}
func TestDrivePlacementPreflight(t *testing.T) {
	for _, tc := range []struct {
		create bool
		id     string
		hints  []string
		empty  bool
	}{{create: true, empty: true}, {create: true, hints: []string{"bad/id"}}, {id: "detail"}, {id: "source", hints: []string{""}}, {id: "source", hints: make([]string, 257)}} {
		w := new(placementWire)
		p := new(placementCred)
		c := placementClient(w, p)
		var err error
		if tc.create {
			payload := &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}
			if tc.empty {
				payload.Drives = nil
			}
			_, _, err = c.Drives.CreateWithAvoid(context.Background(), payload, tc.hints)
		} else {
			_, _, err = c.Drives.CloneWithAvoid(context.Background(), tc.id, nil, tc.hints)
		}
		if err == nil || w.seen != 0 || p.calls != 0 {
			t.Fatal("preflight was not local")
		}
	}
}
func TestDrivePlacementCardinality(t *testing.T) {
	for _, tc := range []struct {
		sent int
		body string
	}{
		{1, `{"objects":[{"uuid":"one"},{"uuid":"two"}]}`},
		{2, `{"objects":[{"uuid":"one"}]}`},
	} {
		w := &placementWire{status: 201, body: tc.body}
		c := placementClient(w, new(placementCred))
		payload := &DriveCreateRequest{Drives: make([]Drive, tc.sent)}
		got, resp, err := c.Drives.CreateWithAvoid(context.Background(), payload, nil)
		if !errors.Is(err, ErrDrivePlacementResponse) || got != nil || resp != nil || w.closed != 1 {
			t.Fatal("create cardinality mismatch accepted")
		}
	}
}

func TestDrivePlacementMalformedAck(t *testing.T) {
	for _, body := range []string{`{"objects":[]}`, `{"objects":[{"uuid":"x"},{"uuid":"x"}]}`, `{"objects":[{"UUID":"x"}]}`, `{"objects":[{"uuid":" "}]}`, `{"objects":[{"uuid":"x"}],"extra":true}`, `{"objects":[{"uuid":"x","uuid":"y"}]}`} {
		w := &placementWire{status: 201, body: body}
		c := placementClient(w, new(placementCred))
		got, resp, err := c.Drives.CreateWithAvoid(context.Background(), &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}, nil)
		if !errors.Is(err, ErrDrivePlacementResponse) || got != nil || resp != nil || w.seen != 1 || w.closed != 1 {
			t.Fatal("malformed acknowledgement accepted")
		}
	}
}
func TestDrivePlacementRedirectRefused(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		w := &placementWire{status: code}
		p := new(placementCred)
		c := placementClient(w, p)
		got, resp, err := c.Drives.CreateWithAvoid(context.Background(), &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}, nil)
		if !errors.Is(err, ErrDriveCreateRedirect) || got != nil || resp != nil || w.seen != 1 || w.closed != 1 {
			t.Fatal("redirect not refused")
		}
	}
}

type emptyReadBody struct{ reads, closed int }

func (b *emptyReadBody) Read([]byte) (int, error) { b.reads++; return 0, nil }
func (b *emptyReadBody) Close() error             { b.closed++; return nil }

type emptyReadWire struct{ body *emptyReadBody }

func (w emptyReadWire) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 201, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: w.body, Request: r}, nil
}

type canceledReadBody struct {
	cancel context.CancelFunc
	done   bool
	closed int
}

func (b *canceledReadBody) Read(p []byte) (int, error) {
	if !b.done {
		b.done = true
		copy(p, `{"objects":[{"uuid":"ok"}]}`)
		b.cancel()
		return len(`{"objects":[{"uuid":"ok"}]}`), nil
	}
	return 0, io.EOF
}
func (b *canceledReadBody) Close() error { b.closed++; return nil }

type canceledReadWire struct{ body *canceledReadBody }

func (w canceledReadWire) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 201, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: w.body, Request: r}, nil
}
func TestDrivePlacementCanceledDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	b := &canceledReadBody{cancel: cancel}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/custom/api/2.0/"), WithHTTPClient(&http.Client{Transport: canceledReadWire{body: b}}))
	_, _, err := c.Drives.CreateWithAvoid(ctx, &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}, nil)
	if !errors.Is(err, context.Canceled) || b.closed != 1 {
		t.Fatal("read cancellation was masked")
	}
}
func TestDrivePlacementTimeoutSanitized(t *testing.T) {
	w := placementErrorWire{err: syntheticTimeout{}}
	c := placementClient(&placementWire{}, new(placementCred))
	c.httpClient.Transport = w
	_, _, err := c.Drives.CreateWithAvoid(context.Background(), &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}, nil)
	var timeout interface{ Timeout() bool }
	if !errors.As(err, &timeout) || !timeout.Timeout() || strings.Contains(err.Error(), "private") {
		t.Fatal("timeout class not preserved safely")
	}
}

type syntheticTimeout struct{}

func (syntheticTimeout) Error() string   { return "private transport detail" }
func (syntheticTimeout) Timeout() bool   { return true }
func (syntheticTimeout) Temporary() bool { return false }

type placementErrorWire struct{ err error }

func (w placementErrorWire) RoundTrip(*http.Request) (*http.Response, error) { return nil, w.err }

func TestDrivePlacementEmptyReadBound(t *testing.T) {
	b := new(emptyReadBody)
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/custom/api/2.0/"), WithHTTPClient(&http.Client{Transport: emptyReadWire{body: b}}))
	_, resp, err := c.Drives.CreateWithAvoid(context.Background(), &DriveCreateRequest{Drives: []Drive{{Name: "x"}}}, nil)
	if !errors.Is(err, ErrDrivePlacementResponse) || resp != nil || b.reads != 100 || b.closed != 1 {
		t.Fatal("empty-read bound mismatch")
	}
}
