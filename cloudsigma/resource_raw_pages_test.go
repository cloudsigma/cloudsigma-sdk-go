package cloudsigma_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

const rawPageCanary = "SYNTHETIC_RAW_PAGE_CANARY"

type rawPageWire struct {
	t              *testing.T
	path, body     string
	status         int
	header         http.Header
	calls, closed  int
	err            error
	requestHeaders http.Header
}

func (w *rawPageWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "example.invalid" || r.URL.RequestURI() != w.path || r.Body != nil || r.GetBody != nil || r.ContentLength != 0 {
		w.t.Fatal("unexpected request shape")
	}
	w.requestHeaders = r.Header.Clone()
	if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Accept-Encoding") != "identity" {
		w.t.Fatal("unexpected request credentials or encoding")
	}
	if w.err != nil {
		return nil, w.err
	}
	h := w.header.Clone()
	if h == nil {
		h = make(http.Header)
	}
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json")
	}
	return &http.Response{StatusCode: w.status, Header: h, ContentLength: int64(len(w.body)), Body: &rawPageBody{Reader: strings.NewReader(w.body), wire: w}, Request: r}, nil
}

type rawPageBody struct {
	io.Reader
	wire *rawPageWire
}

func (b *rawPageBody) Close() error { b.wire.closed++; return nil }
func rawPageClient(w *rawPageWire) *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
}
func rawPageEmpty() string { return `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}` }

func TestRawResourcePageWireAndBytes(t *testing.T) {
	body := `{"meta":{"limit":0,"offset":0,"total_count":1},"objects":[{"note":"` + rawPageCanary + `"}]}`
	for _, tc := range []struct {
		name, path string
		call       func(*sdk.Client, *sdk.RawPageOptions) (*sdk.RawResourcePage, *sdk.Response, error)
	}{
		{"summary", "/api/2.0/servers/?limit=0&offset=0", func(c *sdk.Client, o *sdk.RawPageOptions) (*sdk.RawResourcePage, *sdk.Response, error) {
			return c.Servers.ListSummaryRawPage(context.Background(), o)
		}},
		{"server-detail", "/api/2.0/servers/detail/?limit=0&offset=0", func(c *sdk.Client, o *sdk.RawPageOptions) (*sdk.RawResourcePage, *sdk.Response, error) {
			return c.Servers.ListDetailRawPage(context.Background(), o)
		}},
		{"drive-detail", "/api/2.0/drives/detail/?limit=0&offset=0", func(c *sdk.Client, o *sdk.RawPageOptions) (*sdk.RawResourcePage, *sdk.Response, error) {
			return c.Drives.ListDetailRawPage(context.Background(), o)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &rawPageWire{t: t, path: tc.path, body: body, status: 200}
			zero, off := 0, 0
			p, r, err := tc.call(rawPageClient(w), &sdk.RawPageOptions{Limit: &zero, Offset: &off})
			if err != nil || p == nil || r == nil || r.StatusCode != 200 || w.calls != 1 || w.closed != 1 {
				t.Fatal("synthetic page request failed")
			}
			got := p.Bytes()
			if string(got) != body {
				t.Fatal("page bytes differ from exact synthetic body")
			}
			got[0] ^= 0xff
			if string(p.Bytes()) != body {
				t.Fatal("Bytes did not return independent copies")
			}
			for _, s := range []string{fmt.Sprint(p), fmt.Sprintf("%#v", p), fmt.Sprintf("%+v", struct {
				Page *sdk.RawResourcePage
				Bad  any
			}{p, []byte(rawPageCanary)})} {
				if strings.Contains(s, rawPageCanary) {
					t.Fatal("formatted page leaked payload")
				}
			}
			j, e := json.Marshal(p)
			if e != nil || strings.Contains(string(j), rawPageCanary) {
				t.Fatal("JSON formatting leaked payload")
			}
			if zero != 0 || off != 0 {
				t.Fatal("caller options changed")
			}
		})
	}
}

