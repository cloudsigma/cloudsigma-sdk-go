package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// This body is intentionally only a ReadCloser. The finite sentinel protects
// the test if a future change accidentally delegates unbounded reads to io.Copy.
type scheduleProbeReader struct {
	prefix                     string
	empty, calls, read, closes int
	cancel                     context.CancelFunc
}

func (r *scheduleProbeReader) Read(p []byte) (int, error) {
	r.calls++
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		r.read += n
		return n, nil
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.empty < 200 {
		r.empty++
		return 0, nil
	}
	return 0, errors.New("finite private test guard")
}
func (r *scheduleProbeReader) Close() error { r.closes++; return nil }

func TestBackupSchedulerCreateEnforcesProgressBudget(t *testing.T) {
	for _, size := range []int{0, maxBackupSchedulerCreateAckBytes} {
		name := "initial"
		if size > 0 {
			name = "overflow probe"
		}
		t.Run(name, func(t *testing.T) {
			body := &scheduleProbeReader{prefix: strings.Repeat(" ", size)}
			result, _, err, sends := schedulerBoundsCreate(t, body)
			var ack *BackupSchedulerCreateError
			if result != nil || !errors.As(err, &ack) || body.empty != 100 || body.read != size || sends != 1 || body.closes != 1 {
				t.Fatalf("error=%T empty reads=%d total bytes=%d sends=%d closes=%d", err, body.empty, body.read, sends, body.closes)
			}
		})
	}
}
func TestBackupSchedulerCreateReadOverflowProbe(t *testing.T) {
	body := &scheduleProbeReader{prefix: schedulerBoundsSuccess() + strings.Repeat(" ", 2*maxBackupSchedulerCreateAckBytes)}
	result, _, err, sends := schedulerBoundsCreate(t, body)
	requireSchedulerBoundsError(t, result, err, sends, body.closes)
	if body.read != maxBackupSchedulerCreateAckBytes+1 {
		t.Fatalf("read %d bytes, want one overflow byte beyond cap", body.read)
	}
}
func TestBackupSchedulerCreateCancelBetweenBodyReads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body := &scheduleProbeReader{cancel: cancel}
	sends := 0
	client := schedulerCreateClient(func(req *http.Request) (*http.Response, error) {
		sends++
		return &http.Response{Request: req, Body: body, Header: make(http.Header), ContentLength: -1, StatusCode: 201}, nil
	})
	result, _, err := client.BackupSchedulers.Create(ctx, schedulerCreateInput())
	if result != nil || !errors.Is(err, context.Canceled) || body.calls != 1 || sends != 1 || body.closes != 1 {
		t.Fatalf("err=%T reads=%d sends=%d closes=%d", err, body.calls, sends, body.closes)
	}
}
func TestBackupSchedulerCreateReadErrorIsUncertain(t *testing.T) {
	body := &scheduleProbeReader{prefix: schedulerBoundsSuccess(), empty: 200}
	result, _, err, sends := schedulerBoundsCreate(t, body)
	requireSchedulerBoundsError(t, result, err, sends, body.closes)
	if strings.Contains(err.Error(), "private") {
		t.Fatal("reader diagnostics escaped into create error")
	}
}

var _ io.ReadCloser = (*scheduleProbeReader)(nil)
