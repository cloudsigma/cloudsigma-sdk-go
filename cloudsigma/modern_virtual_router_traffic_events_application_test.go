package cloudsigma_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type trafficEventsCountingProvider struct{ calls int }

func (p *trafficEventsCountingProvider) Retrieve() (sdk.Credentials, error) {
	p.calls++
	return sdk.Credentials{Source: sdk.TokenCredentialsName, Token: "synthetic"}, nil
}

type trafficEventsCaptureTransport struct {
	calls int
	query url.Values
}

func (c *trafficEventsCaptureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls++
	c.query = r.URL.Query()
	return &http.Response{
		StatusCode: http.StatusOK,
		Request:    r,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"has_more":false}`)),
	}, nil
}

func TestTrafficEventsApplicationControlAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		value       string
		reject      bool
		wantEncoded string
	}{
		{name: "C0 NUL", value: "a\x00b", reject: true},
		{name: "C0 LF", value: "a\nb", reject: true},
		{name: "DEL", value: "a\x7fb", reject: true},
		{name: "C1 U+0080", value: "a\u0080b", reject: true},
		{name: "C1 NEL", value: "a\u0085b", reject: true},
		{name: "C1 U+009F", value: "a\u009fb", reject: true},
		{name: "space and query punctuation", value: "a +&b", wantEncoded: "a +&b"},
		{name: "NBSP", value: "a\u00a0b", wantEncoded: "a\u00a0b"},
		{name: "printable Unicode", value: "café-雪", wantEncoded: "café-雪"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &trafficEventsCountingProvider{}
			transport := &trafficEventsCaptureTransport{}
			client := sdk.NewClient(provider, sdk.WithHTTPClient(&http.Client{Transport: transport}), sdk.WithEndpoint("https://example.invalid/customer/api/2.0/"))
			page, _, err := client.ModernVirtualRouters().TrafficEventsRaw(context.Background(), "router", sdk.ModernVirtualRouterTrafficEventsOptions{Limit: 1, Format: "json", Application: tc.value})
			if tc.reject {
				if err == nil || page != nil || provider.calls != 0 || transport.calls != 0 {
					t.Errorf("control was not rejected before credentials/dispatch: credential lookups=%d dispatches=%d", provider.calls, transport.calls)
				}
				return
			}
			if err != nil || page == nil || provider.calls != 1 || transport.calls != 1 || transport.query.Get("application") != tc.wantEncoded {
				t.Errorf("application filter failed or changed: credential lookups=%d dispatches=%d query-value=%q", provider.calls, transport.calls, transport.query.Get("application"))
			}
			if tc.value == "a +&b" && !strings.Contains(transport.query.Encode(), "application=a+%2B%26b") {
				t.Errorf("application query value was not encoded as one value: %q", transport.query.Encode())
			}
		})
	}
}
