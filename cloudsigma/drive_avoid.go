package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const driveAvoidMaxEntries = 256
const driveAvoidMaxIDBytes = 128
const driveAvoidMaxResponse = 8 << 20

// ErrDrivePlacementInvalid identifies a locally rejected placement hint/request.
var ErrDrivePlacementInvalid = errors.New("invalid drive placement hint or request")

// ErrDrivePlacementResponse identifies a malformed or unsafe acknowledgement.
var ErrDrivePlacementResponse = errors.New("invalid drive placement acknowledgement")

// CreateWithAvoid creates drives with ordered, best-effort storage-host hints.
// A 201 acknowledges returned objects only, not placement. Redirects and retries
// are refused; after dispatch an error can leave the outcome unknown.
func (s *DrivesService) CreateWithAvoid(ctx context.Context, payload *DriveCreateRequest, avoid []string) ([]Drive, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if payload == nil {
		return nil, nil, ErrEmptyPayloadNotAllowed
	}
	if len(payload.Drives) == 0 || len(payload.Drives) > driveAvoidMaxEntries {
		return nil, nil, ErrDrivePlacementInvalid
	}
	suffix, err := driveAvoidSuffix(avoid)
	if err != nil {
		return nil, nil, err
	}
	path := "drives/"
	if suffix != "" {
		path += "?" + suffix
	}
	return s.client.submitDrivePlacement(ctx, path, payload, len(payload.Drives), http.StatusCreated, ErrDriveCreateRedirect)
}

// CloneWithAvoid clones one drive with ordered, best-effort storage-host hints.
// A 202 acknowledges one returned object, not completion or placement. Redirects
// and retries are refused; after dispatch an error can leave the outcome unknown.
func (s *DrivesService) CloneWithAvoid(ctx context.Context, id string, options *DriveCloneOptions, avoid []string) (*Drive, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := validateDrivePlacementID(id); err != nil {
		return nil, nil, err
	}
	suffix, err := driveAvoidSuffix(avoid)
	if err != nil {
		return nil, nil, err
	}
	path := "drives/" + id + "/action/?do=clone"
	if suffix != "" {
		path += "&" + suffix
	}
	var body interface{}
	if options != nil {
		b := &driveCloneBody{Drive: options.Definition, AllowMultimount: options.AllowMultimount}
		if b.AllowMultimount == nil && options.Definition != nil && options.Definition.AllowMultimount {
			v := true
			b.AllowMultimount = &v
		}
		body = b
	}
	drives, resp, err := s.client.submitDrivePlacement(ctx, path, body, 1, http.StatusAccepted, ErrDriveCloneOptionsRedirect)
	if err != nil {
		return nil, resp, err
	}
	return &drives[0], resp, nil
}

// Snapshot the expected cardinality before any credentials or transport callbacks.
func (c *Client) submitDrivePlacement(ctx context.Context, path string, body any, count, status int, refusal error) ([]Drive, *Response, error) {
	req, err := c.NewRequest(http.MethodPost, path, body)
	if err != nil {
		return nil, nil, placementFailure(ctx, err, errors.New("drive placement request preparation failed"))
	}
	req.GetBody = nil
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := c.drivePlacementDo(ctx, req, status, refusal)
	if err != nil {
		return nil, resp, err
	}
	drives, err := decodePlacementDrives(data, count)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, ErrDrivePlacementResponse
	}
	return drives, resp, nil
}

func validateDrivePlacementID(id string) error {
	if len(id) == 0 || len(id) > driveAvoidMaxIDBytes || validateServerDefinitionID(id) != nil {
		return ErrDrivePlacementInvalid
	}
	switch strings.ToLower(id) {
	case "detail", "schema", "availability_groups", "upload":
		return ErrDrivePlacementInvalid
	}
	return nil
}

func driveAvoidSuffix(ids []string) (string, error) {
	if len(ids) > driveAvoidMaxEntries {
		return "", ErrDrivePlacementInvalid
	}
	for _, id := range ids {
		if validateDrivePlacementID(id) != nil {
			return "", ErrDrivePlacementInvalid
		}
	}
	if len(ids) == 0 {
		return "", nil
	}
	q, err := serverAvoidQuery(ids)
	if err != nil {
		return "", ErrDrivePlacementInvalid
	}
	return strings.TrimPrefix(q, "&"), nil
}

type placementTimeout struct{}

func (placementTimeout) Error() string   { return "drive placement request timed out" }
func (placementTimeout) Timeout() bool   { return true }
func (placementTimeout) Temporary() bool { return false }