func TestRawResourcePageOmissionAndPrevalidation(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		opts       *sdk.RawPageOptions
	}{
		{"omitted", "/api/2.0/servers/", nil},
		{"limit-zero", "/api/2.0/servers/?limit=0", &sdk.RawPageOptions{Limit: rawPageInt(0)}},
		{"offset", "/api/2.0/servers/?offset=7", &sdk.RawPageOptions{Offset: rawPageInt(7)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &rawPageWire{t: t, path: tc.path, body: rawPageEmpty(), status: 200}
			if _, _, e := rawPageClient(w).Servers.ListSummaryRawPage(context.Background(), tc.opts); e != nil || w.calls != 1 {
				t.Fatal("query contract")
			}
		})
	}
	w := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: 200}
	c := rawPageClient(w)
	var nilCtx context.Context
	if _, _, e := c.Servers.ListSummaryRawPage(nilCtx, nil); !errors.Is(e, sdk.ErrEmptyArgument) {
		t.Fatal("nil context class")
	}
	for _, o := range []*sdk.RawPageOptions{{Limit: rawPageInt(-1)}, {Offset: rawPageInt(-1)}} {
		if _, _, e := c.Servers.ListSummaryRawPage(context.Background(), o); !errors.Is(e, sdk.ErrRawPageInvalid) {
			t.Fatal("negative option class")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e := c.Drives.ListDetailRawPage(ctx, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation class")
	}
	var nilServers *sdk.ServersService
	var nilDrives *sdk.DrivesService
	if _, _, e := nilServers.ListSummaryRawPage(context.Background(), nil); !errors.Is(e, sdk.ErrRawPageInvalid) {
		t.Fatal("nil service class")
	}
	if _, _, e := nilDrives.ListDetailRawPage(context.Background(), nil); !errors.Is(e, sdk.ErrRawPageInvalid) {
		t.Fatal("nil service class")
	}
	if w.calls != 0 {
		t.Fatal("prevalidation reached transport")
	}
}
func rawPageInt(n int) *int { return &n }

func TestRawResourcePageRejectsResponsesAndCloses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		header http.Header
		want   error
	}{
		{"status", 503, rawPageCanary, nil, sdk.ErrRawPageResponse},
		{"redirect", 302, rawPageCanary, nil, sdk.ErrRawPageRedirect},
		{"content-type", 200, rawPageEmpty(), http.Header{"Content-Type": []string{"text/plain"}}, sdk.ErrRawPageResponse},
		{"malformed", 200, `{"meta":{},"objects":[]}`, nil, sdk.ErrRawPageResponse},
		{"trailing", 200, rawPageEmpty() + ` {}`, nil, sdk.ErrRawPageResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &rawPageWire{t: t, path: "/api/2.0/drives/detail/", body: tc.body, status: tc.status, header: tc.header}
			p, r, e := rawPageClient(w).Drives.ListDetailRawPage(context.Background(), nil)
			if !errors.Is(e, tc.want) || p != nil {
				t.Fatal("response accepted or wrong error class")
			}
			if r != nil && strings.Contains(fmt.Sprintf("%+v", r), rawPageCanary) {
				t.Fatal("response leaked body")
			}
			if w.closed != 1 {
				t.Fatal("response body not closed")
			}
			if strings.Contains(fmt.Sprint(e), rawPageCanary) {
				t.Fatal("error leaked body")
			}
		})
	}
	w := &rawPageWire{t: t, path: "/api/2.0/servers/", err: errors.New(rawPageCanary)}
	if _, _, e := rawPageClient(w).Servers.ListSummaryRawPage(context.Background(), nil); !errors.Is(e, sdk.ErrRawPageTransport) || strings.Contains(fmt.Sprint(e), rawPageCanary) {
		t.Fatal("transport error contract")
	}
}

func TestRawResourcePageBoundsAndInvalidEnvelope(t *testing.T) {
	for _, n := range []int{4096, 4097} {
		body := `{"meta":{"limit":0,"offset":0,"total_count":` + fmt.Sprint(n) + `},"objects":[` + strings.TrimSuffix(strings.Repeat(`{},`, n), ",") + `]}`
		w := &rawPageWire{t: t, path: "/api/2.0/drives/detail/", body: body, status: 200}
		p, _, e := rawPageClient(w).Drives.ListDetailRawPage(context.Background(), nil)
		if (n == 4096 && (e != nil || p == nil)) || (n == 4097 && !errors.Is(e, sdk.ErrRawPageResponse)) {
			t.Fatal("row bound contract")
		}
	}
	valid := rawPageEmpty()
	inflated := strings.Replace(valid, `"objects":[]`, `"objects":[{"pad":"`+strings.Repeat("x", 8<<20)+`"}]`, 1)
	w := &rawPageWire{t: t, path: "/api/2.0/servers/", body: inflated, status: 200}
	if _, _, e := rawPageClient(w).Servers.ListSummaryRawPage(context.Background(), nil); !errors.Is(e, sdk.ErrRawPageResponse) {
		t.Fatal("oversized body accepted")
	}
	for _, body := range []string{`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[null]}`, `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[],"objects":[]}`, `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[],"Meta":{}}`, `{"meta":{"limit":-1,"offset":0,"total_count":0},"objects":[]}`} {
		w := &rawPageWire{t: t, path: "/api/2.0/servers/", body: body, status: 200}
		if _, _, e := rawPageClient(w).Servers.ListSummaryRawPage(context.Background(), nil); !errors.Is(e, sdk.ErrRawPageResponse) {
			t.Fatal("invalid envelope accepted")
		}
	}
}
