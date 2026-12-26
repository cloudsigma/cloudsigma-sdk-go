package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"
)

const notificationPreferencesMaxResponseBytes int64 = 8 << 20

var (
	errNotificationPreferencesRedirect         = errors.New("notification preferences update redirect refused; outcome unknown")
	errNotificationPreferencesResponseTooLarge = errors.New("notification preferences response exceeds size limit")
)

type notificationPreferencesBoundedTransport struct{ next http.RoundTripper }

func (t notificationPreferencesBoundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	if resp != nil && resp.Body != nil {
		resp.Body = &notificationPreferencesLimitedBody{ReadCloser: resp.Body, remaining: notificationPreferencesMaxResponseBytes}
	}
	return resp, nil
}

type notificationPreferencesLimitedBody struct {
	io.ReadCloser
	remaining  int64
	emptyReads int
	tooLarge   bool
}

func (b *notificationPreferencesLimitedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.tooLarge {
		return 0, errNotificationPreferencesResponseTooLarge
	}
	// Read at most one byte beyond the cap, so overflow is detected without
	// allowing Client.do or the shared error decoder to buffer an unbounded body.
	if b.remaining < 0 {
		b.tooLarge = true
		return 0, errNotificationPreferencesResponseTooLarge
	}
	max := b.remaining + 1
	if int64(len(p)) > max {
		p = p[:max]
	}
	n, err := b.ReadCloser.Read(p)
	if n > int(b.remaining) {
		b.tooLarge = true
		return 0, errNotificationPreferencesResponseTooLarge
	}
	b.remaining -= int64(n)
	if n == 0 && err == nil {
		b.emptyReads++
		if b.emptyReads >= 100 {
			return 0, io.ErrNoProgress
		}
	} else if n > 0 {
		b.emptyReads = 0
	}
	return n, err
}

// NotificationPreferencesUpdateRequest is an explicitly discriminated raw JSON
// request for PUT /notification_preferences/. Construct it with
// SingleNotificationPreference or MultipleNotificationPreferences; only one
// shape can be selected. Raw object bytes are retained so unknown members,
// large numeric lexemes, nulls, and explicit false values are not projected
// through Go float or zero-value fields. The SDK does not infer server-side
// merge, validation, or delivery semantics.
type NotificationPreferencesUpdateRequest struct {
	kind byte
	raw  json.RawMessage
}

// SingleNotificationPreference constructs a request containing exactly one
// JSON object. The input is copied and validated as one complete JSON object.
func SingleNotificationPreference(raw json.RawMessage) (NotificationPreferencesUpdateRequest, error) {
	return newNotificationPreferencesUpdateRequest(raw, '{', "object")
}

// MultipleNotificationPreferences constructs a request containing a JSON array
// of preference objects. The input is copied and validated as one complete JSON
// array; individual objects are retained raw and not semantically validated.
func MultipleNotificationPreferences(raw json.RawMessage) (NotificationPreferencesUpdateRequest, error) {
	return newNotificationPreferencesUpdateRequest(raw, '[', "array")
}

func newNotificationPreferencesUpdateRequest(raw json.RawMessage, shape byte, name string) (NotificationPreferencesUpdateRequest, error) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || b[0] != shape || !utf8.Valid(b) || !json.Valid(b) {
		return NotificationPreferencesUpdateRequest{}, fmt.Errorf("notification preferences request must be a valid JSON %s", name)
	}
	if err := rejectNotificationPreferenceDuplicateKeys(b); err != nil {
		return NotificationPreferencesUpdateRequest{}, fmt.Errorf("invalid notification preferences request JSON")
	}
	if shape == '[' {
		var objects []json.RawMessage
		if err := json.Unmarshal(b, &objects); err != nil || objects == nil || len(objects) == 0 {
			return NotificationPreferencesUpdateRequest{}, fmt.Errorf("notification preferences request must be a JSON array")
		}
		for _, object := range objects {
			if len(bytes.TrimSpace(object)) == 0 || bytes.TrimSpace(object)[0] != '{' {
				return NotificationPreferencesUpdateRequest{}, fmt.Errorf("notification preferences array entries must be objects")
			}
		}
	}
	return NotificationPreferencesUpdateRequest{kind: shape, raw: append(json.RawMessage(nil), b...)}, nil
}

