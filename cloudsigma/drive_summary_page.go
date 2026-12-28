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

const (
	driveSummaryPageMaxFields      = 256
	driveSummaryPageMaxFieldBytes  = 128
	driveSummaryPageMaxJoinedBytes = 4096
)

var (
	ErrDriveSummaryPageInvalid   = errors.New("invalid drive summary page request")
	ErrDriveSummaryPageResponse  = errors.New("invalid drive summary page response")
	ErrDriveSummaryPageRedirect  = errors.New("drive summary page redirect refused")
	ErrDriveSummaryPageTransport = errors.New("drive summary page transport failed")
)

type driveSummaryPageTimeout struct{}

func (driveSummaryPageTimeout) Error() string   { return "drive summary page request timed out" }
func (driveSummaryPageTimeout) Timeout() bool   { return true }
func (driveSummaryPageTimeout) Temporary() bool { return false }

// DriveSummaryPageOptions selects one bounded brief listing. Nil integer
// pointers omit that parameter; an explicit zero is sent literally.
type DriveSummaryPageOptions struct {
	Limit, Offset *int
	Fields        []string
}

// ListSummaryPage issues exactly one GET /drives/ request. It never follows
// pagination links; see docs/drive-summary-page.md for policy and limits.
func (s *DrivesService) ListSummaryPage(ctx context.Context, opts *DriveSummaryPageOptions) (*DriveSummaryPage, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || s.client == nil {
		return nil, nil, ErrDriveSummaryPageInvalid
	}

	// Snapshot caller-owned values before request construction can retrieve credentials.
	var limit, offset *int
	var fields []string
	if opts != nil {
		if len(opts.Fields) > driveSummaryPageMaxFields {
			return nil, nil, ErrDriveSummaryPageInvalid
		}
		if opts.Limit != nil {
			n := *opts.Limit
			limit = &n
		}
		if opts.Offset != nil {
			n := *opts.Offset
			offset = &n
		}
		fields = append([]string(nil), opts.Fields...)
	}
	if (limit != nil && *limit < 0) || (offset != nil && *offset < 0) {
		return nil, nil, ErrDriveSummaryPageInvalid
	}
	if len(fields) > driveSummaryPageMaxFields {
		return nil, nil, ErrDriveSummaryPageInvalid
	}
	joined := 0
	for _, f := range fields {
		if len(f) == 0 || len(f) > driveSummaryPageMaxFieldBytes {
			return nil, nil, ErrDriveSummaryPageInvalid
		}
		for i := 0; i < len(f); i++ {
			c := f[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
				return nil, nil, ErrDriveSummaryPageInvalid
			}
		}
		joined += len(f)
	}
	if len(fields) > 1 {
		joined += len(fields) - 1
	}
	if joined > driveSummaryPageMaxJoinedBytes {
		return nil, nil, ErrDriveSummaryPageInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	q := url.Values{}
	if limit != nil {
		q.Set("limit", strconv.Itoa(*limit))
	}
	if offset != nil {
		q.Set("offset", strconv.Itoa(*offset))
	}
	if len(fields) != 0 {
		q.Set("fields", strings.Join(fields, ","))
	}
	path := "drives/"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, context.Canceled) {
			return nil, nil, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, context.DeadlineExceeded
		}
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, nil, driveSummaryPageTimeout{}
		}
		return nil, nil, ErrDriveSummaryPageInvalid
	}
	req.GetBody = nil
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := s.client.drivePlacementDo(ctx, req, http.StatusOK, ErrDriveSummaryPageRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrDriveSummaryPageRedirect) {
			return nil, nil, ErrDriveSummaryPageRedirect
		}
		if errors.Is(err, context.Canceled) {
			return nil, nil, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, context.DeadlineExceeded
		}
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, nil, driveSummaryPageTimeout{}
		}
		if resp != nil {
			return nil, resp, ErrDriveSummaryPageResponse
		}
		if errors.Is(err, ErrDrivePlacementResponse) {
			return nil, nil, ErrDriveSummaryPageResponse
		}
		return nil, nil, ErrDriveSummaryPageTransport
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	page, err := decodeDriveSummaryPage(data)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, ErrDriveSummaryPageResponse
	}
	return page, resp, nil
}

func decodeDriveSummaryPage(data []byte) (*DriveSummaryPage, error) {
	if len(data) == 0 || len(data) > driveAvoidMaxResponse || !utf8.Valid(data) || !driveSummaryPageValidJSONSurrogates(data) || placementJSONStrict(data) != nil {
		return nil, ErrDriveSummaryPageResponse
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, ErrDriveSummaryPageResponse
	}
	meta, mok := root["meta"]
	objects, ook := root["objects"]
	if !mok || !ook || len(meta) == 0 || bytes.Equal(bytes.TrimSpace(meta), []byte("null")) {
		return nil, ErrDriveSummaryPageResponse
	}
	meta = bytes.TrimSpace(meta)
	if len(meta) < 2 || meta[0] != '{' {
		return nil, ErrDriveSummaryPageResponse
	}
	objects = bytes.TrimSpace(objects)
	if len(objects) < 2 || objects[0] != '[' || objects[len(objects)-1] != ']' {
		return nil, ErrDriveSummaryPageResponse
	}
	// The strict pass validates all JSON structure. Stream the rows into one
	// reused RawMessage to avoid per-row maps or a page-sized slice allocation.
	decoder := json.NewDecoder(bytes.NewReader(objects))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('[') {
		return nil, ErrDriveSummaryPageResponse
	}
	var row json.RawMessage
	for decoder.More() {
		if err := decoder.Decode(&row); err != nil {
			return nil, ErrDriveSummaryPageResponse
		}
		row = bytes.TrimSpace(row)
		if len(row) < 2 || row[0] != '{' {
			return nil, ErrDriveSummaryPageResponse
		}
	}
	if token, err = decoder.Token(); err != nil || token != json.Delim(']') {
		return nil, ErrDriveSummaryPageResponse
	}
	page := DriveSummaryPage(root)
	return &page, nil
}

// encoding/json replaces unpaired escaped surrogates; reject them before decode.
func driveSummaryPageValidJSONSurrogates(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if i >= len(b) {
			return false
		}
		if b[i] != 'u' {
			continue
		}
		if i+4 >= len(b) {
			return false
		}
		n, ok := driveSummaryPageHex4(b[i+1 : i+5])
		if !ok {
			return false
		}
		i += 4
		if n >= 0xDC00 && n <= 0xDFFF {
			return false
		}
		if n >= 0xD800 && n <= 0xDBFF {
			if i+6 >= len(b) || b[i+1] != '\\' || b[i+2] != 'u' {
				return false
			}
			low, ok := driveSummaryPageHex4(b[i+3 : i+7])
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return false
			}
			i += 6
		}
	}
	return true
}
func driveSummaryPageHex4(b []byte) (uint16, bool) {
	if len(b) != 4 {
		return 0, false
	}
	var n uint16
	for _, c := range b {
		n <<= 4
		switch {
		case c >= '0' && c <= '9':
			n |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			n |= uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			n |= uint16(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return n, true
}
