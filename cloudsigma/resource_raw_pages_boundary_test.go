package cloudsigma_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type rawBoundaryCredentials struct {
	calls  int
	mutate func()
}

func (p *rawBoundaryCredentials) Retrieve() (sdk.Credentials, error) {
	p.calls++
	if p.mutate != nil {
		p.mutate()
	}
	return sdk.Credentials{Source: sdk.TokenCredentialsName, Token: "synthetic"}, nil
}

type rawBoundaryGenericWire struct {
	t             *testing.T
	calls, closed int
}

func (w *rawBoundaryGenericWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "example.invalid" || r.URL.RequestURI() != "/api/2.0/servers/" || r.Header.Get("Authorization") != "Bearer synthetic" {
		w.t.Fatal("unexpected generic request")
	}
	return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: &rawBoundaryGenericBody{Reader: strings.NewReader(`[]`), wire: w}, Request: r}, nil
}

type rawBoundaryGenericBody struct {
	io.Reader
	wire *rawBoundaryGenericWire
}

func (b *rawBoundaryGenericBody) Close() error { b.wire.closed++; return nil }
func seedRawBoundaryDetails(t *testing.T) (context.Context, *rawBoundaryGenericWire) {
	w := &rawBoundaryGenericWire{t: t}
	c := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
	ctx := sdk.WithErrorDetails(context.Background())
	req, err := c.NewRequest(http.MethodGet, "servers/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Do(ctx, req, nil); err == nil || sdk.ErrorDetailsFromContext(ctx) == nil || w.calls != 1 || w.closed != 1 {
		t.Fatal("failed generic seed")
	}
	return ctx, w
}

func TestRawResourcePageBoundaryOptionsSnapshotAndMeta(t *testing.T) {
	limit, offset := 3, 5
	provider := &rawBoundaryCredentials{mutate: func() { limit, offset = 91, 92 }}
	body := `{"meta":{"limit":3,"offset":5,"total_count":17,"next":"/api/2.0/servers/?limit=3&offset=8"},"objects":[]}`
	wire := &rawPageWire{t: t, path: "/api/2.0/servers/?limit=3&offset=5", body: body, status: 200}
	client := sdk.NewClient(provider, sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: wire}))
	page, response, err := client.Servers.ListSummaryRawPage(context.Background(), &sdk.RawPageOptions{Limit: &limit, Offset: &offset})
	if err != nil || page == nil || response == nil || response.Meta == nil {
		t.Fatalf("boundary page failed: %v", err)
	}
	if provider.calls != 1 || wire.calls != 1 || response.Meta.Limit != 3 || response.Meta.Offset != 5 || response.Meta.TotalCount != 17 {
		t.Fatalf("options or response metadata were not isolated: calls=%d meta=%+v", provider.calls, response.Meta)
	}
	if limit != 91 || offset != 92 || string(page.Bytes()) != body || wire.calls != 1 || wire.closed != 1 {
		t.Fatal("caller options or link traversal changed the one-page contract")
	}
}

