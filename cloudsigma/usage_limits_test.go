package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Exercise the production reader directly at a small limit.
func usageReadBounded(ctx context.Context, r io.Reader, max int) ([]byte, error) {
	return io.ReadAll(&usageResponseBody{ctx: ctx, ReadCloser: io.NopCloser(r), remaining: max})
}

func TestUsageRedirectMetadataIsolation(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			h := make(http.Header)
			h.Set("Location", "/api/2.0/usage/?private")
			h.Set("Set-Cookie", "private=1")
			h.Set("X-Request-ID", "original")
			body := &usageBoundaryBody{text: "private", finish: io.EOF}
			sends := 0
			hc := &http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				sends++
				if sends > 1 {
					t.Fatal("redirect followed")
				}
				return &http.Response{StatusCode: code, Request: r, Header: h, Body: body}, nil
			})}
			client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(hc))
			p, resp, err := client.Usage().ListRaw(context.Background(), usageBoundaryOptions())
			if p != nil || !errors.Is(err, errUsageRedirect) || resp == nil || resp.StatusCode != code || resp.RequestID != "original" || len(resp.Header) != 1 || resp.Body != http.NoBody || resp.Request != nil || body.calls != 0 || body.closed != 1 || sends != 1 {
				t.Fatal("redirect did not preserve safe metadata and sole body ownership")
			}
			resp.Header.Set("X-Request-ID", "changed")
			if h.Get("X-Request-ID") != "original" || h.Get("Set-Cookie") == "" || h.Get("Location") == "" || hc.CheckRedirect != nil {
				t.Fatal("aliased redirect state")
			}
		})
	}
}

func TestUsageLimitAndReaderFailures(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		payload      string
		finish, want error
		reads        int
	}{
		{"stalled-success", 200, "", nil, io.ErrNoProgress, 100},
		{"stalled-error", 503, "", nil, io.ErrNoProgress, 100},
		{"partial-success", 200, `{"meta":{},"objects":[]}`, io.ErrUnexpectedEOF, io.ErrUnexpectedEOF, 1},
		{"partial-error", 429, "[]", io.ErrUnexpectedEOF, io.ErrUnexpectedEOF, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &usageBoundaryBody{text: tc.payload, finish: tc.finish}
			ctx := WithErrorDetails(context.Background())
			client := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{Request: r, StatusCode: tc.status, Body: body, Header: make(http.Header)}, nil
			})}))
			p, resp, err := client.Usage().ListRaw(ctx, usageBoundaryOptions())
			if p != nil || err == nil || resp == nil || resp.StatusCode != tc.status || body.calls != tc.reads || body.closed != 1 {
				t.Fatalf("invalid result: reads=%d closes=%d error=%T", body.calls, body.closed, err)
			}
			if tc.status == 200 {
				if !errors.Is(err, tc.want) {
					t.Fatal("lost reader error")
				}
				return
			}
			details := ErrorDetailsFromContext(ctx)
			if details == nil || !errors.Is(details.ReadError(), tc.want) || string(details.RawBody()) != tc.payload {
				t.Fatal("lost partial error details")
			}
		})
	}
	body := &usageBoundaryBody{text: "abcd!", finish: io.EOF}
	r := &usageResponseBody{ReadCloser: body, ctx: context.Background(), remaining: 4}
	for i := 0; i < 110; i++ {
		if n, err := r.Read(nil); n != 0 || err != nil {
			t.Fatal("empty read counted as a stall")
		}
	}
	if n, err := r.Read(make([]byte, 64)); n != 4 || err == nil || err == io.EOF || body.total != 5 || body.calls != 1 {
		t.Fatal("overflow byte escaped")
	}
}

func TestUsageNestingAndShapeBoundaries(t *testing.T) {
	nested := func(n int) string {
		return `{"meta":{},"objects":[],"unknown":` + strings.Repeat("[", n) + "0" + strings.Repeat("]", n) + "}"
	}
	if _, err := usageParsePage(context.Background(), []byte(nested(127))); err != nil {
		t.Fatal("rejected depth 128")
	}
	for i, raw := range []string{nested(128), `[]`, `{"meta":{}}`, `{"objects":[]}`, `{"meta":null,"objects":[]}`, `{"meta":{},"objects":{}}`, `{"meta":{},"objects":[null]}`, `{"meta":{},"objects":[{"amount":1,"\u0061mount":2}]}`, `{"meta":{},"objects":[]} {}`, `{"meta":{},"objects":[[],{}]}`} {
		if p, err := usageParsePage(context.Background(), []byte(raw)); err == nil || p != nil {
			t.Errorf("invalid page %d returned", i)
		}
	}
}

func TestUsageInvalidQueryIsLocal(t *testing.T) {
	creds := &usageCreds{}
	client := NewClient(creds, WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("invalid options dispatched"); return nil, nil })}))
	for _, bad := range []string{"0000-01-01", "2024-02-29&limit=0", "2024-2-09", "2024-02-28#private", " 2024-01-01", "2024-02-28\n"} {
		opts := usageBoundaryOptions()
		opts.PollTimeGT = bad
		if p, r, err := client.Usage().ListRaw(context.Background(), opts); p != nil || r != nil || err == nil || strings.Contains(err.Error(), bad) {
			t.Fatal("unsafe date handling")
		}
	}
	if creds.calls.Load() != 0 {
		t.Fatal("retrieved credentials for invalid query")
	}
}
