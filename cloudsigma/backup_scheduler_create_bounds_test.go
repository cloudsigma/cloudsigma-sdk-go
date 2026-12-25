package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const schedulerBoundsUUID = "123e4567-e89b-12d3-a456-426614174000"

type schedulerBoundsBody struct {
	data   []byte
	pos    int
	closed int
}

func (b *schedulerBoundsBody) Read(p []byte) (int, error) {
	if b.pos >= len(b.data) {
		return 0, io.EOF
	}
	n := copy(p, b.data[b.pos:])
	b.pos += n
	return n, nil
}

func (b *schedulerBoundsBody) Close() error {
	b.closed++
	return nil
}

type schedulerBoundsWriterToBody struct {
	schedulerBoundsBody
	writerToCalls int
}

func (b *schedulerBoundsWriterToBody) WriteTo(w io.Writer) (int64, error) {
	b.writerToCalls++
	n, err := w.Write(b.data[b.pos:])
	b.pos += n
	return int64(n), err
}

// Produces a finite sequence of empty reads. It implements neither WriterTo
// nor any unbounded blocking behavior, so the response path must terminate.
type schedulerBoundsNoProgressBody struct {
	reads  int
	closed int
}

func (b *schedulerBoundsNoProgressBody) Read([]byte) (int, error) {
	b.reads++
	if b.reads >= 100 {
		return 0, io.EOF
	}
	return 0, nil
}

func (b *schedulerBoundsNoProgressBody) Close() error {
	b.closed++
	return nil
}

func schedulerBoundsSuccess() string {
	return `{"objects":[{"uuid":"` + schedulerBoundsUUID + `"}]}`
}

func schedulerBoundsCreate(t *testing.T, body io.ReadCloser) (BackupScheduler, *Response, error, int) {
	t.Helper()
	sends := 0
	client := schedulerCreateClient(func(req *http.Request) (*http.Response, error) {
		sends++
		return &http.Response{StatusCode: http.StatusCreated, Header: make(http.Header), Body: body, Request: req, ContentLength: -1}, nil
	})
	created, resp, err := client.BackupSchedulers.Create(context.Background(), schedulerCreateInput())
	return created, resp, err, sends
}

func requireSchedulerBoundsError(t *testing.T, created BackupScheduler, err error, sends, closes int) {
	t.Helper()
	var ackErr *BackupSchedulerCreateError
	if created != nil || !errors.As(err, &ackErr) || sends != 1 || closes != 1 {
		t.Fatalf("created=%v err=%v sends=%d closes=%d; want typed unknown-outcome error, one send, one close", created, err, sends, closes)
	}
}

func TestBackupSchedulerCreateAcknowledgementBounds(t *testing.T) {
	limit := maxBackupSchedulerCreateAckBytes
	success := schedulerBoundsSuccess()
	for _, tc := range []struct {
		name       string
		payload    string
		wantAccept bool
		writerTo   bool
	}{
		{name: "exact limit ordinary reader", payload: success + strings.Repeat(" ", limit-len(success)), wantAccept: true},
		{name: "one over ordinary reader", payload: success + strings.Repeat(" ", limit-len(success)+1)},
		{name: "exact limit WriterTo", payload: success + strings.Repeat(" ", limit-len(success)), wantAccept: true, writerTo: true},
		{name: "one over WriterTo", payload: success + strings.Repeat(" ", limit-len(success)+1), writerTo: true},
		{name: "oversized valid JSON", payload: fmt.Sprintf("%s%s", success[:len(success)-1], strings.Repeat(" ", limit+1-len(success)+1)) + "}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body io.ReadCloser
			if tc.writerTo {
				body = &schedulerBoundsWriterToBody{schedulerBoundsBody: schedulerBoundsBody{data: []byte(tc.payload)}}
			} else {
				body = &schedulerBoundsBody{data: []byte(tc.payload)}
			}
			created, _, err, sends := schedulerBoundsCreate(t, body)
			var closed int
			if tc.writerTo {
				b := body.(*schedulerBoundsWriterToBody)
				closed = b.closed
				if b.writerToCalls != 1 {
					t.Fatalf("WriterTo fast path invoked %d times; want one bounded write", b.writerToCalls)
				}
			} else {
				closed = body.(*schedulerBoundsBody).closed
			}
			if tc.wantAccept {
				if err != nil || created == nil || sends != 1 || closed != 1 {
					t.Fatalf("created=%v err=%v sends=%d closes=%d; want success with one send/close", created, err, sends, closed)
				}
				return
			}
			requireSchedulerBoundsError(t, created, err, sends, closed)
		})
	}
}

func TestBackupSchedulerCreateAcknowledgementEnvelopeAndMetadataKeys(t *testing.T) {
	for _, tc := range []struct {
		name       string
		payload    string
		wantAccept bool
	}{
		{name: "canonical envelope", payload: schedulerBoundsSuccess(), wantAccept: true},
		{name: "alternate envelope casing", payload: `{"Objects":[{"uuid":"` + schedulerBoundsUUID + `"}]}`},
		{name: "conflicting envelope aliases", payload: `{"objects":[{"uuid":"` + schedulerBoundsUUID + `"}],"Objects":[{"uuid":"` + schedulerBoundsUUID + `"}]}`},
		{name: "case-distinct metadata", payload: `{"objects":[{"uuid":"` + schedulerBoundsUUID + `","meta":{"X":1,"x":2}}]}`, wantAccept: true},
		{name: "missing uuid", payload: `{"objects":[{"id":"` + schedulerBoundsUUID + `"}]}`},
		{name: "conflicting uuid aliases", payload: `{"objects":[{"uuid":"` + schedulerBoundsUUID + `","UUID":"` + schedulerBoundsUUID + `"}]}`},
		{name: "exact duplicate arbitrary key", payload: `{"objects":[{"uuid":"` + schedulerBoundsUUID + `","meta":{"x":1,"x":2}}]}`},
		{name: "extra document", payload: schedulerBoundsSuccess() + `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &schedulerBoundsBody{data: []byte(tc.payload)}
			created, _, err, sends := schedulerBoundsCreate(t, body)
			if tc.wantAccept {
				if err != nil || created == nil || sends != 1 || body.closed != 1 {
					t.Fatalf("created=%v err=%v sends=%d closes=%d; want success with one send/close", created, err, sends, body.closed)
				}
				return
			}
			requireSchedulerBoundsError(t, created, err, sends, body.closed)
		})
	}
}

func TestBackupSchedulerCreateAcknowledgementNoProgressTerminates(t *testing.T) {
	body := &schedulerBoundsNoProgressBody{}
	created, _, err, sends := schedulerBoundsCreate(t, body)
	requireSchedulerBoundsError(t, created, err, sends, body.closed)
	if body.reads != 100 {
		t.Fatalf("reader called %d times; want io.Copy no-progress termination at 100", body.reads)
	}
}
