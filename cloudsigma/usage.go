package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const usageMaxResponseBytes = 8 << 20

var errUsageRedirect = errors.New("usage redirect refused")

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
// range. It accepts at most 8 MiB and 128 levels of JSON nesting, rejects
// duplicate keys and preserves every object field as raw JSON. It never
// follows pagination links or redirects and does not retry requests.
func (s *UsageService) ListRaw(ctx context.Context, opts UsageListOptions) (*UsagePage, *Response, error) {
	if ctx == nil {
		return nil, nil, errors.New("usage requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	lo, errLo := time.Parse("2006-01-02", opts.PollTimeGT)
	hi, errHi := time.Parse("2006-01-02", opts.PollTimeLT)
	if errLo != nil || errHi != nil || lo.Year() == 0 || hi.Year() == 0 {
		return nil, nil, errors.New("usage bounds must be valid YYYY-MM-DD dates")
	}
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

func (s *UsageService) usageDo(ctx context.Context, req *http.Request) (*UsagePage, *Response, error) {
	// Keep the shared destination checks, status decoding and error details.
	// guardedHTTPClient returns a per-call copy, not the caller's client.
	client := s.client
	hc := client.guardedHTTPClient()
	transport := &usageBoundedTransport{next: hc.Transport}
	hc.Transport = transport
	var body bytes.Buffer
	response, err := client.do(ctx, req, &body, hc)
	if transport.redirect != nil {
		return nil, transport.redirect, errUsageRedirect
	}
	// Client.do returns nil on a failed copy of a 2xx body. Keep the HTTP
	// metadata even in that case; a partial page is never a valid result.
	if response == nil && transport.first != nil {
		response = newResponse(transport.first)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, response, ctxErr
	}
	if err != nil {
		return nil, response, err
	}
	page, err := usageParsePage(ctx, body.Bytes())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, response, ctxErr
	}
	return page, response, err
}

// This transport belongs to one request. It sits between the SDK's origin
// guard and net/http's Location parsing, cookie updates and redirect policy.
type usageBoundedTransport struct {
	next     http.RoundTripper
	first    *http.Response
	redirect *Response
}

func (t *usageBoundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("missing usage HTTP response")
	}
	switch resp.StatusCode {
	case 301, 302, 303, 307, 308:
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		// Only expose the status and request ID. In particular, do not read
		// the body, mutate shared headers, or pass Set-Cookie to a client jar.
		h := make(http.Header)
		if id := resp.Header.Get(headerRequestID); id != "" {
			h.Set(headerRequestID, id)
		}
		t.redirect = newResponse(&http.Response{
			StatusCode: resp.StatusCode,
			Status:     strconv.Itoa(resp.StatusCode) + " " + http.StatusText(resp.StatusCode),
			Header:     h,
			Body:       http.NoBody,
		})
		return nil, errUsageRedirect
	}
	if resp.Body != nil {
		resp.Body = &usageResponseBody{ctx: req.Context(), ReadCloser: resp.Body, remaining: usageMaxResponseBytes}
	}
	t.first = resp
	return resp, nil
}

type usageResponseBody struct {
	io.ReadCloser
	ctx       context.Context
	remaining int
	stalls    int
}

func (b *usageResponseBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	// Read at most one extra byte. A Reader can return data and EOF together.
	n, err := b.ReadCloser.Read(p[:min(len(p), b.remaining+1)])
	if n > b.remaining {
		n, b.remaining = b.remaining, 0
		return n, errors.New("usage response exceeds size limit")
	}
	b.remaining -= n
	if n > 0 {
		b.stalls = 0
	} else if err == nil {
		b.stalls++
		if b.stalls >= 100 {
			return 0, io.ErrNoProgress
		}
	}
	return n, err
}

func usageParsePage(ctx context.Context, data []byte) (*UsagePage, error) {
	// Validate each record during the duplicate-key walk. Never build a
	// second slice of all records or decode their amounts into float64.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := usageParseValue(ctx, dec, 0, usageEnvelope); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("usage response has trailing or malformed JSON")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, errors.New("invalid usage JSON object")
	}
	page := UsagePage(envelope)
	return &page, nil
}

type usageKind int

const (
	usageAny usageKind = iota
	usageEnvelope
	usageObject
	usageRows
)

func usageParseValue(ctx context.Context, dec *json.Decoder, depth int, want usageKind) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tok, err := dec.Token()
	if err != nil {
		return errors.New("invalid usage JSON")
	}
	delim, container := tok.(json.Delim)
	if (want == usageEnvelope || want == usageObject) && delim != '{' || want == usageRows && delim != '[' {
		return errors.New("invalid usage collection shape")
	}
	if !container {
		return nil
	}
	if depth >= 128 {
		return errors.New("usage response nesting exceeds limit")
	}
	switch delim {
	case '{':
		seen := make(map[string]bool)
		for dec.More() {
			token, err := dec.Token()
			key, ok := token.(string)
			if err != nil || !ok {
				return errors.New("invalid usage JSON key")
			}
			if seen[key] {
				return errors.New("usage response contains duplicate object keys")
			}
			seen[key] = true
			child := usageAny
			if want == usageEnvelope {
				switch key {
				case "meta":
					child = usageObject
				case "objects":
					child = usageRows
				}
			}
			if err := usageParseValue(ctx, dec, depth+1, child); err != nil {
				return err
			}
		}
		if want == usageEnvelope && (!seen["meta"] || !seen["objects"]) {
			return errors.New("incomplete usage collection")
		}
	case '[':
		child := usageAny
		if want == usageRows {
			child = usageObject
		}
		for dec.More() {
			if err := usageParseValue(ctx, dec, depth+1, child); err != nil {
				return err
			}
		}
	default:
		return errors.New("invalid usage JSON structure")
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("invalid usage JSON")
	}
	return nil
}
