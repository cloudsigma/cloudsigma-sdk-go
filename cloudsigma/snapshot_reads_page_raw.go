package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// SnapshotCollectionRaw preserves the complete one-page objects/meta response.
// Unknown fields, number lexemes, nulls, and omitted fields remain uninterpreted.
type SnapshotCollectionRaw map[string]json.RawMessage

const snapshotReadResponseLimit = 64 << 20

// ErrSnapshotPageRedirect means a page tried to leave its requested route.
// No Location is followed, including redirects between snapshot namespaces.
var ErrSnapshotPageRedirect = errors.New("snapshot page redirect refused")

// ErrSnapshotPageTooLarge means a page exceeded the per-response byte cap.
var ErrSnapshotPageTooLarge = errors.New("snapshot page exceeds SDK size limit")

// UnmarshalJSON requires a JSON object and replaces the receiver only on success.
func (c *SnapshotCollectionRaw) UnmarshalJSON(data []byte) error {
	fields, err := parseSnapshotCollection(data)
	if err != nil {
		return err
	}
	*c = fields
	return nil
}

func parseSnapshotCollection(data []byte) (map[string]json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, fmt.Errorf("snapshot collection response must be an object")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if _, err := d.Token(); err != nil {
		return nil, fmt.Errorf("invalid snapshot collection envelope")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid snapshot collection envelope")
		}
		key, ok := t.(string)
		if !ok {
			return nil, fmt.Errorf("invalid snapshot collection envelope")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate snapshot collection envelope key")
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, fmt.Errorf("invalid snapshot collection envelope")
		}
		fields[key] = raw
	}
	if _, err := d.Token(); err != nil {
		return nil, fmt.Errorf("invalid snapshot collection envelope")
	}
	var extra json.RawMessage
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("trailing snapshot collection document")
	}
	// RawMessage tokens were validated by the outer decoder. Inspect each
	// row separately so this step does not allocate a second full page of rows.
	rows := json.NewDecoder(bytes.NewReader(fields["objects"]))
	if token, err := rows.Token(); err != nil || token != json.Delim('[') {
		return nil, fmt.Errorf("snapshot collection response must contain objects array")
	}
	var row json.RawMessage
	for rows.More() {
		if err := rows.Decode(&row); err != nil || len(row) == 0 || row[0] != '{' {
			return nil, fmt.Errorf("snapshot collection rows must be objects")
		}
	}
	if token, err := rows.Token(); err != nil || token != json.Delim(']') {
		return nil, fmt.Errorf("invalid snapshot collection array")
	}
	if meta, ok := fields["meta"]; ok && !bytes.Equal(meta, []byte("null")) && (len(meta) == 0 || meta[0] != '{') {
		return nil, fmt.Errorf("snapshot collection meta must be an object or null")
	}
	return fields, nil
}

// SnapshotSummaryPageOptions specifies one summary request. Nil pagination omits
// both parameters; a nonnil pointer explicitly sends limit, including zero.
// Fields is an opt-in API query projection and does not change returned raw data.
type SnapshotSummaryPageOptions struct {
	Limit  *int
	Offset *int
	Fields []string
}

// SnapshotDetailPageOptions specifies one detail request and optional drive filter.
// Nil pagination omits both parameters; a nonnil pointer explicitly sends limit,
// including zero. Fields is an opt-in API query projection.
type SnapshotDetailPageOptions struct {
	Limit  *int
	Offset *int
	Fields []string
	Drive  string
}

func snapshotReadQuery(limit, offset *int, fields []string, drive string) (string, error) {
	values := url.Values{}
	if limit != nil {
		if *limit < 0 {
			return "", fmt.Errorf("negative snapshot limit")
		}
		values.Set("limit", fmt.Sprint(*limit))
	}
	if offset != nil {
		if *offset < 0 {
			return "", fmt.Errorf("negative snapshot offset")
		}
		values.Set("offset", fmt.Sprint(*offset))
	}
	if len(fields) != 0 {
		seen := map[string]bool{}
		for _, field := range fields {
			if !snapshotFieldName(field) || seen[field] {
				return "", fmt.Errorf("invalid snapshot field")
			}
			seen[field] = true
		}
		values.Set("fields", strings.Join(fields, ","))
	}
	if drive != "" {
		if !snapshotSegment(drive) {
			return "", fmt.Errorf("invalid snapshot drive identifier")
		}
		values.Set("drive", drive)
	}
	return values.Encode(), nil
}

