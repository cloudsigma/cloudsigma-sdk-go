package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const backupSchedulerPageMaxObjects = 4096

var (
	ErrBackupSchedulerPageInvalid   = errors.New("invalid backup scheduler page request")
	ErrBackupSchedulerPageResponse  = errors.New("invalid backup scheduler page response")
	ErrBackupSchedulerPageRedirect  = errors.New("backup scheduler page redirect refused")
	ErrBackupSchedulerPageTransport = errors.New("backup scheduler page transport failed")
)

type backupSchedulerPageTimeout struct{}

func (backupSchedulerPageTimeout) Error() string   { return "backup scheduler page request timed out" }
func (backupSchedulerPageTimeout) Timeout() bool   { return true }
func (backupSchedulerPageTimeout) Temporary() bool { return false }

// BackupSchedulerPageOptions selects one list or detail page. Nil integer
// pointers omit parameters; nonnil zero values are sent literally.
type BackupSchedulerPageOptions struct {
	Type          string
	Limit, Offset *int
}

// ListPage fetches exactly one bounded page from /backupschedulers/.
func (s *BackupSchedulersService) ListPage(ctx context.Context, opts *BackupSchedulerPageOptions) ([]BackupScheduler, *Response, error) {
	return s.listPage(ctx, "backupschedulers/", opts)
}

// ListDetailPage fetches exactly one bounded page from /backupschedulers/detail/.
func (s *BackupSchedulersService) ListDetailPage(ctx context.Context, opts *BackupSchedulerPageOptions) ([]BackupScheduler, *Response, error) {
	return s.listPage(ctx, "backupschedulers/detail/", opts)
}

func (s *BackupSchedulersService) listPage(ctx context.Context, path string, opts *BackupSchedulerPageOptions) ([]BackupScheduler, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || s.client == nil {
		return nil, nil, ErrBackupSchedulerPageInvalid
	}
	kind := ""
	var limit, offset *int
	if opts != nil {
		kind = opts.Type
		if opts.Limit != nil {
			n := *opts.Limit
			limit = &n
		}
		if opts.Offset != nil {
			n := *opts.Offset
			offset = &n
		}
	}
	if kind != "" && kind != "backup" && kind != "migration" && kind != "dr" && kind != "snapshot" {
		return nil, nil, ErrBackupSchedulerPageInvalid
	}
	if (limit != nil && *limit < 0) || (offset != nil && *offset < 0) {
		return nil, nil, ErrBackupSchedulerPageInvalid
	}
	q := url.Values{}
	if kind != "" {
		q.Set("type", kind)
	}
	if limit != nil {
		q.Set("limit", strconv.Itoa(*limit))
	}
	if offset != nil {
		q.Set("offset", strconv.Itoa(*offset))
	}
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, backupSchedulerPageFailure(ctx, err, ErrBackupSchedulerPageInvalid)
	}
	req.GetBody = nil
	req.Body = nil
	req.ContentLength = 0
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := s.client.drivePlacementDo(ctx, req, http.StatusOK, ErrBackupSchedulerPageRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrBackupSchedulerPageRedirect) {
			return nil, nil, ErrBackupSchedulerPageRedirect
		}
		if errors.Is(err, context.Canceled) {
			return nil, nil, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, context.DeadlineExceeded
		}
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, nil, backupSchedulerPageTimeout{}
		}
		if resp != nil {
			return nil, resp, ErrBackupSchedulerPageResponse
		}
		if errors.Is(err, ErrDrivePlacementResponse) {
			return nil, nil, ErrBackupSchedulerPageResponse
		}
		return nil, nil, ErrBackupSchedulerPageTransport
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	objects, meta, err := decodeBackupSchedulerPage(data)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	resp.Meta = meta
	return objects, resp, nil
}

func backupSchedulerPageFailure(ctx context.Context, cause, fallback error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(cause, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var timeout interface{ Timeout() bool }
	if errors.As(cause, &timeout) && timeout.Timeout() {
		return backupSchedulerPageTimeout{}
	}
	return fallback
}

func decodeBackupSchedulerPage(data []byte) ([]BackupScheduler, *Meta, error) {
	if len(data) == 0 || len(data) > driveAvoidMaxResponse || !utf8.Valid(data) || !driveSummaryPageValidJSONSurrogates(data) || placementJSONStrict(data) != nil {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	meta, mok := root["meta"]
	objects, ook := root["objects"]
	parsedMeta, validMeta := backupSchedulerPageParseMeta(meta)
	if !mok || !ook || !validMeta {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	objects = bytes.TrimSpace(objects)
	if len(objects) < 2 || objects[0] != '[' || objects[len(objects)-1] != ']' {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	dec := json.NewDecoder(bytes.NewReader(objects))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	out := make([]BackupScheduler, 0)
	for dec.More() {
		if len(out) >= backupSchedulerPageMaxObjects {
			return nil, nil, ErrBackupSchedulerPageResponse
		}
		var row json.RawMessage
		if err := dec.Decode(&row); err != nil {
			return nil, nil, ErrBackupSchedulerPageResponse
		}
		row = bytes.TrimSpace(row)
		if len(row) < 2 || row[0] != '{' {
			return nil, nil, ErrBackupSchedulerPageResponse
		}
		var object BackupScheduler
		if err := json.Unmarshal(row, &object); err != nil || object == nil {
			return nil, nil, ErrBackupSchedulerPageResponse
		}
		out = append(out, object)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
		return nil, nil, ErrBackupSchedulerPageResponse
	}
	return out, parsedMeta, nil
}

func backupSchedulerPageParseMeta(raw json.RawMessage) (*Meta, bool) {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	values := make([]int, 3)
	for i, key := range []string{"limit", "offset", "total_count"} {
		v, ok := fields[key]
		if !ok {
			return nil, false
		}
		v = bytes.TrimSpace(v)
		if len(v) == 0 || strings.ContainsAny(string(v), ".eE") {
			return nil, false
		}
		n, err := strconv.ParseInt(string(v), 10, strconv.IntSize)
		if err != nil || n < 0 {
			return nil, false
		}
		values[i] = int(n)
	}
	return &Meta{Limit: values[0], Offset: values[1], TotalCount: values[2]}, true
}
