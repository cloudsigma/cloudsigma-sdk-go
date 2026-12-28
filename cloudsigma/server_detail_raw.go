package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

// The raw detail reader never retains a provider body or request in an error.
var (
	// ErrServerRawInvalid indicates a bad identifier or request setup failure.
	ErrServerRawInvalid = errors.New("invalid server detail request")
	// ErrServerRawResponse indicates a rejected HTTP status or invalid response.
	ErrServerRawResponse = errors.New("invalid server detail response")
	// ErrServerRawRedirect marks a redirect refused before processing Location.
	ErrServerRawRedirect = errors.New("server detail redirect refused")
	// ErrServerRawTransport represents a sanitized transport error.
	ErrServerRawTransport = errors.New("server detail transport failed")
)

// ServerRaw preserves a server detail response without exposing it through
// ordinary formatting or JSON marshaling. Treat Bytes as sensitive; it may
// contain credentials and identifiers. Do not log it.
type ServerRaw struct{ payload *serverRawPayload }

// Keep the bytes behind an accessor one pointer below the public wrapper.
// fmt may bypass Format for bad verbs on nested values, so its fallback must
// never be able to walk the response bytes.
type serverRawPayload struct{ copyBytes func() []byte }

// Bytes returns an independent copy of the preserved response. Nil receivers
// return nil. The returned bytes may contain sensitive values.
func (v *ServerRaw) Bytes() []byte {
	if v == nil || v.payload == nil {
		return nil
	}
	return v.payload.copyBytes()
}

func (ServerRaw) String() string   { return "ServerRaw[redacted]" }
func (ServerRaw) GoString() string { return "ServerRaw[redacted]" }

// Format prevents other verbs from falling back to the private byte slice.
func (ServerRaw) Format(s fmt.State, _ rune) {
	_, _ = fmt.Fprint(s, "ServerRaw[redacted]")
}

// MarshalJSON deliberately emits a fixed redaction, not a server definition.
func (ServerRaw) MarshalJSON() ([]byte, error) { return []byte(`"ServerRaw[redacted]"`), nil }

// GetRaw retrieves one server detail object without projecting it onto Server.
// It preserves exact JSON bytes after strict response validation. This is a
// read-only SDK representation, not schema validation or Server compatibility.
// A successful call requires HTTP 200 and a matching uuid. It does not follow
// redirects or submit retries. See docs/server-detail-raw.md for the bounds.
// https://docs.cloudsigma.com/en/latest/servers.html#server-runtime-and-server-details
func (s *ServersService) GetRaw(ctx context.Context, id string) (*ServerRaw, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrEmptyArgument
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || s.client == nil {
		return nil, nil, ErrServerRawInvalid
	}
	if id == "" {
		return nil, nil, ErrEmptyArgument
	}
	if len(id) > 128 || validateServerDefinitionID(id) != nil {
		return nil, nil, ErrServerRawInvalid
	}
	switch strings.ToLower(id) {
	case "detail", "availability_groups", "schema", "upload", "action":
		return nil, nil, ErrServerRawInvalid
	}
	req, err := s.client.NewRequest(http.MethodGet, "servers/"+id+"/", nil)
	if err != nil {
		return nil, nil, serverRawFailure(ctx, err, ErrServerRawInvalid)
	}
	// NewRequest encodes nil as an empty buffer; make this GET genuinely bodyless.
	if req.Body != nil && req.Body != http.NoBody {
		_ = req.Body.Close()
		return nil, nil, ErrServerRawInvalid
	}
	req.Body = nil
	req.GetBody = nil
	req.ContentLength = 0
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := s.client.drivePlacementDo(ctx, req, http.StatusOK, ErrServerRawRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrServerRawRedirect) {
			return nil, nil, ErrServerRawRedirect
		}
		if resp != nil {
			return nil, resp, ErrServerRawResponse
		}
		if errors.Is(err, ErrDrivePlacementResponse) {
			return nil, nil, ErrServerRawResponse
		}
		return nil, nil, serverRawFailure(ctx, err, ErrServerRawTransport)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	valid := validServerRaw(data, id)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !valid {
		return nil, nil, ErrServerRawResponse
	}
	// The bounded reader owns data. Only Bytes may expose an independent copy.
	return &ServerRaw{payload: &serverRawPayload{copyBytes: func() []byte {
		return bytes.Clone(data)
	}}}, resp, nil
}

// Do not retain potentially sensitive error strings or wrapping chains.
func serverRawFailure(ctx context.Context, err, fallback error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return serverRawTimeout{}
	}
	return fallback
}

type serverRawTimeout struct{}

func (serverRawTimeout) Error() string   { return "server detail request timed out" }
func (serverRawTimeout) Timeout() bool   { return true }
func (serverRawTimeout) Temporary() bool { return false }

func validServerRaw(data []byte, id string) bool {
	if len(data) == 0 || len(data) > driveAvoidMaxResponse || !utf8.Valid(data) ||
		!driveSummaryPageValidJSONSurrogates(data) || placementJSONStrict(data) != nil {
		return false
	}
	// Inspect only the top-level identity and reserved envelope keys. A typed
	// decoder alone would also match differently cased versions of "uuid".
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	matched := false
	var skip json.RawMessage
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		switch key {
		case "uuid":
			var got string
			if err := dec.Decode(&got); err != nil || got != id {
				return false
			}
			matched = true
		case "objects", "action":
			return false
		default:
			if err := dec.Decode(&skip); err != nil {
				return false
			}
		}
	}
	// The preceding strict pass verified balanced delimiters and EOF.
	return matched
}
