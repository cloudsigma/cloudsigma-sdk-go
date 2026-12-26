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

type boundaryWaitWire struct {
	body          string
	status        int
	calls, closes int
	transportErr  error
}
type boundaryWaitBody struct {
	io.Reader
	w *boundaryWaitWire
}

func (b *boundaryWaitBody) Close() error { b.w.closes++; return nil }
func (w *boundaryWaitWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if w.transportErr != nil {
		return nil, w.transportErr
	}
	return &http.Response{StatusCode: w.status, Header: make(http.Header), Body: &boundaryWaitBody{strings.NewReader(w.body), w}, Request: r}, nil
}
func boundaryRecord(children string) string {
	return `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":` + children + `}`
}
func jobsWaitBoundaryClient(w *boundaryWaitWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
}
func boundaryOpts() JobsWaitOptions {
	return JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1}
}
func childRecords(n int) string {
	one := `{"state":"success","data":{"progress":100},"children":[]}`
	return "[" + strings.TrimSuffix(strings.Repeat(one+",", n), ",") + "]"
}
func checkBoundary(t *testing.T, w *boundaryWaitWire, wantErr error) error {
	t.Helper()
	_, _, err := jobsWaitBoundaryClient(w).Jobs.Wait(context.Background(), jobTestID, boundaryOpts())
	if wantErr == nil && err != nil && w.status >= 200 && w.status <= 299 {
		t.Fatal(err)
	}
	if wantErr != nil && !errors.Is(err, wantErr) {
		t.Fatalf("err=%v want errors.Is %v", err, wantErr)
	}
	if w.calls != 1 || w.closes != 1 {
		t.Fatalf("calls=%d closes=%d", w.calls, w.closes)
	}
	return err
}
func TestJobsWaitPublicBoundaries(t *testing.T) {
	t.Run("256 descendants and empty children", func(t *testing.T) {
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord(childRecords(256))}, nil)
	})
	t.Run("257 descendants", func(t *testing.T) {
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord(childRecords(257))}, ErrJobsWaitInvalid)
	})
	t.Run("total across subtrees", func(t *testing.T) {
		branch := func(n int) string {
			return `{"state":"success","data":{"progress":100},"children":` + childRecords(n) + `}`
		}
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord("[" + branch(127) + "," + branch(127) + "]")}, nil)
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord("[" + branch(128) + "," + branch(127) + "]")}, ErrJobsWaitInvalid)
	})
	t.Run("depth16", func(t *testing.T) {
		x := `{"state":"success","data":{"progress":100},"children":[]}`
		for i := 0; i < 15; i++ {
			x = `{"state":"success","data":{"progress":100},"children":[` + x + "]}"
		}
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord("[" + x + "]")}, nil)
	})
	t.Run("depth17", func(t *testing.T) {
		x := `{"state":"success","data":{"progress":100},"children":[]}`
		for i := 0; i < 16; i++ {
			x = `{"state":"success","data":{"progress":100},"children":[` + x + "]}"
		}
		_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: boundaryRecord("[" + x + "]")}, ErrJobsWaitInvalid)
	})
}
func TestJobsWaitPublicInvalidEnvelopeAndTrailing(t *testing.T) {
	for _, body := range []string{"null", `[]`, `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100}} trailing`, `{bad`, `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100}} trailing"`, `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[]} {}`} {
		t.Run(fmt.Sprintf("body-%d", len(body)), func(t *testing.T) {
			_ = checkBoundary(t, &boundaryWaitWire{status: 200, body: body}, ErrJobsWaitInvalid)
		})
	}
}
func TestJobsWaitPublicPreservesHTTPAndTransportErrors(t *testing.T) {
	err := checkBoundary(t, &boundaryWaitWire{status: 500, body: `[{"error_message":"synthetic","error_point":"test","error_type":"test"}]`}, nil)
	var apiErr *ErrorResponse
	if !errors.As(err, &apiErr) {
		t.Fatalf("HTTP identity not preserved: %T %v", err, err)
	}
	sentinel := errors.New("transport detail")
	w := &boundaryWaitWire{transportErr: sentinel}
	_, _, err = jobsWaitBoundaryClient(w).Jobs.Wait(context.Background(), jobTestID, boundaryOpts())
	if !errors.Is(err, sentinel) || w.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, w.calls)
	}
}
