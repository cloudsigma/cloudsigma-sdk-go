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
	"strconv"
	"strings"
	"unicode/utf8"
)

const modernRouterResponseLimit = 8 << 20

// ErrModernVirtualRouterRedirect marks a modern-router read refused at its first redirect.
var ErrModernVirtualRouterRedirect = errors.New("modern virtual-router redirect refused")

// ModernVirtualRouterResponseError reports an oversized or malformed successful response.
type ModernVirtualRouterResponseError struct{ reason string }

func (e *ModernVirtualRouterResponseError) Error() string {
	return "invalid modern virtual-router response: " + e.reason
}

// ModernVirtualRouterService provides explicitly opt-in reads from /virtual_routers/.
// It is separate from the historical VirtualRouters service and never falls back.
type ModernVirtualRouterService service

// ModernVirtualRouters returns the additive service for the documented modern API.
// It does not modify or alias Client.VirtualRouters.
func (c *Client) ModernVirtualRouters() *ModernVirtualRouterService {
	return (*ModernVirtualRouterService)(&c.common)
}

// ModernVirtualRouterPageOptions selects documented pagination parameters.
// Nil pointers omit a key; nonnil pointers preserve explicit zero. Negative values fail.
// A limit of zero requests all items. Only pagination is exposed here.
type ModernVirtualRouterPageOptions struct{ Limit, Offset *int }

// ListRaw reads one page from /virtual_routers/ without following pagination links.
func (s *ModernVirtualRouterService) ListRaw(ctx context.Context, opts *ModernVirtualRouterPageOptions) (map[string]json.RawMessage, *Response, error) {
	return s.page(ctx, "virtual_routers/", opts)
}

// ListDetailRaw reads one page from /virtual_routers/detail/ without link traversal.
func (s *ModernVirtualRouterService) ListDetailRaw(ctx context.Context, opts *ModernVirtualRouterPageOptions) (map[string]json.RawMessage, *Response, error) {
	return s.page(ctx, "virtual_routers/detail/", opts)
}

func (s *ModernVirtualRouterService) page(ctx context.Context, path string, opts *ModernVirtualRouterPageOptions) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	q := url.Values{}
	if opts != nil {
		if opts.Limit != nil {
			if *opts.Limit < 0 {
				return nil, nil, fmt.Errorf("invalid modern virtual-router pagination")
			}
			q.Set("limit", strconv.Itoa(*opts.Limit))
		}
		if opts.Offset != nil {
			if *opts.Offset < 0 {
				return nil, nil, fmt.Errorf("invalid modern virtual-router pagination")
			}
			q.Set("offset", strconv.Itoa(*opts.Offset))
		}
	}
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return s.fetch(ctx, path, func(obj map[string]json.RawMessage) error {
		if err := requireJSONField(obj, "objects", '['); err != nil {
			return err
		}
		if err := requireJSONField(obj, "meta", '{'); err != nil {
			return err
		}
		// The strict pass has already checked syntax and duplicate keys.
		// Inspect one member at a time instead of materializing all rows.
		rows := json.NewDecoder(bytes.NewReader(obj["objects"]))
		if _, err := rows.Token(); err != nil {
			return err
		}
		var row json.RawMessage
		for rows.More() {
			if err := rows.Decode(&row); err != nil || len(row) == 0 || row[0] != '{' {
				return fmt.Errorf("malformed modern virtual-router page")
			}
		}
		return nil
	})
}

// GetRaw requires an exact UUID match and a consistent resource_uri if present.
func (s *ModernVirtualRouterService) GetRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	if !validModernRouterID(id) {
		return nil, nil, fmt.Errorf("invalid modern virtual-router ID")
	}
	return s.fetch(ctx, "virtual_routers/"+url.PathEscape(id)+"/", func(obj map[string]json.RawMessage) error {
		for key := range obj {
			if (strings.EqualFold(key, "uuid") && key != "uuid") || (strings.EqualFold(key, "resource_uri") && key != "resource_uri") {
				return errors.New("ambiguous virtual-router identity")
			}
		}
		if uri, ok := obj["resource_uri"]; ok {
			var rawURI string
			if json.Unmarshal(uri, &rawURI) != nil || rawURI != "/api/2.0/virtual_routers/"+id+"/" {
				return errors.New("conflicting virtual-router resource URI")
			}
		}
		v, ok := obj["uuid"]
		var got string
		if !ok || json.Unmarshal(v, &got) != nil || got != id {
			return fmt.Errorf("modern virtual-router response identity mismatch")
		}
		return nil
	})
}

// SchemaRaw reads top-level field metadata; it is not a nested schema.
func (s *ModernVirtualRouterService) SchemaRaw(ctx context.Context) (map[string]json.RawMessage, *Response, error) {
	return s.object(ctx, "virtual_routers/schema/")
}

// PackagesRaw reads the account/location catalogue without interpreting eligibility or stock.
func (s *ModernVirtualRouterService) PackagesRaw(ctx context.Context) (map[string]json.RawMessage, *Response, error) {
	return s.object(ctx, "virtual_routers/packages/")
}

