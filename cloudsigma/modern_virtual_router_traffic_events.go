package cloudsigma

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ModernVirtualRouterTrafficEventsOptions selects one page and representation.
type ModernVirtualRouterTrafficEventsOptions struct {
	After       string
	Limit       int
	Format      string
	Source      string
	Action      string
	Application string
}

// ModernVirtualRouterTrafficPage preserves representation bytes and optional pagination metadata.
type ModernVirtualRouterTrafficPage struct {
	Data       []byte
	Format     string
	NextCursor *string
	HasMore    *bool
	CursorGap  *bool
	SourceGaps *string
}

// TrafficEventsRaw fetches exactly one event page. The caller advances After after successful processing.
func (s *ModernVirtualRouterService) TrafficEventsRaw(ctx context.Context, id string, opts ModernVirtualRouterTrafficEventsOptions) (*ModernVirtualRouterTrafficPage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	if !validModernRouterID(id) {
		return nil, nil, errors.New("invalid modern virtual-router ID")
	}
	if opts.Limit < 1 || opts.Limit > 1000 || (opts.Format != "json" && opts.Format != "ndjson" && opts.Format != "csv") || !trafficEventEnum(opts.Source, "", "appid", "domain", "connection", "tls") || !trafficEventEnum(opts.Action, "", "blocked", "allowed", "observed", "unknown") || !utf8.ValidString(opts.Application) || hasTrafficControl(opts.Application) {
		return nil, nil, errors.New("invalid modern virtual-router traffic event options")
	}
	after := opts.After
	if after == "" {
		after = "0"
	} else if !trafficEventDecimal(after) || len(after) > 256 {
		return nil, nil, errors.New("invalid modern virtual-router traffic cursor")
	}
	q := url.Values{}
	q.Set("after", after)
	q.Set("limit", strconv.Itoa(opts.Limit))
	q.Set("format", opts.Format)
	if opts.Source != "" {
		q.Set("source", opts.Source)
	}
	if opts.Action != "" {
		q.Set("action", opts.Action)
	}
	if opts.Application != "" {
		q.Set("application", opts.Application)
	}
	path := "virtual_routers/" + url.PathEscape(id) + "/traffic-reporting/events/?" + q.Encode()
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if ctxErr := modernContext(ctx); ctxErr != nil {
		return nil, nil, ctxErr
	}
	if err != nil {
		return nil, nil, errors.New("unable to prepare modern virtual-router traffic event request")
	}
	req.Header.Set("Accept", trafficEventAccept(opts.Format))
	req.Header.Set("Accept-Encoding", "identity")
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	hc := s.client.guardedHTTPClient()
	hc.Transport = modernGuardTransport{next: hc.Transport}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrModernVirtualRouterRedirect }
	body := new(modernBody)
	resp, err := s.client.do(ctx, req, body, hc)
	if ctxErr := modernContext(ctx); ctxErr != nil {
		return nil, resp, ctxErr
	}
	if errors.Is(err, ErrModernVirtualRouterRedirect) {
		return nil, nil, ErrModernVirtualRouterRedirect
	}
	if err != nil {
		if resp != nil && resp.Response != nil && (resp.StatusCode < 200 || resp.StatusCode > 299) {
			return nil, resp, &ModernVirtualRouterTrafficError{StatusCode: resp.StatusCode}
		}
		var size *ModernVirtualRouterResponseError
		if errors.As(err, &size) {
			return nil, resp, size
		}
		if errors.Is(err, context.Canceled) {
			return nil, resp, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, resp, context.DeadlineExceeded
		}
		if errors.Is(err, io.ErrNoProgress) {
			return nil, resp, io.ErrNoProgress
		}
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "response read failed"}
	}
	if resp == nil || resp.Response == nil {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "missing HTTP response"}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp, &ModernVirtualRouterTrafficError{StatusCode: resp.StatusCode}
	}
	if resp.Response.Uncompressed || len(trafficEventHeaderValues(resp.Header, "Content-Encoding")) != 0 {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected content encoding"}
	}
	ct := trafficEventHeaderValues(resp.Header, "Content-Type")
	if len(ct) != 1 {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected content type"}
	}
	media, _, me := mime.ParseMediaType(ct[0])
	if me != nil || !trafficEventMedia(opts.Format, media) {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected content type"}
	}
	page := &ModernVirtualRouterTrafficPage{Data: append([]byte(nil), body.b...), Format: opts.Format}
	if err := trafficEventValidate(ctx, page, resp.Header); err != nil {
		if ctxErr := modernContext(ctx); ctxErr != nil {
			return nil, resp, ctxErr
		}
		return nil, resp, &ModernVirtualRouterTrafficError{reason: err.Error()}
	}
	if page.HasMore != nil && *page.HasMore && !trafficEventAfter(page.NextCursor, after) {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "incomplete pagination metadata"}
	}
	if err := modernContext(ctx); err != nil {
		return nil, resp, err
	}
	return page, resp, nil
}
func trafficEventEnum(v string, allowed ...string) bool {
	for _, x := range allowed {
		if v == x {
			return true
		}
	}
	return false
}
func trafficEventDecimal(v string) bool {
	if v == "0" || v == "" {
		return v == "0"
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return v[0] != '0'
}
func hasTrafficControl(v string) bool {
	for _, r := range v {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
func trafficEventMedia(format, media string) bool {
	switch format {
	case "json":
		return strings.EqualFold(media, "application/json")
	case "ndjson":
		return strings.EqualFold(media, "application/x-ndjson") || strings.EqualFold(media, "application/ndjson")
	case "csv":
		return strings.EqualFold(media, "text/csv")
	}
	return false
}
func trafficEventAccept(format string) string {
	switch format {
	case "json":
		return "application/json"
	case "ndjson":
		return "application/x-ndjson, application/ndjson"
	default:
		return "text/csv"
	}
}
func trafficEventHeaderValues(h http.Header, name string) []string {
	var out []string
	for k, v := range h {
		if strings.EqualFold(k, name) {
			out = append(out, v...)
		}
	}
	return out
}
func trafficEventValidate(ctx context.Context, p *ModernVirtualRouterTrafficPage, h http.Header) error {
	if !utf8.Valid(p.Data) {
		return errors.New("invalid UTF-8 representation")
	}
	var jsonNext *string
	var jsonMore *bool
	if p.Format == "json" {
		if err := validateStrictJSON(p.Data); err != nil {
			return errors.New("malformed JSON")
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(p.Data, &obj) != nil || obj == nil {
			return errors.New("unexpected JSON shape")
		}
		if raw, ok := obj["next_cursor"]; ok {
			var v string
			if trafficEventJSONDecimal(raw, &v) != nil || !trafficEventDecimal(v) || len(v) > 256 {
				return errors.New("invalid pagination metadata")
			}
			jsonNext = &v
		}
		if raw, ok := obj["has_more"]; ok {
			var v bool
			if string(raw) != "true" && string(raw) != "false" {
				return errors.New("invalid pagination metadata")
			}
			if string(raw) == "true" {
				v = true
			} else {
				v = false
			}
			jsonMore = &v
		}
		if raw, ok := obj["cursor_gap"]; ok {
			var v bool
			if string(raw) != "true" && string(raw) != "false" {
				return errors.New("invalid pagination metadata")
			}
			if string(raw) == "true" {
				v = true
			} else {
				v = false
			}
			p.CursorGap = &v
		}
	} else if p.Format == "ndjson" {
		if len(p.Data) > 0 {
			remaining := p.Data
			for len(remaining) > 0 {
				line, rest, found := bytes.Cut(remaining, []byte("\n"))
				remaining = rest
				if err := modernContext(ctx); err != nil {
					return err
				}
				if !found && len(line) == 0 {
					break
				}
				line = bytes.TrimSuffix(line, []byte("\r"))
				if len(line) == 0 || validateStrictJSON(line) != nil {
					return errors.New("malformed NDJSON")
				}
			}
		}
	} else {
		if bytes.Count(p.Data, []byte(",")) > 100000 {
			return errors.New("CSV complexity limit exceeded")
		}
		r := csv.NewReader(bytes.NewReader(p.Data))
		r.FieldsPerRecord = -1
		for {
			if err := modernContext(ctx); err != nil {
				return err
			}
			_, e := r.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return errors.New("malformed CSV")
			}
		}
	}
	var err error
	headerNext, err := trafficEventHeader(h, "X-Next-Cursor", func(v string) bool { return trafficEventDecimal(v) && len(v) <= 256 })
	if err != nil {
		return errors.New("invalid pagination metadata")
	}
	headerMoreText, err := trafficEventHeader(h, "X-Has-More", func(v string) bool { return v == "true" || v == "false" })
	if err != nil {
		return errors.New("invalid pagination metadata")
	}
	if jsonNext != nil && headerNext != nil && *jsonNext != *headerNext {
		return errors.New("conflicting pagination metadata")
	}
	var headerMore *bool
	if headerMoreText != nil {
		v := *headerMoreText == "true"
		headerMore = &v
	}
	if jsonMore != nil && headerMore != nil && *jsonMore != *headerMore {
		return errors.New("conflicting pagination metadata")
	}
	if headerNext != nil {
		p.NextCursor = headerNext
	} else {
		p.NextCursor = jsonNext
	}
	if headerMore != nil {
		p.HasMore = headerMore
	} else {
		p.HasMore = jsonMore
	}
	gapText, gapErr := trafficEventHeader(h, "X-Cursor-Gap", func(v string) bool { return v == "true" || v == "false" })
	if gapErr != nil {
		return errors.New("invalid pagination metadata")
	}
	if gapText != nil {
		v := *gapText == "true"
		if p.CursorGap != nil && *p.CursorGap != v {
			return errors.New("conflicting pagination metadata")
		}
		p.CursorGap = &v
	}
	if p.SourceGaps, err = trafficEventHeader(h, "X-Source-Gaps", func(v string) bool { return trafficEventDecimal(v) && len(v) <= 256 }); err != nil {
		return errors.New("invalid pagination metadata")
	}
	if p.HasMore != nil && *p.HasMore && p.NextCursor == nil {
		return errors.New("incomplete pagination metadata")
	}
	return nil
}
func trafficEventAfter(cursor *string, after string) bool {
	if cursor == nil {
		return false
	}
	a, b := strings.TrimLeft(after, "0"), strings.TrimLeft(*cursor, "0")
	if a == "" {
		a = "0"
	}
	if b == "" {
		b = "0"
	}
	return len(b) > len(a) || (len(b) == len(a) && b > a)
}
func trafficEventHeader(h http.Header, name string, valid func(string) bool) (*string, error) {
	var vals []string
	for k, v := range h {
		if strings.EqualFold(k, name) {
			vals = append(vals, v...)
		}
	}
	if len(vals) == 0 {
		return nil, nil
	}
	if len(vals) != 1 || !valid(vals[0]) {
		return nil, fmt.Errorf("invalid header")
	}
	v := vals[0]
	return &v, nil
}

func trafficEventJSONDecimal(raw json.RawMessage, out *string) error {
	if len(raw) > 0 && raw[0] == '"' {
		return json.Unmarshal(raw, out)
	}
	*out = string(raw)
	return nil
}
