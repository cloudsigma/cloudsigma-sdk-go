package cloudsigma

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// SnapshotCollectionRaw preserves the complete one-page objects/meta response.
// Unknown fields, number lexemes, nulls, and omitted fields remain uninterpreted.
type SnapshotCollectionRaw map[string]json.RawMessage

// UnmarshalJSON requires a JSON object and replaces the receiver only on success.
func (c *SnapshotCollectionRaw) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if len(strings.TrimSpace(string(data))) == 0 || strings.TrimSpace(string(data))[0] != '{' {
		return fmt.Errorf("snapshot collection response must be an object")
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	objects, ok := fields["objects"]
	if !ok || string(objects) == "null" {
		return fmt.Errorf("snapshot collection response must contain objects array")
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(objects, &rows); err != nil || rows == nil {
		return fmt.Errorf("snapshot collection objects must be an array")
	}
	if meta, ok := fields["meta"]; ok && string(meta) != "null" {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(meta, &m); err != nil || m == nil {
			return fmt.Errorf("snapshot collection meta must be an object or null")
		}
	}
	*c = fields
	return nil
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
				return "", fmt.Errorf("invalid snapshot field %q", field)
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

func (s *SnapshotsService) listSnapshotReadRaw(ctx context.Context, path string, query string) (*SnapshotCollectionRaw, *Response, error) {
	if query != "" {
		path += "?" + query
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	value := new(SnapshotCollectionRaw)
	resp, err := s.client.Do(ctx, req, value)
	if err != nil {
		return nil, resp, err
	}
	return value, resp, nil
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
	return s.listSnapshotReadRaw(ctx, "snapshots/", q)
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
	return s.listSnapshotReadRaw(ctx, "snapshots/detail/", q)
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
	if q != "" {
		return s.listRemoteSnapshotRaw(ctx, "remotesnapshots/?"+q)
	}
	return s.listRemoteSnapshotRaw(ctx, "remotesnapshots/")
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
	if q != "" {
		return s.listRemoteSnapshotRaw(ctx, "remotesnapshots/detail/?"+q)
	}
	return s.listRemoteSnapshotRaw(ctx, "remotesnapshots/detail/")
}

func (s *RemoteSnapshotsService) listRemoteSnapshotRaw(ctx context.Context, path string) (*SnapshotCollectionRaw, *Response, error) {
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	value := new(SnapshotCollectionRaw)
	resp, err := s.client.Do(ctx, req, value)
	if err != nil {
		return nil, resp, err
	}
	return value, resp, nil
}
