package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The only normal release signal for this reader is the dispatched request's
// own context. The deadline is a deadlock guard, not a simulated cancellation.
func TestSafeHTTPErrorRequestCancellationDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(WithErrorDetails(context.Background()))
	defer cancel()
	entered := make(chan struct{})
	finished := make(chan error, 1)
	calls, reads := 0, 0
	var body *safeBody
	transport := safeRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		body = &safeBody{r: boundaryReader(func([]byte) (int, error) {
			reads++
			if reads != 1 {
				return 0, errors.New("unexpected follow-up read")
			}
			close(entered)
			select {
			case <-req.Context().Done():
				return 0, req.Context().Err()
			case <-time.After(5 * time.Second):
				return 0, errors.New("reader deadline elapsed without request cancellation")
			}
		})}
		return &http.Response{StatusCode: 503, Body: body, Request: req}, nil
	})
	client := NewClient(NewTokenCredentialsProvider("synthetic"), WithSafeHTTPError(), WithHTTPClient(&http.Client{Transport: transport}))
	req, err := client.NewRequest(http.MethodGet, "jobs/", nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := client.Do(ctx, req, nil)
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("response read never started")
	}
	cancel()
	select {
	case err := <-finished:
		var status *SafeHTTPError
		if !errors.As(err, &status) || status.StatusCode() != 503 {
			t.Fatalf("status lost on cancellation: %T", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read did not observe request cancellation")
	}
	details := ErrorDetailsFromContext(ctx)
	if details == nil || !errors.Is(details.ReadError(), context.Canceled) || !errors.Is(details.ReadError(), ErrSafeHTTPBodyRead) {
		t.Fatal("capture must report cancellation and incomplete read")
	}
	if calls != 1 || reads != 1 || body.closes != 1 {
		t.Fatalf("calls=%d reads=%d closes=%d", calls, reads, body.closes)
	}
}

func TestSafeHTTPErrorGuardedWriteHasOneOutcome(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			ctx := WithErrorDetails(context.Background())
			const raw = `{"error_message":"provider-private","error_type":"example"}`
			body := &safeBody{r: strings.NewReader(raw)}
			calls, redirects := 0, 0
			client := NewClient(NewTokenCredentialsProvider("synthetic"), WithSafeHTTPError(), WithHTTPClient(&http.Client{
				CheckRedirect: func(*http.Request, []*http.Request) error {
					redirects++
					return http.ErrUseLastResponse
				},
				Transport: safeRoundTripper(func(req *http.Request) (*http.Response, error) {
					calls++
					if req.Method != http.MethodPost || req.URL.RequestURI() != "/api/2.0/servers/server-1/action/?do=start" {
						t.Fatal("incorrect start route")
					}
					payload, err := io.ReadAll(req.Body)
					if err != nil || string(payload) != "{}\n" {
						t.Fatal("incorrect start payload")
					}
					header := make(http.Header)
					header.Set("Location", "/api/2.0/private-target/")
					header.Set("Retry-After", "1")
					header.Set("X-Request-Id", "private-request")
					return &http.Response{StatusCode: status, Header: header, Body: body, Request: req}, nil
				}),
			}))
			value, response, err := client.Servers.Start(ctx, "server-1")
			if value != nil || calls != 1 || body.closes != 1 || redirects != 0 {
				t.Fatalf("unacknowledged mutation: calls=%d closes=%d redirects=%d", calls, body.closes, redirects)
			}
			details := ErrorDetailsFromContext(ctx)
			if status != http.StatusServiceUnavailable {
				if response != nil || !errors.Is(err, ErrServerPowerRedirect) || details != nil {
					t.Fatal("redirect must retain the established refusal contract")
				}
				return
			}
			var safe *SafeHTTPError
			if response == nil || response.RequestID != "private-request" || !errors.As(err, &safe) || safe.StatusCode() != status || !errors.Is(err, ErrSafeHTTPStatus) {
				t.Fatal("status and request ID not preserved")
			}
			if details == nil || details.ReadError() != nil || string(details.RawBody()) != raw {
				t.Fatal("opt-in provider object not captured intact")
			}
			if fmt.Sprintf("%+v", err) != "cloudsigma-sdk-go: HTTP status 503" {
				t.Fatal("error must not expose request or provider data")
			}
		})
	}
}