// ServiceCapabilitiesRaw reads effective capabilities; a 503 is returned as an API error.
func (s *ModernVirtualRouterService) ServiceCapabilitiesRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "service-capabilities/")
}

// ResourceProfileRaw reads the effective resource profile without inferring entitlement.
func (s *ModernVirtualRouterService) ResourceProfileRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "resource-profile/")
}

func (s *ModernVirtualRouterService) object(ctx context.Context, path string) (map[string]json.RawMessage, *Response, error) {
	return s.fetch(ctx, path, nil)
}

func (s *ModernVirtualRouterService) itemObject(ctx context.Context, id, suffix string) (map[string]json.RawMessage, *Response, error) {
	if !validModernRouterID(id) {
		return nil, nil, fmt.Errorf("invalid modern virtual-router ID")
	}
	return s.object(ctx, "virtual_routers/"+url.PathEscape(id)+"/"+suffix)
}

func modernContext(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func validModernRouterID(id string) bool {
	switch strings.ToLower(id) {
	case "detail", "schema", "packages":
		return false
	}
	return validateServerDefinitionID(id) == nil
}

func requireJSONField(obj map[string]json.RawMessage, name string, kind byte) error {
	v, ok := obj[name]
	if !ok || len(v) == 0 || v[0] != kind {
		return fmt.Errorf("malformed modern virtual-router page")
	}
	return nil
}

type modernBody struct{ b []byte }
type modernGuardTransport struct{ next http.RoundTripper }
type modernGuardBody struct {
	body   io.ReadCloser
	ctx    context.Context
	read   int
	stalls int
}

func (t modernGuardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	if resp == nil {
		return nil, &ModernVirtualRouterResponseError{reason: "missing HTTP response"}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, ErrModernVirtualRouterRedirect
	}
	if resp.Body != nil {
		resp.Body = &modernGuardBody{body: resp.Body, ctx: req.Context()}
	}
	return resp, nil
}
func (b *modernGuardBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := modernContext(b.ctx); err != nil {
		return 0, err
	}
	remaining := modernRouterResponseLimit + 1 - b.read
	if remaining <= 0 {
		return 0, &ModernVirtualRouterResponseError{reason: "size limit exceeded"}
	}
	if len(p) > remaining {
		p = p[:remaining]
	}
	n, err := b.body.Read(p)
	b.read += n
	if b.read > modernRouterResponseLimit {
		return 0, &ModernVirtualRouterResponseError{reason: "size limit exceeded"}
	}
	if n == 0 && err == nil {
		b.stalls++
		if b.stalls >= 100 {
			return 0, io.ErrNoProgress
		}
	} else {
		b.stalls = 0
	}
	return n, err
}
func (b *modernGuardBody) Close() error { return b.body.Close() }
func (w *modernBody) Write(p []byte) (int, error) {
	if len(w.b)+len(p) > modernRouterResponseLimit {
		return 0, &ModernVirtualRouterResponseError{reason: "size limit exceeded"}
	}
	w.b = append(w.b, p...)
	return len(p), nil
}
func (s *ModernVirtualRouterService) fetch(ctx context.Context, path string, validate func(map[string]json.RawMessage) error) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	body := new(modernBody)
	hc := s.client.guardedHTTPClient()
	next := hc.Transport
	hc.Transport = modernGuardTransport{next: next}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrModernVirtualRouterRedirect }
	resp, err := s.client.do(ctx, req, body, hc)
	if ctxErr := modernContext(ctx); ctxErr != nil {
		return nil, resp, ctxErr
	}
	if errors.Is(err, ErrModernVirtualRouterRedirect) {
		return nil, nil, ErrModernVirtualRouterRedirect
	}
	if err != nil {
		return nil, resp, err
	}
	if err := validateStrictJSON(body.b); err != nil {
		return nil, resp, &ModernVirtualRouterResponseError{reason: "malformed JSON"}
	}
	var out map[string]json.RawMessage
	if json.Unmarshal(body.b, &out) != nil || out == nil || (validate != nil && validate(out) != nil) {
		return nil, resp, &ModernVirtualRouterResponseError{reason: "unexpected response shape"}
	}
	if err := modernContext(ctx); err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// validateStrictJSON rejects duplicate keys recursively and trailing values while
// keeping source numbers as json.RawMessage in the public result.
func validateStrictJSON(raw []byte) error {
	if len(raw) == 0 || len(raw) > modernRouterResponseLimit || !utf8.Valid(raw) {
		return fmt.Errorf("invalid size")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var parse func(int) error
	parse = func(depth int) error {
		if depth > 128 {
			return errors.New("response nesting limit exceeded")
		}
		t, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := k.(string)
				if !ok || seen[key] {
					return fmt.Errorf("duplicate key")
				}
				seen[key] = true
				if err := parse(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return fmt.Errorf("object end")
			}
		case '[':
			for d.More() {
				if err := parse(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return fmt.Errorf("array end")
			}
		default:
			return fmt.Errorf("unexpected delimiter")
		}
		return nil
	}
	if err := parse(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}
