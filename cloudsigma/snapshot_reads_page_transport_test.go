package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type pageRoundTripper func(*http.Request) (*http.Response, error)

func (f pageRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type trackedPageBody struct {
	data          io.Reader
	reads, closes int
}

func (b *trackedPageBody) Read(p []byte) (int, error) {
	b.reads++
	if b.data == nil {
		if b.reads <= 200 {
			return 0, nil
		}
		return 0, errors.New("test guard: too many empty reads")
	}
	return b.data.Read(p)
}
func (b *trackedPageBody) Close() error { b.closes++; return nil }

func TestSnapshotPageRedirectRefusalBeforeParse(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			body := &trackedPageBody{data: strings.NewReader(`{"objects":[]}`)}
			calls, callbacks := 0, 0
			hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }, Transport: pageRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				h := make(http.Header)
				h.Set("Location", "https://bad%2fprivate.invalid/secret")
				h.Set("X-Request-ID", "test-read")
				return &http.Response{StatusCode: code, Body: body, Header: h, Request: r}, nil
			})}
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(hc))
			got, resp, err := c.RemoteSnapshots.ListSummaryPage(context.Background(), nil)
			if err == nil || got != nil || resp == nil || resp.StatusCode != code || resp.RequestID != "test-read" || strings.Contains(err.Error(), "private") || calls != 1 || callbacks != 0 || body.closes != 1 || body.reads != 0 {
				t.Fatalf("err=%T calls=%d callbacks=%d closes=%d reads=%d", err, calls, callbacks, body.closes, body.reads)
			}
		})
	}
}

func TestSnapshotPageStalledResponse(t *testing.T) {
	for _, code := range []int{200, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			body := &trackedPageBody{}
			calls := 0
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: pageRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: code, Body: body, Header: make(http.Header), Request: r}, nil
			})}))
			value, _, err := c.Snapshots.ListDetailPage(context.Background(), &SnapshotDetailPageOptions{Drive: "drive-1"})
			if err == nil || value != nil || calls != 1 || body.closes != 1 || body.reads > 100 {
				t.Fatalf("err=%T calls=%d closes=%d reads=%d", err, calls, body.closes, body.reads)
			}
		})
	}
}

func TestSnapshotPageNilHTTPClientUsesGuardedDefault(t *testing.T) {
	// The injected request has a forbidden destination. No network call can
	// occur even when the nil custom client chooses the standard fallback.
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(nil))
	req, err := http.NewRequest(http.MethodGet, "https://untrusted.invalid/snapshots/", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() != nil {
			t.Fatal("nil HTTP client caused a panic instead of local endpoint refusal")
		}
	}()
	value, resp, err := snapshotReadDo(c, context.Background(), req)
	if err == nil || value != nil || resp != nil {
		t.Fatal("expected guarded local refusal")
	}
}

func TestSnapshotPageFilterOnlyAndIndependentOwnership(t *testing.T) {
	calls := 0
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: pageRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.RequestURI() != "/api/2.0/remotesnapshots/detail/?drive=drive-1" || r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != defaultUserAgent {
			t.Error("unexpected page request")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"objects":[{"name":"original"}],"meta":null}`))}, nil
	})}))
	opts := &SnapshotDetailPageOptions{Drive: "drive-1"}
	first, _, err := c.RemoteSnapshots.ListDetailPage(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := c.RemoteSnapshots.ListDetailPage(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	(*first)["objects"][0] = 'x'
	if (*second)["objects"][0] != '[' || calls != 2 || opts.Limit != nil || opts.Offset != nil {
		t.Fatal("page ownership or query changed")
	}
}

func TestSnapshotPageReaderByteBoundary(t *testing.T) {
	for _, tc := range []struct {
		data string
		over bool
	}{{"1234", false}, {"123456789", true}} {
		owner := new(snapshotPageTransport)
		source := strings.NewReader(tc.data)
		body := &trackedPageBody{data: source}
		r := &snapshotPageReader{body: body, ctx: context.Background(), remaining: 4, owner: owner}
		got, err := io.ReadAll(r)
		if errors.Is(err, ErrSnapshotPageTooLarge) != tc.over || source.Len() != max(0, len(tc.data)-5) {
			t.Fatalf("remaining=%d err=%v", source.Len(), err)
		}
		if !tc.over && (err != nil || string(got) != tc.data) {
			t.Fatal("exact boundary was not preserved")
		}
		if err := r.Close(); err != nil || body.closes != 1 {
			t.Fatal("body ownership not released")
		}
	}
}

func TestSnapshotPageAcceptsOnlyObjectRowsAndExactRawMeta(t *testing.T) {
	var value SnapshotCollectionRaw
	good := []byte(`{"objects":[{}, {"future":false,"number":9007199254740993}],"meta":{"next":null},"future":[]}`)
	if err := value.UnmarshalJSON(good); err != nil {
		t.Fatal(err)
	}
	for i := range good {
		good[i] = 'x'
	}
	if string(value["meta"]) != `{"next":null}` || string(value["future"]) != "[]" || !strings.Contains(string(value["objects"]), "9007199254740993") {
		t.Fatal("lost input ownership or numeric token")
	}
	for _, bad := range []string{`{"objects":[false]}`, `{"objects":[null]}`, `{"objects":[],"meta":42}`, `{"objects":[],"meta":null,"meta":{}}`} {
		if err := value.UnmarshalJSON([]byte(bad)); err == nil || string(value["meta"]) != `{"next":null}` {
			t.Fatal("invalid page accepted or receiver changed")
		}
	}
}
