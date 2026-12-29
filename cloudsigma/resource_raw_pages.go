package cloudsigma

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

var (
	// ErrRawPageInvalid reports invalid arguments or a nil client/service.
	ErrRawPageInvalid = errors.New("invalid raw page request")
	// ErrRawPageResponse reports a missing, unsuccessful, or invalid response.
	ErrRawPageResponse = errors.New("invalid raw page response")
	// ErrRawPageRedirect reports that the fixed raw-page request was redirected.
	ErrRawPageRedirect = errors.New("raw page redirect refused")
	// ErrRawPageTransport reports a sanitized non-timeout transport failure.
	ErrRawPageTransport = errors.New("raw page transport failed")
)

// RawPageOptions selects a page. Nil fields omit parameters; zero is sent literally.
type RawPageOptions struct{ Limit, Offset *int }

// RawResourcePage preserves one validated raw collection envelope. Bytes is the
// sole accessor for its potentially sensitive JSON; do not log returned bytes.
type RawResourcePage struct{ payload *rawResourcePagePayload }
type rawResourcePagePayload struct{ copyBytes func() []byte }

// Bytes returns an independent copy of the exact validated response envelope.
func (p *RawResourcePage) Bytes() []byte {
	if p == nil || p.payload == nil || p.payload.copyBytes == nil {
		return nil
	}
	return p.payload.copyBytes()
}

func (RawResourcePage) String() string   { return "RawResourcePage[redacted]" }
func (RawResourcePage) GoString() string { return "RawResourcePage[redacted]" }
func (RawResourcePage) Format(s fmt.State, _ rune) {
	_, _ = fmt.Fprint(s, "RawResourcePage[redacted]")
}
func (RawResourcePage) MarshalJSON() ([]byte, error) {
	return []byte(`"RawResourcePage[redacted]"`), nil
}

// ListSummaryRawPage reads one bounded GET /servers/ envelope without typed
// projection. See docs/raw-collection-pages.md.
func (s *ServersService) ListSummaryRawPage(ctx context.Context, opts *RawPageOptions) (*RawResourcePage, *Response, error) {
	var c *Client
	if s != nil {
		c = s.client
	}
	return c.listRawResourcePage(ctx, opts, "servers/")
}

// ListDetailRawPage reads one bounded GET /servers/detail/ envelope without
// typed projection. See docs/raw-collection-pages.md.
func (s *ServersService) ListDetailRawPage(ctx context.Context, opts *RawPageOptions) (*RawResourcePage, *Response, error) {
	var c *Client
	if s != nil {
		c = s.client
	}
	return c.listRawResourcePage(ctx, opts, "servers/detail/")
}

// ListDetailRawPage reads one bounded GET /drives/detail/ envelope without
// typed projection. See docs/raw-collection-pages.md.
func (s *DrivesService) ListDetailRawPage(ctx context.Context, opts *RawPageOptions) (*RawResourcePage, *Response, error) {
	var c *Client
	if s != nil {
		c = s.client
	}
	return c.listRawResourcePage(ctx, opts, "drives/detail/")
}

func (c *Client) listRawResourcePage(ctx context.Context, opts *RawPageOptions, path string) (*RawResourcePage, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if c == nil {
		return nil, nil, ErrRawPageInvalid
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
		return nil, nil, ErrRawPageInvalid
	}
	q := url.Values{}
	if limit != nil {
		q.Set("limit", strconv.Itoa(*limit))
	}
	if offset != nil {
		q.Set("offset", strconv.Itoa(*offset))
	}
	if query := q.Encode(); query != "" {
		path += "?" + query
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	req, err := c.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, rawPageFailure(ctx, err, ErrRawPageInvalid)
	}
	if req.Body != nil && req.Body != http.NoBody {
		_ = req.Body.Close()
		return nil, nil, ErrRawPageInvalid
	}
	req.Body, req.GetBody, req.ContentLength = nil, nil, 0
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := c.drivePlacementDo(ctx, req, http.StatusOK, ErrRawPageRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrRawPageRedirect) {
			return nil, nil, ErrRawPageRedirect
		}
		if resp != nil || errors.Is(err, ErrDrivePlacementResponse) {
			return nil, resp, ErrRawPageResponse
		}
		return nil, nil, rawPageFailure(ctx, err, ErrRawPageTransport)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	meta, valid := libraryDrivePageValidate(data)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !valid {
		return nil, nil, ErrRawPageResponse
	}
	resp.Meta = meta
	return &RawResourcePage{payload: &rawResourcePagePayload{copyBytes: func() []byte { return bytes.Clone(data) }}}, resp, nil
}

type rawPageTimeout struct{}

func (rawPageTimeout) Error() string   { return "raw page request timed out" }
func (rawPageTimeout) Timeout() bool   { return true }
func (rawPageTimeout) Temporary() bool { return false }

func rawPageFailure(ctx context.Context, cause, fallback error) error {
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
		return rawPageTimeout{}
	}
	return fallback
}