func TestRawResourcePageBoundaryErrorDetailsClearedOnPreflight(t *testing.T) {
	wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: 200}
	client := rawPageClient(wire)
	var err error
	var nilCtx context.Context
	if _, _, err = client.Servers.ListSummaryRawPage(nilCtx, nil); !errors.Is(err, sdk.ErrEmptyArgument) {
		t.Fatal("nil context classification changed")
	}
	ctx, generic := seedRawBoundaryDetails(t)
	if string(sdk.ErrorDetailsFromContext(ctx).RawBody()) != "[]" {
		t.Fatal("generic seed body was not retained")
	}
	if _, _, err = client.Servers.ListSummaryRawPage(ctx, &sdk.RawPageOptions{Limit: rawPageInt(-1)}); !errors.Is(err, sdk.ErrRawPageInvalid) || sdk.ErrorDetailsFromContext(ctx) != nil || generic.calls != 1 || generic.closed != 1 {
		t.Fatal("invalid preflight retained stale error details")
	}
	ctx, generic = seedRawBoundaryDetails(t)
	if string(sdk.ErrorDetailsFromContext(ctx).RawBody()) != "[]" {
		t.Fatal("generic seed body was not retained")
	}
	if _, _, err = (*sdk.ServersService)(nil).ListSummaryRawPage(ctx, nil); !errors.Is(err, sdk.ErrRawPageInvalid) || sdk.ErrorDetailsFromContext(ctx) != nil || generic.calls != 1 || generic.closed != 1 {
		t.Fatal("nil service retained stale error details")
	}
	if wire.calls != 0 || wire.closed != 0 {
		t.Fatal("invalid preflight unexpectedly reached the raw transport")
	}

	counted := &rawBoundaryCredentials{}
	preflightWire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: 200}
	preflightClient := sdk.NewClient(counted, sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: preflightWire}))
	if _, _, err = preflightClient.Servers.ListSummaryRawPage(context.Background(), &sdk.RawPageOptions{Offset: rawPageInt(-1)}); !errors.Is(err, sdk.ErrRawPageInvalid) || counted.calls != 0 || preflightWire.calls != 0 {
		t.Fatal("negative option reached credentials or transport")
	}
	if _, _, err = preflightClient.Servers.ListSummaryRawPage(nilCtx, nil); !errors.Is(err, sdk.ErrEmptyArgument) || counted.calls != 0 || preflightWire.calls != 0 {
		t.Fatal("nil context reached credentials or transport")
	}
	deadlineCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, _, err = preflightClient.Servers.ListSummaryRawPage(deadlineCtx, nil); !errors.Is(err, context.DeadlineExceeded) || counted.calls != 0 || preflightWire.calls != 0 {
		t.Fatal("expired deadline reached credentials or transport")
	}
	if _, _, err = (*sdk.ServersService)(nil).ListSummaryRawPage(deadlineCtx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("nil receiver failed to prioritize canceled context")
	}
	preCanceled, cancelPre := context.WithCancel(context.Background())
	cancelPre()
	if _, _, err = preflightClient.Servers.ListSummaryRawPage(preCanceled, nil); !errors.Is(err, context.Canceled) || counted.calls != 0 || preflightWire.calls != 0 {
		t.Fatal("pre-canceled context reached transport")
	}
}

func TestRawResourcePageBoundaryRedactionFormatsAndCopies(t *testing.T) {
	body := `{"meta":{"limit":0,"offset":0,"total_count":1},"objects":[{"vnc_password":"` + rawPageCanary + `"}]}`
	wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: body, status: 200}
	page, _, err := rawPageClient(wire).Servers.ListSummaryRawPage(context.Background(), nil)
	if err != nil || page == nil {
		t.Fatal(err)
	}
	if (*sdk.RawResourcePage)(nil).Bytes() != nil || (&sdk.RawResourcePage{}).Bytes() != nil {
		t.Fatal("nil or zero page exposed bytes")
	}
	copyOfPage := page.Bytes()
	copyOfPage[0] ^= 1
	if string(page.Bytes()) != body {
		t.Fatal("raw bytes are not copy-isolated")
	}
	copiedValue := *page
	formats := []string{"%v", "%+v", "%#v", "%q", "%s", "%d", "%x", "%i"}
	type rawBoundaryWrapper struct{ page sdk.RawResourcePage }
	decimal := strings.Trim(fmt.Sprint([]byte(rawPageCanary)), "[]")
	hexBytes := fmt.Sprintf("%x", []byte(rawPageCanary))
	for _, value := range []any{page, copiedValue} {
		for _, format := range formats {
			if got := fmt.Sprintf(format, value); strings.Contains(got, rawPageCanary) || strings.Contains(got, body) || strings.Contains(got, decimal) || strings.Contains(got, hexBytes) {
				t.Fatal("format exposed private payload")
			}
		}
	}
	for _, value := range []any{rawBoundaryWrapper{page: copiedValue}, &rawBoundaryWrapper{page: copiedValue}} {
		for _, format := range formats {
			got := fmt.Sprintf(format, value)
			if strings.Contains(got, rawPageCanary) || strings.Contains(got, body) || strings.Contains(got, decimal) || strings.Contains(got, hexBytes) {
				t.Fatal("wrapper formatting exposed private payload")
			}
		}
	}
	encoded, marshalErr := json.Marshal(page)
	if marshalErr != nil || string(encoded) != `"RawResourcePage[redacted]"` {
		t.Fatalf("JSON redaction mismatch: %q (%v)", encoded, marshalErr)
	}
	for _, value := range []any{page, struct{ nested any }{nested: page}, struct{ nested any }{nested: struct{ page any }{page: page}}} {
		if got := fmt.Sprintf("%v", value); strings.Contains(got, rawPageCanary) {
			t.Fatal("nested formatting exposed private payload")
		}
	}
	if got := fmt.Sprintf("%#v", page); got != "RawResourcePage[redacted]" {
		t.Fatalf("unexpected safe GoString: %q", got)
	}
	if got := fmt.Sprintf("%v", page); got != "RawResourcePage[redacted]" {
		t.Fatalf("unexpected safe decimal/default format: %q", got)
	}
	if got := fmt.Sprintf("%q", page); strings.Contains(got, rawPageCanary) || strings.Contains(got, body) {
		t.Fatalf("quoted format leaked payload: %q", got)
	}
}