// MarshalJSON emits the selected object or array unchanged. A zero-value or
// invalid request is rejected rather than silently choosing a payload shape.
func (r NotificationPreferencesUpdateRequest) MarshalJSON() ([]byte, error) {
	if (r.kind != '{' && r.kind != '[') || len(r.raw) == 0 || r.raw[0] != r.kind || !json.Valid(r.raw) {
		return nil, fmt.Errorf("invalid notification preferences update request")
	}
	return append([]byte(nil), r.raw...), nil
}

// UpdateRaw sends one PUT /notification_preferences/ request and returns the
// complete raw collection envelope. The documented success status is
// inconsistent (200 in prose, 202 in examples); both are retained as normal
// Client.Do successes, along with any other 2xx status. This is only an API
// acknowledgement: no delivery/account change is asserted. No retry, polling,
// pagination, or follow-up request is made. Existing Client.Do decoding,
// typed legacy errors, request ID, and response closure rules apply.
// Docs: https://docs.cloudsigma.com/en/latest/notification_preferences.html
func (s *NotificationPreferencesService) UpdateRaw(ctx context.Context, input NotificationPreferencesUpdateRequest) (*NotificationPreferences, *Response, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("notification preferences update requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if _, err := input.MarshalJSON(); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodPut, "notification_preferences/", input)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	httpClient := s.client.guardedHTTPClient()
	httpClient.Transport = resourceActionTransport{next: notificationPreferencesBoundedTransport{next: httpClient.Transport}, refusal: errNotificationPreferencesRedirect}
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return errNotificationPreferencesRedirect }
	var body bytes.Buffer
	resp, err := s.client.do(ctx, req, &body, httpClient)
	if err != nil {
		if errors.Is(err, errNotificationPreferencesRedirect) {
			return nil, nil, errNotificationPreferencesRedirect
		}
		return nil, resp, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !json.Valid(body.Bytes()) {
		return nil, nil, fmt.Errorf("notification_preferences response must be one complete JSON value")
	}
	if err := rejectNotificationPreferenceDuplicateKeys(body.Bytes()); err != nil {
		return nil, nil, err
	}
	value, err := parseNotificationPreferencesEnvelope(body.Bytes())
	if err != nil {
		return nil, nil, err
	}
	if objects, ok := (*value)["objects"]; ok {
		trimmed := bytes.TrimSpace(objects)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, nil, fmt.Errorf("notification_preferences objects must be an array")
		}
		var members []json.RawMessage
		if err := json.Unmarshal(trimmed, &members); err != nil {
			return nil, nil, fmt.Errorf("notification_preferences objects must be an array")
		}
		for _, member := range members {
			m := bytes.TrimSpace(member)
			if len(m) == 0 || m[0] != '{' {
				return nil, nil, fmt.Errorf("notification_preferences objects entries must be objects")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return value, resp, nil
}

// rejectNotificationPreferenceDuplicateKeys rejects ambiguous JSON object keys
// at every nesting level while leaving accepted raw field bytes untouched.
func rejectNotificationPreferenceDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	depth := 0
	var parse func() error
	parse = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			depth++
			if depth > 128 {
				return fmt.Errorf("JSON nesting too deep")
			}
			seen := make(map[string]struct{})
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return fmt.Errorf("invalid JSON object key")
				}
				if _, exists := seen[key]; exists {
					return fmt.Errorf("duplicate JSON object key")
				}
				seen[key] = struct{}{}
				if err := parse(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			depth--
			return err
		case '[':
			depth++
			if depth > 128 {
				return fmt.Errorf("JSON nesting too deep")
			}
			for dec.More() {
				if err := parse(); err != nil {
					return err
				}
			}
			_, err := dec.Token()
			depth--
			return err
		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}
	}
	if err := parse(); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

func parseNotificationPreferencesEnvelope(data []byte) (*NotificationPreferences, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, fmt.Errorf("notification_preferences response must be an object")
	}
	var fields map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("notification_preferences response must be an object")
	}
	value := NotificationPreferences(fields)
	return &value, nil
}
