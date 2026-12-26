package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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
// Fields are unavailable because the guide does not document filters.
// Example (synthetic; does not contact a provider):
//
//	n := 10
//	page, _, err := client.ModernVirtualRouters().ListRaw(ctx, &cloudsigma.ModernVirtualRouterPageOptions{Limit: &n})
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
	return s.fetch(ctx, path, func(raw []byte) error {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return fmt.Errorf("expected modern virtual-router page object")
		}
		if err := requireJSONField(obj, "objects", '['); err != nil {
			return err
		}
		if err := requireJSONField(obj, "meta", '{'); err != nil {
			return err
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(obj["objects"], &rows); err != nil {
			return fmt.Errorf("malformed modern virtual-router page")
		}
		for _, row := range rows {
			var item map[string]json.RawMessage
			if len(row) == 0 || row[0] != '{' || json.Unmarshal(row, &item) != nil || item == nil {
				return fmt.Errorf("malformed modern virtual-router page")
			}
		}
		return nil
	})
}

// GetRaw reads one router and verifies a present UUID agrees with the requested ID.
func (s *ModernVirtualRouterService) GetRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	if !validModernRouterID(id) {
		return nil, nil, fmt.Errorf("invalid modern virtual-router ID")
	}
	return s.fetch(ctx, "virtual_routers/"+url.PathEscape(id)+"/", func(raw []byte) error {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return fmt.Errorf("expected modern virtual-router object")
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
	return s.fetch(ctx, path, func(raw []byte) error {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return fmt.Errorf("expected modern virtual-router response object")
		}
		return nil
	})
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
	if id == "" || id == "." || id == ".." || id == "detail" || id == "schema" || id == "packages" {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '%' || r == '?' || r == '#' {
			return false
		}
	}
	return true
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
	if err != nil || resp == nil {
		return resp, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, ErrModernVirtualRouterRedirect
	}
	resp.Body = &modernGuardBody{body: resp.Body, ctx: req.Context()}
	return resp, nil
}
func (b *modernGuardBody) Read(p []byte) (int, error) {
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
		return n, &ModernVirtualRouterResponseError{reason: "size limit exceeded"}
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
func (s *ModernVirtualRouterService) fetch(ctx context.Context, path string, validate func([]byte) error) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	body := new(modernBody)
	hc := *s.client.guardedHTTPClient()
	next := hc.Transport
	hc.Transport = modernGuardTransport{next: next}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrModernVirtualRouterRedirect }
	resp, err := s.client.do(ctx, req, body, &hc)
	if err != nil {
		return nil, resp, err
	}
	if err := validateStrictJSON(body.b); err != nil {
		return nil, resp, &ModernVirtualRouterResponseError{reason: "malformed JSON"}
	}
	if err := validate(body.b); err != nil {
		return nil, resp, &ModernVirtualRouterResponseError{reason: "unexpected response shape"}
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body.b, &out); err != nil {
		return nil, resp, fmt.Errorf("malformed modern virtual-router response")
	}
	return out, resp, nil
}

// validateStrictJSON rejects duplicate keys recursively and trailing values while
// keeping source numbers as json.RawMessage in the public result.
func validateStrictJSON(raw []byte) error {
	if len(raw) == 0 || len(raw) > modernRouterResponseLimit {
		return fmt.Errorf("invalid size")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var parse func() error
	parse = func() error {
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
				if err := parse(); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return fmt.Errorf("object end")
			}
		case '[':
			for d.More() {
				if err := parse(); err != nil {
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
	if err := parse(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}
