package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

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
	if len(b) == 0 || b[0] != shape || !json.Valid(b) {
		return NotificationPreferencesUpdateRequest{}, fmt.Errorf("notification preferences request must be a valid JSON %s", name)
	}
	if shape == '[' {
		var objects []json.RawMessage
		if err := json.Unmarshal(b, &objects); err != nil || objects == nil {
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
	var body bytes.Buffer
	resp, err := s.client.Do(ctx, req, &body)
	if err != nil {
		return nil, resp, err
	}
	if !json.Valid(body.Bytes()) {
		return nil, nil, fmt.Errorf("notification_preferences response must be one complete JSON value")
	}
	if err := rejectNotificationPreferenceDuplicateKeys(body.Bytes()); err != nil {
		return nil, nil, err
	}
	value := new(NotificationPreferences)
	if err := json.Unmarshal(body.Bytes(), value); err != nil {
		return nil, nil, err
	}
	return value, resp, nil
}

// rejectNotificationPreferenceDuplicateKeys rejects ambiguous JSON object keys
// at every nesting level while leaving accepted raw field bytes untouched.
func rejectNotificationPreferenceDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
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
			return err
		case '[':
			for dec.More() {
				if err := parse(); err != nil {
					return err
				}
			}
			_, err := dec.Token()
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
