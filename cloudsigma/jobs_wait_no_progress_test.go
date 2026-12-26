package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type waitNoProgressBody struct {
	data      []byte
	pos       int
	zeros     int
	reads     int
	zeroReads int
	closed    int
	sentinel  error
}

func (b *waitNoProgressBody) Read(p []byte) (int, error) {
	b.reads++
	if b.pos < len(b.data) {
		n := copy(p, b.data[b.pos:])
		b.pos += n
		return n, nil
	}
	if b.zeros > 0 {
		b.zeros--
		b.zeroReads++
		return 0, nil
	}
	return 0, b.sentinel
}
func (b *waitNoProgressBody) Close() error { b.closed++; return nil }

func TestJobsWaitBoundsZeroProgressReads(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{name: "ordinary read", body: []byte(validPaddedJob(0))},
		{name: "overflow probe", body: []byte(validPaddedJob(jobsWaitMaxResponseBytes - len(validPaddedJob(0))))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.body) != len(validPaddedJob(0)) && len(tc.body) != jobsWaitMaxResponseBytes {
				t.Fatalf("bad fixture size %d", len(tc.body))
			}
			sentinel := errors.New("reader sentinel after bounded zeros")
			body := &waitNoProgressBody{data: tc.body, zeros: 200, sentinel: sentinel}
			wire := &capWire{body: body, status: http.StatusOK}
			_, _, err := capClient(wire).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
			if !errors.Is(err, io.ErrNoProgress) {
				t.Fatalf("expected bounded io.ErrNoProgress, got %v (reads=%d)", err, body.reads)
			}
			if body.zeroReads != 100 || body.closed != 1 || wire.calls != 1 {
				t.Fatalf("reads=%d zeroReads=%d closed=%d calls=%d", body.reads, body.zeroReads, body.closed, wire.calls)
			}
		})
	}
}

func TestJobsWaitNoProgressCountResetsAfterReadProgress(t *testing.T) {
	bodyData := []byte(validPaddedJob(0))
	body := &progressResetWaitBody{payload: bodyData}
	wire := &capWire{body: body, status: http.StatusOK}
	_, _, err := capClient(wire).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	if err != nil || body.emptyReads != 150 || wire.calls != 1 || body.closed != 1 {
		t.Fatalf("err=%v emptyReads=%d closed=%d calls=%d", err, body.emptyReads, body.closed, wire.calls)
	}
}

type progressResetWaitBody struct {
	payload    []byte
	pos        int
	emptyReads int
	closed     int
}

func (b *progressResetWaitBody) Read(p []byte) (int, error) {
	if b.pos == len(b.payload) {
		return 0, io.EOF
	}
	if b.pos == 0 && b.emptyReads < 99 {
		b.emptyReads++
		return 0, nil
	}
	if b.pos == 0 {
		b.pos++
		p[0] = b.payload[0]
		return 1, nil
	}
	if b.pos == 1 && b.emptyReads < 150 {
		b.emptyReads++
		return 0, nil
	}
	n := copy(p, b.payload[b.pos:])
	b.pos += n
	return n, nil
}
func (b *progressResetWaitBody) Close() error { b.closed++; return nil }

func TestJobsWaitNoProgressPreservesAPIError(t *testing.T) {
	body := &waitNoProgressBody{data: []byte(strings.Repeat("e", 128)), zeros: 200, sentinel: errors.New("sentinel")}
	wire := &capWire{body: body, status: http.StatusBadRequest}
	_, _, err := capClient(wire).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	var apiErr *ErrorResponse
	if errors.Is(err, io.ErrNoProgress) || !errors.As(err, &apiErr) || wire.calls != 1 || body.closed != 1 {
		t.Fatalf("err=%v calls=%d closed=%d", err, wire.calls, body.closed)
	}
}

func TestJobsWaitCancellationBetweenEmptyReads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := &cancelEmptyWaitBody{cancel: cancel}
	wire := &capWire{body: body, status: http.StatusOK}
	_, _, err := capClient(wire).Jobs.Wait(ctx, jobTestID, capWaitOpts())
	if !errors.Is(err, context.Canceled) || body.reads != 1 || body.closed != 1 || wire.calls != 1 {
		t.Fatalf("err=%v reads=%d closed=%d calls=%d", err, body.reads, body.closed, wire.calls)
	}
}

type cancelEmptyWaitBody struct {
	cancel context.CancelFunc
	reads  int
	closed int
}

func (b *cancelEmptyWaitBody) Read([]byte) (int, error) {
	b.reads++
	b.cancel()
	return 0, nil
}
func (b *cancelEmptyWaitBody) Close() error { b.closed++; return nil }

func TestJobsWaitOverflowProbeDoesNotRetainExtraByte(t *testing.T) {
	data := []byte(validPaddedJob(jobsWaitMaxResponseBytes - len(validPaddedJob(0))))
	data = append(data, 'x')
	body := &waitNoProgressBody{data: data, sentinel: errors.New("sentinel")}
	wire := &capWire{body: body, status: http.StatusOK}
	_, _, err := capClient(wire).Jobs.Wait(context.Background(), jobTestID, capWaitOpts())
	if !errors.Is(err, ErrJobsWaitInvalid) || body.pos != jobsWaitMaxResponseBytes+1 || body.closed != 1 || wire.calls != 1 {
		t.Fatalf("err=%v consumed=%d closed=%d calls=%d", err, body.pos, body.closed, wire.calls)
	}
}