type drivePlacementTransport struct {
	next    http.RoundTripper
	refusal error
}

func (t drivePlacementTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := t.next.RoundTrip(req)
	if err != nil {
		if raw != nil && raw.Body != nil {
			_ = raw.Body.Close()
		}
		return nil, placementFailure(req.Context(), err, errors.New("drive placement transport failed"))
	}
	if raw != nil && raw.StatusCode >= 300 && raw.StatusCode < 400 {
		if raw.Body != nil {
			_ = raw.Body.Close()
		}
		return nil, t.refusal
	}
	return raw, nil
}

// Keep cancellation and timeout classes without retaining a private transport
// error, request URL, or credentials in an unwrap chain.
func placementFailure(ctx context.Context, cause, fallback error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(cause, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var timeout net.Error
	if errors.As(cause, &timeout) && timeout.Timeout() {
		return placementTimeout{}
	}
	return fallback
}

// drivePlacementDo is deliberately isolated from generic decoding/error details.
func (c *Client) drivePlacementDo(ctx context.Context, req *http.Request, want int, refusal error) (response *Response, data []byte, err error) {
	if err := c.validateDestination(req); err != nil {
		return nil, nil, ErrDrivePlacementInvalid
	}
	hc := c.guardedHTTPClient()
	hc.Transport = drivePlacementTransport{next: hc.Transport, refusal: refusal}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return refusal }
	hc.Jar = nil
	raw, err := hc.Do(req.WithContext(ctx))
	if err != nil {
		if errors.Is(err, refusal) && ctx.Err() == nil {
			return nil, nil, refusal
		}
		return nil, nil, placementFailure(ctx, err, errors.New("drive placement request failed"))
	}
	if raw == nil {
		return nil, nil, ErrDrivePlacementResponse
	}
	// Route all normal responses through one close, including rejected statuses
	// and malformed headers. Never return an acknowledgement after cancellation.
	defer func() {
		if raw.Body != nil {
			if closeErr := raw.Body.Close(); closeErr != nil && err == nil {
				response, data, err = nil, nil, placementFailure(ctx, closeErr, ErrDrivePlacementResponse)
			}
		}
		if ctx.Err() != nil {
			response, data, err = nil, nil, ctx.Err()
		}
	}()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if raw.StatusCode != want {
		return placementResponse(raw), nil, fmt.Errorf("drive placement acknowledgement status %d", raw.StatusCode)
	}
	length, valid := placementFraming(raw)
	if !valid || raw.Body == nil {
		return nil, nil, ErrDrivePlacementResponse
	}
	data, err = placementRead(ctx, raw.Body)
	if err != nil {
		return nil, nil, placementFailure(ctx, err, ErrDrivePlacementResponse)
	}
	if length >= 0 && int64(len(data)) != length {
		return nil, nil, ErrDrivePlacementResponse
	}
	return placementResponse(raw), data, nil
}

// Custom RoundTrippers may return non-canonical map keys. A repeated header
// is not a single trustworthy value even if the spelling or case differs.
func placementHeader(h http.Header, key string) (value string, present, valid bool) {
	for k, values := range h {
		if !strings.EqualFold(k, key) {
			continue
		}
		if present || len(values) != 1 || strings.ContainsAny(values[0], "\r\n\x00") {
			return "", true, false
		}
		value = strings.Trim(values[0], " \t")
		present = true
	}
	return value, present, !present || value != ""
}

func placementResponse(raw *http.Response) *Response {
	safe := &http.Response{StatusCode: raw.StatusCode, Header: make(http.Header)}
	if id, present, valid := placementHeader(raw.Header, headerRequestID); valid && present && len(id) <= 256 {
		if strings.IndexFunc(id, func(r rune) bool { return r < 0x21 || r > 0x7e }) == -1 {
			safe.Header.Set(headerRequestID, id)
		}
	}
	return newResponse(safe)
}

