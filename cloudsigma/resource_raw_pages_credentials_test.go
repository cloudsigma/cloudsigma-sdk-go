package cloudsigma_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type rawPageCredentialResult struct {
	credentials sdk.Credentials
	err         error
	calls       int
	before      func()
}

func (p *rawPageCredentialResult) Retrieve() (sdk.Credentials, error) {
	p.calls++
	if p.before != nil {
		p.before()
	}
	return p.credentials, p.err
}

type rawPageDeadlineTimeout struct{}

func (rawPageDeadlineTimeout) Error() string   { return "private timeout detail" }
func (rawPageDeadlineTimeout) Timeout() bool   { return true }
func (rawPageDeadlineTimeout) Temporary() bool { return false }

type rawPageTimeoutContract interface {
	Timeout() bool
	Temporary() bool
}

func TestRawResourcePageDirectRedaction(t *testing.T) {
	body := `{"meta":{"limit":0,"offset":0,"total_count":1},"objects":[{"vnc_password":"SYNTHETIC_RAW_PAGE_SECRET"}]}`
	wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: body, status: http.StatusOK}
	page, response, err := rawPageClient(wire).Servers.ListSummaryRawPage(context.Background(), nil)
	if err != nil || page == nil || response == nil {
		t.Fatal("synthetic raw page request failed")
	}
	copyPage := *page
	for _, rendered := range []string{page.String(), page.GoString(), copyPage.String(), copyPage.GoString()} {
		if rendered != "RawResourcePage[redacted]" || strings.Contains(rendered, "SYNTHETIC_RAW_PAGE_SECRET") {
			t.Fatal("direct raw page rendering was not redacted")
		}
	}
	if got := string(page.Bytes()); got != body {
		t.Fatal("raw bytes changed during direct rendering")
	}
	if wire.calls != 1 || wire.closed != 1 {
		t.Fatal("raw page did not complete exactly one synthetic request")
	}
}

func TestRawResourcePageCredentialFailures(t *testing.T) {
	nilProviderWire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: http.StatusOK}
	nilProviderClient := sdk.NewClient(nil, sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: nilProviderWire}))
	page, response, err := nilProviderClient.Servers.ListSummaryRawPage(context.Background(), nil)
	if err != sdk.ErrRawPageInvalid || page != nil || response != nil || nilProviderWire.calls != 0 {
		t.Fatal("nil credentials provider was not rejected before transport")
	}

	privateCause := errors.New("private credential provider detail")
	cases := []struct {
		name  string
		cause error
		want  error
	}{
		{name: "generic failure", cause: privateCause, want: sdk.ErrRawPageInvalid},
		{name: "wrapped canceled", cause: fmt.Errorf("private wrapper: %w", context.Canceled), want: context.Canceled},
		{name: "wrapped deadline", cause: fmt.Errorf("private wrapper: %w", context.DeadlineExceeded), want: context.DeadlineExceeded},
		{name: "timeout", cause: rawPageDeadlineTimeout{}, want: nil},
	}
	for _, tc := range cases {
		wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: http.StatusOK}
		provider := &rawPageCredentialResult{err: tc.cause}
		client := sdk.NewClient(provider, sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: wire}))
		page, response, err := client.Servers.ListSummaryRawPage(context.Background(), nil)
		if tc.name == "timeout" {
			if page != nil || response != nil {
				t.Fatal("timeout credential failure returned a page or response")
			}
			var timeout rawPageTimeoutContract
			if !errors.As(err, &timeout) || !timeout.Timeout() || timeout.Temporary() {
				t.Fatal("timeout contract was not preserved safely")
			}
			if err.Error() != "raw page request timed out" || errors.Is(err, tc.cause) {
				t.Fatal("timeout detail or cause was exposed")
			}
		} else {
			if !errors.Is(err, tc.want) || page != nil || response != nil {
				t.Fatal("credential failure returned an unexpected result")
			}
			if tc.want == sdk.ErrRawPageInvalid && (err != sdk.ErrRawPageInvalid || errors.Is(err, privateCause)) {
				t.Fatal("generic credential failure exposed its cause")
			}
			if tc.want == context.Canceled && err != context.Canceled {
				t.Fatal("cancellation wrapper was not reduced to the sentinel")
			}
			if tc.want == context.DeadlineExceeded && err != context.DeadlineExceeded {
				t.Fatal("deadline wrapper was not reduced to the sentinel")
			}
		}
		if provider.calls != 1 || wire.calls != 0 {
			t.Fatal("credential failure did not stop before transport")
		}
	}
}

func TestRawResourcePageCredentialCancellation(t *testing.T) {
	for _, service := range []string{"servers", "drives"} {
		for _, withPrivateCause := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			wire := &rawPageWire{t: t, path: "/api/2.0/servers/", body: rawPageEmpty(), status: http.StatusOK}
			provider := &rawPageCredentialResult{credentials: sdk.Credentials{Source: sdk.TokenCredentialsName, Token: "synthetic"}}
			if withPrivateCause {
				provider.err = errors.New("private post-cancel provider detail")
			}
			provider.before = cancel
			client := sdk.NewClient(provider, sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: wire}))
			var page *sdk.RawResourcePage
			var response *sdk.Response
			var err error
			if service == "servers" {
				page, response, err = client.Servers.ListSummaryRawPage(ctx, nil)
			} else {
				page, response, err = client.Drives.ListDetailRawPage(ctx, nil)
			}
			cancel()
			if err != context.Canceled || page != nil || response != nil {
				t.Fatal("credential-time cancellation did not return the exact sentinel")
			}
			if provider.calls != 1 || wire.calls != 0 {
				t.Fatal("credential-time cancellation reached transport or retrieved credentials repeatedly")
			}
		}
	}
}
