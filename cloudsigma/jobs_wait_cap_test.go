package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type capReader struct {
	remaining int
	reads     int
	closed    int
	chunk     byte
}

func (r *capReader) Read(p []byte) (int, error) {
	r.reads++
	if r.remaining == 0 {
		return 0, nil // scripted non-terminating reader; the SDK must stop first
	}
	n := len(p)
	if n > r.remaining {
		n = r.remaining
	}
	for i := 0; i < n; i++ {
		p[i] = r.chunk
	}
	r.remaining -= n
	return n, nil
}
func (r *capReader) Close() error { r.closed++; return nil }

type capWire struct {
	body   io.ReadCloser
	status int
	calls  int
}

func (w *capWire) RoundTrip(req *http.Request) (*http.Response, error) {
	w.calls++
	return &http.Response{StatusCode: w.status, Header: make(http.Header), Body: w.body, Request: req}, nil
}

func capClient(w *capWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
}
func capWaitOpts() JobsWaitOptions {
	return JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1}
}
func validPaddedJob(pad int) string {
	return `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"pad":"` + strings.Repeat("x", pad) + `"}`
}

func TestJobsWaitResponseCapExactLimit(t *testing.T) {
	base := `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"pad":""}`
	body := strings.Replace(base, `"pad":""`, `"pad":"`+strings.Repeat("x", jobsWaitMaxResponseBytes-len(base))+`"`, 1)
	if len(body) != jobsWaitMaxResponseBytes {
		t.Fatalf("fixture len=%d", len(body))
	}
	r := io.NopCloser(strings.NewReader(body))
	w := &capWire{body: r, status: http.StatusOK}
	_, _, err := capClient(w).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	if err != nil || w.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, w.calls)
	}
}

func TestJobsWaitResponseCapOverflowAndDeclaredLength(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(map[bool]string{false: "unknown length", true: "declared"}[declared], func(t *testing.T) {
			r := &capReader{remaining: jobsWaitMaxResponseBytes + 100, chunk: 'x'}
			w := &capWire{body: r, status: http.StatusOK}
			// Set the scripted response length at RoundTrip time through the dedicated transport.
			c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: capLengthWire{wire: w, length: func() int64 {
				if declared {
					return jobsWaitMaxResponseBytes + 100
				}
				return -1
			}()}}))
			_, _, err := c.Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
			if !errors.Is(err, ErrJobsWaitInvalid) || w.calls != 1 || r.closed != 1 {
				t.Fatalf("err=%v calls=%d closed=%d reads=%d", err, w.calls, r.closed, r.reads)
			}
			if !declared && r.remaining < 99 {
				t.Fatalf("consumed too much: remaining=%d", r.remaining)
			}
		})
	}
}

type capLengthWire struct {
	wire   *capWire
	length int64
}

func (w capLengthWire) RoundTrip(req *http.Request) (*http.Response, error) {
	r, err := w.wire.RoundTrip(req)
	if err == nil {
		r.ContentLength = w.length
	}
	return r, err
}

func TestJobsWaitResponseCapAppliesToHTTPErrorAndClosesOnce(t *testing.T) {
	r := &capReader{remaining: jobsWaitMaxResponseBytes + 10, chunk: 'e'}
	w := &capWire{body: r, status: http.StatusBadRequest}
	_, _, err := capClient(w).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	if !errors.Is(err, ErrJobsWaitInvalid) || r.closed != 1 || w.calls != 1 {
		t.Fatalf("err=%v calls=%d closed=%d", err, w.calls, r.closed)
	}
}

func TestJobsWaitResponseCapExactJSONAtLimit(t *testing.T) {
	body := validPaddedJob(0)
	pad := jobsWaitMaxResponseBytes - len(body)
	body = validPaddedJob(pad)
	if len(body) != jobsWaitMaxResponseBytes {
		t.Fatalf("fixture len=%d", len(body))
	}
	w := &capWire{body: io.NopCloser(strings.NewReader(body)), status: http.StatusOK}
	_, _, err := capClient(w).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	if err != nil {
		t.Fatal(err)
	}
}