func snapshotFieldName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}
func snapshotSegment(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func snapshotPage(ctx context.Context, c *Client, path, query string) (*SnapshotCollectionRaw, *Response, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("snapshot page context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if query != "" {
		path += "?" + query
	}
	req, err := c.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	return snapshotReadDo(c, ctx, req)
}

// ListSummaryPage reads exactly one GET /snapshots/ page, optionally projecting
// fields. It never follows response pagination links. No existing method changes.
func (s *SnapshotsService) ListSummaryPage(ctx context.Context, opts *SnapshotSummaryPageOptions) (*SnapshotCollectionRaw, *Response, error) {
	var q string
	var err error
	if opts != nil {
		q, err = snapshotReadQuery(opts.Limit, opts.Offset, opts.Fields, "")
	}
	if err != nil {
		return nil, nil, err
	}
	return snapshotPage(ctx, s.client, "snapshots/", q)
}

// ListDetailPage reads exactly one GET /snapshots/detail/ page with optional
// field projection and drive filtering. It never follows response links.
func (s *SnapshotsService) ListDetailPage(ctx context.Context, opts *SnapshotDetailPageOptions) (*SnapshotCollectionRaw, *Response, error) {
	var q string
	var err error
	if opts != nil {
		q, err = snapshotReadQuery(opts.Limit, opts.Offset, opts.Fields, opts.Drive)
	}
	if err != nil {
		return nil, nil, err
	}
	return snapshotPage(ctx, s.client, "snapshots/detail/", q)
}

// ListSummaryPage reads exactly one GET /remotesnapshots/ summary page. Remote
// snapshot listing is separate from local snapshots and performs no fallback.
func (s *RemoteSnapshotsService) ListSummaryPage(ctx context.Context, opts *SnapshotSummaryPageOptions) (*SnapshotCollectionRaw, *Response, error) {
	var q string
	var err error
	if opts != nil {
		q, err = snapshotReadQuery(opts.Limit, opts.Offset, opts.Fields, "")
	}
	if err != nil {
		return nil, nil, err
	}
	return snapshotPage(ctx, s.client, "remotesnapshots/", q)
}

// ListDetailPage reads exactly one GET /remotesnapshots/detail/ page with
// optional field projection and drive filtering. It never follows response links.
func (s *RemoteSnapshotsService) ListDetailPage(ctx context.Context, opts *SnapshotDetailPageOptions) (*SnapshotCollectionRaw, *Response, error) {
	var q string
	var err error
	if opts != nil {
		q, err = snapshotReadQuery(opts.Limit, opts.Offset, opts.Fields, opts.Drive)
	}
	if err != nil {
		return nil, nil, err
	}
	return snapshotPage(ctx, s.client, "remotesnapshots/detail/", q)
}

// snapshotPageTransport belongs to a single page request. It sits outside the
// existing origin guard but inside net/http's redirect and cookie processing.
type snapshotPageTransport struct {
	next     http.RoundTripper
	redirect *Response
	readErr  error
}

func (t *snapshotPageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("missing snapshot page HTTP response")
	}
	switch resp.StatusCode {
	case 301, 302, 303, 307, 308:
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		t.redirect = newResponse(resp)
		return nil, ErrSnapshotPageRedirect
	}
	if resp.Body != nil {
		resp.Body = &snapshotPageReader{body: resp.Body, ctx: req.Context(), remaining: snapshotReadResponseLimit, owner: t}
	}
	return resp, nil
}

type snapshotPageReader struct {
	body      io.ReadCloser
	ctx       context.Context
	remaining int
	empty     int
	owner     *snapshotPageTransport
}

func (r *snapshotPageReader) Close() error { return r.body.Close() }

func (r *snapshotPageReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.owner.readErr != nil {
		return 0, r.owner.readErr
	}
	n, err := r.body.Read(p[:min(len(p), r.remaining+1)])
	if n > r.remaining {
		r.owner.readErr = ErrSnapshotPageTooLarge
		return 0, r.owner.readErr
	}
	if n > 0 {
		r.remaining -= n
		r.empty = 0
	} else if err == nil {
		r.empty++
		if r.empty >= 100 {
			r.owner.readErr = io.ErrNoProgress
			return 0, r.owner.readErr
		}
	}
	return n, err
}

func snapshotReadDo(c *Client, ctx context.Context, req *http.Request) (*SnapshotCollectionRaw, *Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	hc := c.guardedHTTPClient()
	tr := &snapshotPageTransport{next: hc.Transport}
	hc.Transport = tr
	var body bytes.Buffer
	resp, err := c.do(ctx, req, &body, hc)
	if tr.redirect != nil {
		return nil, tr.redirect, ErrSnapshotPageRedirect
	}
	if ctx.Err() != nil {
		return nil, resp, ctx.Err()
	}
	if tr.readErr != nil {
		// Preserve a real provider status error (including the typed error
		// mode) even when its body could not be read in full.
		if resp != nil && err != nil {
			return nil, resp, err
		}
		return nil, resp, tr.readErr
	}
	if err != nil {
		return nil, resp, err
	}
	value := new(SnapshotCollectionRaw)
	if err := value.UnmarshalJSON(body.Bytes()); err != nil {
		return nil, resp, err
	}
	return value, resp, nil
}
