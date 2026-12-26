package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

type usagePartialErrReader struct {
	sent bool
	err  error
}

func (r *usagePartialErrReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, `[{"error_message":"partial"}]`), nil
	}
	return 0, r.err
}

type usageErrBody struct {
	*usagePartialErrReader
	closed atomic.Int32
}

func (b *usageErrBody) Close() error { b.closed.Add(1); return nil }

func TestUsage429ArrayAndObjectCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		wantDecodeErr bool
	}{
		{"array", `[{"error_message":"synthetic","error_point":"","error_type":"test"}]`, false},
		{"object", `{"error_message":"synthetic","error_type":"test"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})}))
			_, response, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"})
			var apiErr *ErrorResponse
			if !errors.As(err, &apiErr) && !tc.wantDecodeErr {
				t.Fatalf("expected legacy ErrorResponse, got %T %v", err, err)
			}
			if tc.wantDecodeErr {
				var mismatch *json.UnmarshalTypeError
				if !errors.As(err, &mismatch) {
					t.Fatalf("expected legacy object/array mismatch, got %T %v", err, err)
				}
			}
			if response == nil || response.StatusCode != 429 || apiErr != nil && apiErr.Response.StatusCode != 429 {
				t.Fatalf("status response=%v err=%v", response, err)
			}
		})
	}
}

func TestUsagePartialErrorRetainsStatusAndCapturedBytes(t *testing.T) {
	sentinel := errors.New("private read failure")
	body := &usageErrBody{usagePartialErrReader: &usagePartialErrReader{err: sentinel}}
	c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: body, Request: r}, nil
	})}))
	ctx := WithErrorDetails(context.Background())
	_, response, err := c.Usage().ListRaw(ctx, UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"})
	if response == nil || response.StatusCode != 429 || err == nil || body.closed.Load() != 1 {
		t.Fatalf("response=%v err=%v closes=%d", response, err, body.closed.Load())
	}
	details := ErrorDetailsFromContext(ctx)
	if details == nil || !errors.Is(details.ReadError(), sentinel) || !strings.Contains(string(details.RawBody()), "partial") {
		t.Fatalf("details=%v", details)
	}
}

func TestUsageErrorDetailsResetAndSuccessClears(t *testing.T) {
	var calls atomic.Int32
	c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return &http.Response{StatusCode: 500, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`[{}]`)), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"meta":{},"objects":[]}`)), Request: r}, nil
	})}))
	ctx := WithErrorDetails(context.Background())
	opts := UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"}
	_, _, _ = c.Usage().ListRaw(ctx, opts)
	if ErrorDetailsFromContext(ctx) == nil {
		t.Fatal("missing first details")
	}
	if _, _, err := c.Usage().ListRaw(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if ErrorDetailsFromContext(ctx) != nil {
		t.Fatal("stale error details after success")
	}
}

func TestUsageRedirectMalformedLocationIsSanitizedAndNotFollowed(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var calls, closes atomic.Int32
			c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{"http://secret.invalid/%zz?token=private"}}, Body: usageCountBody{Reader: strings.NewReader("{}"), count: &closes}, Request: r}, nil
			})}))
			_, resp, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"})
			if err == nil || resp == nil || resp.StatusCode != code || calls.Load() != 1 || closes.Load() != 1 || resp.Header.Get("Location") != "" {
				t.Fatalf("response=%v err=%v calls=%d closes=%d", resp, err, calls.Load(), closes.Load())
			}
		})
	}
}
