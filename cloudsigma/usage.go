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
	"time"
)

const usageMaxResponseBytes = 8 << 20

// UsageService provides one bounded historical usage page. It is separate from
// CurrentUsage and burst usage; it does not calculate billing or traverse pages.
type UsageService service

// UsageListOptions selects the exclusive date bounds and optional page size.
// Both dates must use YYYY-MM-DD. A nil Limit omits the parameter; a non-nil
// zero deliberately requests all matching records as a single response page.
type UsageListOptions struct {
	PollTimeGT string
	PollTimeLT string
	Limit      *int
}

// UsagePage preserves the complete collection envelope, including unknown fields.
type UsagePage map[string]json.RawMessage

// UsageRecord preserves each record's exact JSON values, including numeric
// lexemes and unknown fields. Amount is not projected or converted to a float.
type UsageRecord map[string]json.RawMessage

// UnmarshalJSON requires an object and preserves its raw field values.
func (p *UsagePage) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := usageDecodeObject(data, &fields); err != nil {
		return err
	}
	*p = fields
	return nil
}

// UnmarshalJSON requires an object and preserves its raw field values.
func (r *UsageRecord) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := usageDecodeObject(data, &fields); err != nil {
		return err
	}
	*r = fields
	return nil
}

func usageDecodeObject(data []byte, dst *map[string]json.RawMessage) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return errors.New("usage JSON value must be an object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid usage JSON object")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("invalid usage JSON object")
	}
	return nil
}

// Usage returns the additive historical usage service without changing Client layout.
func (c *Client) Usage() *UsageService { return (*UsageService)(&c.common) }

// ListRaw fetches exactly one GET /usage/ page for a strict, exclusive date
// range. No next-link traversal, retries, or redirects are performed. The
// operation validates the envelope and preserves every object field as raw JSON.
func (s *UsageService) ListRaw(ctx context.Context, opts UsageListOptions) (*UsagePage, *Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !usageValidDate(opts.PollTimeGT) || !usageValidDate(opts.PollTimeLT) {
		return nil, nil, errors.New("usage bounds must be valid YYYY-MM-DD dates")
	}
	lo, _ := time.Parse("2006-01-02", opts.PollTimeGT)
	hi, _ := time.Parse("2006-01-02", opts.PollTimeLT)
	if !lo.Before(hi) {
		return nil, nil, errors.New("usage lower date must precede upper date")
	}
	if opts.Limit != nil && *opts.Limit < 0 {
		return nil, nil, errors.New("usage limit must not be negative")
	}
	q := url.Values{}
	q.Set("poll_time__gt", opts.PollTimeGT)
	q.Set("poll_time__lt", opts.PollTimeLT)
	if opts.Limit != nil {
		q.Set("limit", strconv.Itoa(*opts.Limit))
	}
	req, err := s.client.NewRequest(http.MethodGet, "usage/?"+q.Encode(), nil)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return s.usageDo(ctx, req)
}

func usageValidDate(value string) bool {
	if len(value) != len("2006-01-02") {
		return false
	}
	parsed, err := time.Parse("2006-01-02", value)
	return err == nil && parsed.Format("2006-01-02") == value
}

func (s *UsageService) usageDo(ctx context.Context, req *http.Request) (*UsagePage, *Response, error) {
	// Client.do owns request dispatch, status decoding, and error-detail lifecycle.
	// Keep its policy while adding a per-operation bounded response transport.
	client := s.client
	httpClient := *client.guardedHTTPClient()
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	capture := &usageBodyCapture{}
	httpClient.Transport = usageBoundedTransport{base: httpClient.Transport, capture: capture}
	var body usageBuffer
	response, err := client.do(ctx, req, &body, &httpClient)
	if err != nil {
		return nil, response, err
	}
	if capture.readErr != nil {
		return nil, response, capture.readErr
	}
	page, err := usageParsePage(body.Bytes())
	if err != nil {
		return nil, response, err
	}
	return page, response, nil
}

type usageBuffer struct{ bytes.Buffer }