type rawBoundaryTimeout struct{}

func (rawBoundaryTimeout) Error() string   { return "private timeout cause " + rawPageCanary }
func (rawBoundaryTimeout) Timeout() bool   { return true }
func (rawBoundaryTimeout) Temporary() bool { return false }

func TestRawResourcePageBoundarySanitizesTimeoutAndCancellation(t *testing.T) {
	wire := &rawPageWire{t: t, path: "/api/2.0/servers/", err: rawBoundaryTimeout{}}
	_, _, err := rawPageClient(wire).Servers.ListSummaryRawPage(context.Background(), nil)
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() || strings.Contains(err.Error(), rawPageCanary) || strings.Contains(err.Error(), "private timeout") {
		t.Fatalf("timeout was not sanitized as net.Error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	canceling := &rawBoundaryCancelWire{rawPageWire: rawPageWire{t: t, path: "/api/2.0/servers/"}, cancel: cancel}
	cancelClient := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: canceling}))
	_, _, err = cancelClient.Servers.ListSummaryRawPage(ctx, nil)
	if !errors.Is(err, context.Canceled) || strings.Contains(fmt.Sprint(err), rawPageCanary) || canceling.calls != 1 || canceling.closed != 1 {
		t.Fatalf("cancellation during read/close was not sanitized: %v", err)
	}
}

type rawBoundaryCancelWire struct {
	rawPageWire
	cancel context.CancelFunc
}

func (w *rawBoundaryCancelWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, ContentLength: int64(len(rawPageEmpty())), Body: &rawBoundaryCancelBody{Reader: strings.NewReader(rawPageEmpty()), cancel: w.cancel, wire: w}, Request: r}, nil
}

type rawBoundaryCancelBody struct {
	io.Reader
	cancel context.CancelFunc
	wire   *rawBoundaryCancelWire
	reads  int
}

func (b *rawBoundaryCancelBody) Read(p []byte) (int, error) {
	b.reads++
	if b.reads == 1 {
		b.cancel()
		return 0, errors.New("private read cause " + rawPageCanary)
	}
	return b.Reader.Read(p)
}

func (b *rawBoundaryCancelBody) Close() error {
	b.cancel()
	b.wire.closed++
	return errors.New("private close cause " + rawPageCanary)
}

func TestRawResourcePageBoundaryRejectsNestedUnicodeAndDuplicates(t *testing.T) {
	for _, body := range []string{
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[{"nested":"\ud800"}]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[{"x":1,"x":2}]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[{"nested":{"x":1,"x":1}}]}`,
	} {
		wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: body, status: 200}
		if _, _, err := rawPageClient(wire).Servers.ListSummaryRawPage(context.Background(), nil); !errors.Is(err, sdk.ErrRawPageResponse) || wire.closed != 1 {
			t.Fatalf("malformed nested body accepted: %q (%v)", body, err)
		}
	}
}
