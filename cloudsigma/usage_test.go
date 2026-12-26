package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type usageRoundTripFunc func(*http.Request) (*http.Response, error)

func (f usageRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type usageCloseBody struct {
	io.Reader
	closes atomic.Int32
}

func (b *usageCloseBody) Close() error { b.closes.Add(1); return nil }

type usageCreds struct{ calls atomic.Int32 }

func (c *usageCreds) Retrieve() (Credentials, error) {
	c.calls.Add(1)
	return NewTokenCredentialsProvider("test-token").Retrieve()
}

func TestUsageListRawDocumentedContract(t *testing.T) {
	var calls atomic.Int32
	body := `{"meta":{"limit":7,"offset":0,"total_count":1,"future":9},"objects":[{"amount":"12345678901234567890.0000000000001","poll_time":"2024-04-01T11:52:57.757677+05:30","resource":"intel_cpu","uuid":"u-1","future":123456789012345678901234567890}],"future":"keep"}`
	transport := usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/2.0/usage/" {
			t.Fatalf("request = %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Accept") != "application/json" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("headers missing expected values")
		}
		q, _ := url.ParseQuery(r.URL.RawQuery)
		if q.Get("poll_time__gt") != "2024-04-01" || q.Get("poll_time__lt") != "2024-04-02" || q.Get("limit") != "0" {
			t.Fatalf("query = %q", r.URL.RawQuery)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	creds := &usageCreds{}
	c := NewClient(creds, WithHTTPClient(&http.Client{Transport: transport}))
	zero := 0
	page, response, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02", Limit: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || calls.Load() != 1 {
		t.Fatalf("response/calls = %d/%d", response.StatusCode, calls.Load())
	}
	if string((*page)["future"]) != `"keep"` || string((*page)["meta"]) != `{"limit":7,"offset":0,"total_count":1,"future":9}` {
		t.Fatalf("page did not preserve envelope: %#v", *page)
	}
	var records []UsageRecord
	if err := json.Unmarshal((*page)["objects"], &records); err != nil {
		t.Fatal(err)
	}
	if string(records[0]["amount"]) != `"12345678901234567890.0000000000001"` || string(records[0]["poll_time"]) != `"2024-04-01T11:52:57.757677+05:30"` || string(records[0]["resource"]) != `"intel_cpu"` || string(records[0]["uuid"]) != `"u-1"` {
		t.Fatalf("record values not exact: %#v", records[0])
	}
}

func TestUsageListRawValidationBeforeCredentials(t *testing.T) {
	creds := &usageCreds{}
	c := NewClient(creds, WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("transport called"); return nil, nil })}))
	cases := []UsageListOptions{
		{PollTimeGT: "2024-02-30", PollTimeLT: "2024-03-01"},
		{PollTimeGT: "2024-03-01", PollTimeLT: "2024-03-01"},
		{PollTimeGT: "2024-04-01T00:00:00Z", PollTimeLT: "2024-04-02"},
		{PollTimeGT: "2024-04-02", PollTimeLT: "2024-04-01"},
	}
	negative := -1
	cases = append(cases, UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02", Limit: &negative})
	for _, opts := range cases {
		if _, _, err := c.Usage().ListRaw(context.Background(), opts); err == nil {
			t.Fatalf("accepted invalid options: %+v", opts)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Usage().ListRaw(ctx, UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"}); err == nil {
		t.Fatal("accepted canceled context")
	}
	if creds.calls.Load() != 0 {
		t.Fatalf("credentials retrieved %d times", creds.calls.Load())
	}
}

func TestUsageListRawOmittedLimitAndStrictEnvelope(t *testing.T) {
	for _, payload := range []string{`{"meta":{},"objects":[],"meta":{}}`, `{"meta":{},"objects":[1]}`, `{"meta":{},"objects":[]} garbage`, `{"meta":{},"objects":[{}],"x":{"y":1,"y":2}}`} {
		c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
		})}))
		if _, _, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"}); err == nil {
			t.Fatalf("accepted malformed payload %q", payload)
		}
	}
	c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.URL.Query()["limit"]; ok {
			t.Fatal("implicit limit")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"meta":{},"objects":[]}`)), Request: r}, nil
	})}))
	if _, _, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"}); err != nil {
		t.Fatal(err)
	}
}

func TestUsageListRawStatusRedirectAndClose(t *testing.T) {
	var calls atomic.Int32
	var closed atomic.Int32
	c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		body := &usageCloseBody{Reader: strings.NewReader("redirect")}
		// Close counter is attached through a wrapper because response closure is owned by ListRaw.
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://elsewhere.invalid/"}}, Body: usageCountBody{Reader: body, count: &closed}, Request: r}, nil
	})}))
	_, resp, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"})
	if err == nil || resp == nil || resp.StatusCode != 302 || calls.Load() != 1 || closed.Load() != 1 {
		t.Fatalf("status=%v calls=%d closed=%d err=%v", resp, calls.Load(), closed.Load(), err)
	}
}

type usageCountBody struct {
	io.Reader
	count *atomic.Int32
}

func (b usageCountBody) Close() error { b.count.Add(1); return nil }

type usageZeroReader struct{}

func (usageZeroReader) Read([]byte) (int, error) { return 0, nil }

func TestUsageStatusErrorsPreserveHTTPStatus(t *testing.T) {
	for _, code := range []int{429, 500, 503} {
		c := NewClient(NewTokenCredentialsProvider("x"), WithHTTPClient(&http.Client{Transport: usageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`[{"error_message":"synthetic","error_point":"","error_type":"test"}]`)), Request: r}, nil
		})}))
		_, response, err := c.Usage().ListRaw(context.Background(), UsageListOptions{PollTimeGT: "2024-04-01", PollTimeLT: "2024-04-02"})
		var apiErr *ErrorResponse
		if !errors.As(err, &apiErr) || response == nil || response.StatusCode != code {
			t.Fatalf("code=%d response=%v err=%v", code, response, err)
		}
	}
}

func TestUsageReadBoundedOverflowAndStall(t *testing.T) {
	if _, err := usageReadBounded(context.Background(), strings.NewReader("12345"), 4); err == nil {
		t.Fatal("accepted overflow")
	}
	if _, err := usageReadBounded(context.Background(), usageZeroReader{}, 4); err == nil {
		t.Fatal("accepted stalled reader")
	}
}