// usageBoundedTransport makes c.do's reader context-aware and caps both successful
// and error entities. Redirect Location is removed before legacy error decoding.
type usageBoundedTransport struct {
	base    http.RoundTripper
	capture *usageBodyCapture
}

type usageBodyCapture struct{ readErr error }

func (t usageBoundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 303 || resp.StatusCode == 307 || resp.StatusCode == 308 {
		resp.Header.Del("Location")
	}
	if resp.Body != nil {
		resp.Body = &usageResponseBody{ctx: req.Context(), reader: resp.Body, remaining: usageMaxResponseBytes + 1, capture: t.capture, preserveResponse: resp.StatusCode >= 200 && resp.StatusCode <= 299}
	}
	return resp, nil
}

type usageResponseBody struct {
	ctx              context.Context
	reader           io.ReadCloser
	remaining        int
	stalls           int
	capture          *usageBodyCapture
	preserveResponse bool
}

func (b *usageResponseBody) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if b.remaining <= 0 {
		return 0, errors.New("usage response exceeds size limit")
	}
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.reader.Read(p)
	b.remaining -= n
	if b.remaining == 0 && err == nil {
		return n, errors.New("usage response exceeds size limit")
	}
	if n == 0 && err == nil {
		b.stalls++
		if b.stalls >= 100 {
			err = errors.New("usage response read made no progress")
		}
	} else if n > 0 {
		b.stalls = 0
	}
	if err != nil && err != io.EOF && b.preserveResponse {
		if b.capture != nil {
			b.capture.readErr = err
		}
		return n, io.EOF
	}
	return n, err
}
func (b *usageResponseBody) Close() error { return b.reader.Close() }

func usageReadBounded(ctx context.Context, r io.Reader, max int) ([]byte, error) {
	buf := make([]byte, 0, min(max, 32*1024))
	tmp := make([]byte, 32*1024)
	stalls := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := max + 1 - len(buf)
		if remaining <= 0 {
			return nil, errors.New("usage response exceeds size limit")
		}
		n, err := r.Read(tmp[:min(len(tmp), remaining)])
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			stalls = 0
		}
		if len(buf) > max {
			return nil, errors.New("usage response exceeds size limit")
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			stalls++
			if stalls >= 100 {
				return nil, errors.New("usage response read made no progress")
			}
		}
	}
}

func usageParsePage(data []byte) (*UsagePage, error) {
	if err := usageRejectDuplicateKeys(data); err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := usageDecodeObject(data, &envelope); err != nil {
		return nil, err
	}
	metaRaw, hasMeta := envelope["meta"]
	objectsRaw, hasObjects := envelope["objects"]
	if !hasMeta || !hasObjects || len(bytes.TrimSpace(metaRaw)) == 0 || bytes.TrimSpace(metaRaw)[0] != '{' || len(bytes.TrimSpace(objectsRaw)) == 0 || bytes.TrimSpace(objectsRaw)[0] != '[' {
		return nil, errors.New("usage response has invalid collection envelope")
	}
	var records []json.RawMessage
	if err := json.Unmarshal(objectsRaw, &records); err != nil {
		return nil, errors.New("usage response has invalid objects")
	}
	for _, raw := range records {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return nil, errors.New("usage response contains a non-object record")
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &row); err != nil {
			return nil, errors.New("usage response contains an invalid record")
		}
	}
	page := UsagePage(envelope)
	return &page, nil
}

// usageRejectDuplicateKeys checks every object recursively before map decoding,
// since encoding/json otherwise silently accepts ambiguous repeated keys.
func usageRejectDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := usageParseValue(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("usage response has trailing or malformed JSON")
	}
	return nil
}

func usageParseValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return errors.New("invalid usage JSON")
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return errors.New("invalid usage JSON")
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("invalid usage JSON")
			}
			if seen[key] {
				return errors.New("usage response contains duplicate object keys")
			}
			seen[key] = true
			if err := usageParseValue(dec); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return errors.New("invalid usage JSON")
		}
	case '[':
		for dec.More() {
			if err := usageParseValue(dec); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return errors.New("invalid usage JSON")
		}
	default:
		return fmt.Errorf("invalid usage JSON structure")
	}
	return nil
}