// A length header, the transport's parsed length and the actual bytes must
// agree. Chunked framing is accepted only as parsed transport metadata.
func placementFraming(raw *http.Response) (int64, bool) {
	if raw.Uncompressed || raw.ContentLength < -1 || raw.ContentLength > driveAvoidMaxResponse {
		return 0, false
	}
	if _, _, ok := placementHeader(raw.Header, headerRequestID); !ok {
		return 0, false
	}
	media, present, ok := placementHeader(raw.Header, "Content-Type")
	if !ok || !present {
		return 0, false
	}
	typ, params, err := mime.ParseMediaType(media)
	charset, hasCharset := params["charset"]
	if err != nil || !strings.EqualFold(typ, "application/json") || (hasCharset && !strings.EqualFold(charset, "utf-8")) {
		return 0, false
	}
	if enc, present, ok := placementHeader(raw.Header, "Content-Encoding"); !ok || (present && !strings.EqualFold(enc, "identity")) {
		return 0, false
	}
	if _, present, _ := placementHeader(raw.Header, "Transfer-Encoding"); present {
		return 0, false
	}
	value, declared, ok := placementHeader(raw.Header, "Content-Length")
	if !ok {
		return 0, false
	}
	if len(raw.TransferEncoding) > 0 {
		return -1, len(raw.TransferEncoding) == 1 && strings.EqualFold(raw.TransferEncoding[0], "chunked") && raw.ContentLength == -1 && !declared
	}
	if declared {
		n, err := strconv.ParseUint(value, 10, 63)
		if err != nil || n > driveAvoidMaxResponse || (raw.ContentLength >= 0 && int64(n) != raw.ContentLength) {
			return 0, false
		}
		return int64(n), true
	}
	// Some injected transports leave the zero value with a non-nil body.
	// An explicit Content-Length: 0 above is still enforced.
	if raw.ContentLength == 0 {
		return -1, true
	}
	return raw.ContentLength, true
}

func placementRead(ctx context.Context, r io.Reader) ([]byte, error) {
	buf := make([]byte, 32<<10)
	out := make([]byte, 0, 32<<10)
	empty := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := driveAvoidMaxResponse + 1 - len(out)
		chunk := buf[:min(len(buf), remaining)]
		n, e := r.Read(chunk)
		if n < 0 || n > len(chunk) {
			return nil, ErrDrivePlacementResponse
		}
		if n > 0 {
			empty = 0
			out = append(out, buf[:n]...)
			if len(out) > driveAvoidMaxResponse {
				return nil, ErrDrivePlacementResponse
			}
		} else if e == nil {
			empty++
			if empty >= 100 {
				return nil, ErrDrivePlacementResponse
			}
		}
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
	}
}
func decodePlacementDrives(data []byte, expected int) ([]Drive, error) {
	if !utf8.Valid(data) || len(data) == 0 || len(data) > driveAvoidMaxResponse {
		return nil, ErrDrivePlacementResponse
	}
	if err := placementJSONStrict(data); err != nil {
		return nil, ErrDrivePlacementResponse
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope) != 1 {
		return nil, ErrDrivePlacementResponse
	}
	rawObjects, ok := envelope["objects"]
	if !ok {
		return nil, ErrDrivePlacementResponse
	}
	dec := json.NewDecoder(bytes.NewReader(rawObjects))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') || expected < 1 || expected > driveAvoidMaxEntries {
		return nil, ErrDrivePlacementResponse
	}
	out := make([]Drive, 0, expected)
	seen := make(map[string]bool, expected)
	for dec.More() {
		var b json.RawMessage
		if len(out) >= expected || dec.Decode(&b) != nil {
			return nil, ErrDrivePlacementResponse
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(b, &fields) != nil || len(fields) == 0 {
			return nil, ErrDrivePlacementResponse
		}
		for k := range fields {
			if strings.EqualFold(k, "uuid") && k != "uuid" {
				return nil, ErrDrivePlacementResponse
			}
		}
		rawID, ok := fields["uuid"]
		if !ok {
			return nil, ErrDrivePlacementResponse
		}
		var id string
		if json.Unmarshal(rawID, &id) != nil || validateDrivePlacementID(id) != nil || seen[strings.ToLower(id)] {
			return nil, ErrDrivePlacementResponse
		}
		var d driveResponse
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, ErrDrivePlacementResponse
		}
		seen[strings.ToLower(id)] = true
		out = append(out, Drive(d))
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') || len(out) != expected {
		return nil, ErrDrivePlacementResponse
	}
	return out, nil
}
func placementJSONStrict(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := placementValue(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func placementValue(d *json.Decoder, depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting")
	}
	t, e := d.Token()
	if e != nil {
		return e
	}
	v, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch v {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return e
			}
			s, ok := k.(string)
			if !ok || seen[s] {
				return errors.New("duplicate JSON key")
			}
			seen[s] = true
			if e = placementValue(d, depth+1); e != nil {
				return e
			}
		}
		_, e = d.Token()
		return e
	case '[':
		for d.More() {
			if e = placementValue(d, depth+1); e != nil {
				return e
			}
		}
		_, e = d.Token()
		return e
	default:
		return errors.New("invalid JSON")
	}
}
