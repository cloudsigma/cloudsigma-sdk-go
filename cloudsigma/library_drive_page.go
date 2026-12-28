package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const libraryDrivePageMaxObjects = 4096

var (
	ErrLibraryDrivePageInvalid   = errors.New("invalid library drive page request")
	ErrLibraryDrivePageResponse  = errors.New("invalid library drive page response")
	ErrLibraryDrivePageRedirect  = errors.New("library drive page redirect refused")
	ErrLibraryDrivePageTransport = errors.New("library drive page transport failed")
)

type libraryDrivePageTimeout struct{}

func (libraryDrivePageTimeout) Error() string   { return "library drive page request timed out" }
func (libraryDrivePageTimeout) Timeout() bool   { return true }
func (libraryDrivePageTimeout) Temporary() bool { return false }

// LibraryDrivePageOptions selects one page. Nil values omit parameters; zero is sent literally.
type LibraryDrivePageOptions struct{ Limit, Offset *int }

// LibraryDrivePage preserves one validated response envelope. Only Bytes
// exposes the potentially sensitive JSON. Use the ordinary redacted form in logs.
type LibraryDrivePage struct{ payload *libraryDrivePagePayload }

// Nested formatting can bypass Format. Keep payload bytes out of the
// wrapper and its directly inspectable fields, as for ServerRaw.
type libraryDrivePagePayload struct{ copyBytes func() []byte }

// Bytes returns an independent copy of the exact validated JSON envelope.
func (p *LibraryDrivePage) Bytes() []byte {
	if p == nil || p.payload == nil {
		return nil
	}
	return p.payload.copyBytes()
}

func (LibraryDrivePage) String() string   { return "LibraryDrivePage[redacted]" }
func (LibraryDrivePage) GoString() string { return "LibraryDrivePage[redacted]" }
func (LibraryDrivePage) Format(s fmt.State, _ rune) {
	_, _ = fmt.Fprint(s, "LibraryDrivePage[redacted]")
}
func (LibraryDrivePage) MarshalJSON() ([]byte, error) {
	return []byte(`"LibraryDrivePage[redacted]"`), nil
}

// ListRawPage reads one bounded GET /libdrives/ response. It rejects redirects
// and never follows pagination links. See docs/library-drive-page.md.
// https://docs.cloudsigma.com/en/latest/libdrives.html#listing
func (s *LibraryDrivesService) ListRawPage(ctx context.Context, opts *LibraryDrivePageOptions) (*LibraryDrivePage, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || s.client == nil {
		return nil, nil, ErrLibraryDrivePageInvalid
	}
	var limit, offset *int
	if opts != nil {
		if opts.Limit != nil {
			n := *opts.Limit
			limit = &n
		}
		if opts.Offset != nil {
			n := *opts.Offset
			offset = &n
		}
	}
	if (limit != nil && *limit < 0) || (offset != nil && *offset < 0) {
		return nil, nil, ErrLibraryDrivePageInvalid
	}
	q := url.Values{}
	if limit != nil {
		q.Set("limit", strconv.Itoa(*limit))
	}
	if offset != nil {
		q.Set("offset", strconv.Itoa(*offset))
	}
	path := "libdrives/"
	if query := q.Encode(); query != "" {
		path += "?" + query
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, libraryDrivePageFailure(ctx, err, ErrLibraryDrivePageInvalid)
	}
	if req.Body != nil && req.Body != http.NoBody {
		_ = req.Body.Close()
		return nil, nil, ErrLibraryDrivePageInvalid
	}
	req.Body, req.GetBody, req.ContentLength = nil, nil, 0
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := s.client.drivePlacementDo(ctx, req, http.StatusOK, ErrLibraryDrivePageRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrLibraryDrivePageRedirect) {
			return nil, nil, ErrLibraryDrivePageRedirect
		}
		if resp != nil || errors.Is(err, ErrDrivePlacementResponse) {
			return nil, resp, ErrLibraryDrivePageResponse
		}
		return nil, nil, libraryDrivePageFailure(ctx, err, ErrLibraryDrivePageTransport)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	meta, valid := libraryDrivePageValidate(data)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if !valid {
		return nil, nil, ErrLibraryDrivePageResponse
	}
	resp.Meta = meta
	return &LibraryDrivePage{payload: &libraryDrivePagePayload{copyBytes: func() []byte { return bytes.Clone(data) }}}, resp, nil
}

func libraryDrivePageFailure(ctx context.Context, cause, fallback error) error {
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
		return libraryDrivePageTimeout{}
	}
	return fallback
}

// Strict validation precedes decoding so duplicate keys, trailing JSON,
// malformed UTF-8 and unpaired surrogates cannot be normalized away.
func libraryDrivePageValidate(data []byte) (*Meta, bool) {
	if len(data) == 0 || len(data) > driveAvoidMaxResponse || !utf8.Valid(data) ||
		!driveSummaryPageValidJSONSurrogates(data) || placementJSONStrict(data) != nil {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var meta *Meta
	var objects bool
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, false
		}
		switch key {
		case "meta":
			meta = libraryDrivePageMeta(dec)
			if meta == nil {
				return nil, false
			}
		case "objects":
			if !libraryDrivePageObjects(dec) {
				return nil, false
			}
			objects = true
		default:
			var skip json.RawMessage
			if strings.EqualFold(key, "meta") || strings.EqualFold(key, "objects") || dec.Decode(&skip) != nil {
				return nil, false
			}
		}
	}
	tok, err := dec.Token()
	return meta, err == nil && tok == json.Delim('}') && meta != nil && objects
}

func libraryDrivePageMeta(dec *json.Decoder) *Meta {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var m Meta
	fields := map[string]*int{"limit": &m.Limit, "offset": &m.Offset, "total_count": &m.TotalCount}
	count := 0
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil
		}
		dest, known := fields[key]
		if !known {
			for name := range fields {
				if strings.EqualFold(key, name) {
					return nil
				}
			}
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return nil
			}
			continue
		}
		// Decode into a token, not &json.Number: the latter also accepts
		// quoted decimal strings, which are not integer metadata.
		tok, err = dec.Token()
		number, ok := tok.(json.Number)
		if err != nil || !ok {
			return nil
		}
		value, err := strconv.ParseInt(number.String(), 10, strconv.IntSize)
		if err != nil || value < 0 {
			return nil
		}
		*dest = int(value)
		count++
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || count != len(fields) {
		return nil
	}
	return &m
}

func libraryDrivePageObjects(dec *json.Decoder) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return false
	}
	for count := 0; dec.More(); count++ {
		if count >= libraryDrivePageMaxObjects {
			return false
		}
		var row json.RawMessage
		if dec.Decode(&row) != nil {
			return false
		}
		row = bytes.TrimSpace(row)
		if len(row) < 2 || row[0] != '{' {
			return false
		}
	}
	tok, err := dec.Token()
	return err == nil && tok == json.Delim(']')
}
