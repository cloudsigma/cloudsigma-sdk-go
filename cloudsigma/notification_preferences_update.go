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

const notificationPreferencesMaxResponseBytes = 8 << 20

var (
	errNotificationPreferencesRedirect         = errors.New("notification preferences update redirect refused; outcome unknown")
	errNotificationPreferencesResponseTooLarge = errors.New("notification preferences response exceeds size limit")
)

type notificationPreferencesBoundedTransport struct{ next http.RoundTripper }

func (t notificationPreferencesBoundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// The resource-action guard owns redirects and any orphaned responses.
	resp, err := t.next.RoundTrip(req)
	if err != nil || resp == nil {
		return nil, err
	}
	if resp.Body != nil {
		resp.Body = &notificationPreferencesLimitedBody{
			ReadCloser: resp.Body, ctx: req.Context(), remaining: notificationPreferencesMaxResponseBytes,
		}
	}
	return resp, nil
}

type notificationPreferencesLimitedBody struct {
	io.ReadCloser
	ctx        context.Context
	remaining  int
	emptyReads int
	tooLarge   bool
}

func (b *notificationPreferencesLimitedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if b.tooLarge {
		return 0, errNotificationPreferencesResponseTooLarge
	}
	// Never pass the detection byte through to the shared error capture.
	// The underlying Reader may return the last bytes and EOF together.
	n, err := b.ReadCloser.Read(p[:min(len(p), b.remaining+1)])
	if n > b.remaining {
		b.tooLarge = true
		return b.remaining, errNotificationPreferencesResponseTooLarge
	}
	b.remaining -= n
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

// MultipleNotificationPreferences copies a nonempty JSON array of preference
// objects. It validates the shape, not provider-specific preference semantics.
func MultipleNotificationPreferences(raw json.RawMessage) (NotificationPreferencesUpdateRequest, error) {
	return newNotificationPreferencesUpdateRequest(raw, '[', "array")
}

func newNotificationPreferencesUpdateRequest(raw json.RawMessage, shape byte, name string) (NotificationPreferencesUpdateRequest, error) {
	b := bytes.Trim(raw, " \t\r\n")
	if len(b) == 0 || b[0] != shape || !utf8.Valid(b) || !json.Valid(b) {
		return NotificationPreferencesUpdateRequest{}, fmt.Errorf("notification preferences request must be a valid JSON %s", name)
	}
	if err := validatePreferenceJSON(context.Background(), b, shape); err != nil {
		return NotificationPreferencesUpdateRequest{}, err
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

// Preserve transport and read causes for errors.Is without formatting
// a URL, the request body or a provider diagnostic in this operation's error.
type preferenceWriteError struct{ cause error }

func (e *preferenceWriteError) Error() string {
	return "notification preferences update failed; outcome unknown"
}
func (e *preferenceWriteError) Unwrap() error { return e.cause }

// UpdateRaw sends one PUT /notification_preferences/ request and returns the
// complete raw collection envelope. The documented success status is
// inconsistent (200 in prose, 202 in examples); both are retained as normal
// Client.Do successes, along with any other 2xx status. This is only an API
// acknowledgement: no delivery/account change is asserted. The SDK does not
// retry, poll, paginate or follow redirects. Responses are limited to 8 MiB.
// After a send, an error can mean an unknown outcome: reconcile before retrying.
// The shared HTTP error policy and response closure rules still apply.
// Docs: https://docs.cloudsigma.com/en/latest/notification_preferences.html
func (s *NotificationPreferencesService) UpdateRaw(ctx context.Context, input NotificationPreferencesUpdateRequest) (*NotificationPreferences, *Response, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("notification preferences update requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodPut, "notification_preferences/", input)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	// Never offer the transport a way to reconstruct this write. Refuse
	// redirects before net/http can parse Location or apply Set-Cookie.
	req.GetBody = nil
	httpClient := s.client.guardedHTTPClient()
	guard := resourceActionTransport{next: httpClient.Transport, refusal: errNotificationPreferencesRedirect}
	httpClient.Transport = notificationPreferencesBoundedTransport{next: guard}
	var body bytes.Buffer
	resp, err := s.client.do(ctx, req, &body, httpClient)
	if err != nil {
		if errors.Is(err, errNotificationPreferencesRedirect) {
			return nil, nil, errNotificationPreferencesRedirect
		}
		if resp == nil && !errors.Is(err, errNotificationPreferencesResponseTooLarge) {
			return nil, nil, &preferenceWriteError{cause: err}
		}
		return nil, resp, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !utf8.Valid(body.Bytes()) || !json.Valid(body.Bytes()) {
		return nil, nil, fmt.Errorf("notification_preferences response must be one complete JSON value")
	}
	if err := validatePreferenceJSON(ctx, body.Bytes(), 0); err != nil {
		return nil, nil, err
	}
	var value NotificationPreferences
	if err := json.Unmarshal(body.Bytes(), &value); err != nil {
		return nil, nil, errors.New("notification preferences acknowledgement must be an object")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return &value, resp, nil
}

// For syntactically valid JSON, check keys, depth and row shapes in one
// token walk. A zero requestShape means a response envelope. Do not
// allocate an additional slice of all rows or convert numbers to float64.
func validatePreferenceJSON(ctx context.Context, data []byte, requestShape byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	const (
		anyValue = iota
		object
		objectArray
		envelope
	)
	var walk func(int, int) error
	walk = func(depth, want int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := dec.Token()
		if err != nil {
			return errors.New("invalid notification preferences JSON")
		}
		delim, container := token.(json.Delim)
		if (want == object || want == envelope) && delim != '{' || want == objectArray && delim != '[' {
			return errors.New("invalid notification preferences object or array")
		}
		if !container {
			return nil
		}
		if depth >= 128 {
			return errors.New("notification preferences nesting exceeds limit")
		}
		switch delim {
		case '{':
			seen := make(map[string]bool)
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok || seen[key] {
					return errors.New("invalid or duplicate notification preferences key")
				}
				seen[key] = true
				child := anyValue
				if want == envelope && key == "objects" {
					child = objectArray
				}
				if err := walk(depth+1, child); err != nil {
					return err
				}
			}
		case '[':
			if depth == 0 && requestShape == '[' && !dec.More() {
				return errors.New("notification preferences batch must not be empty")
			}
			child := anyValue
			if want == objectArray {
				child = object
			}
			for dec.More() {
				if err := walk(depth+1, child); err != nil {
					return err
				}
			}
		default:
			return errors.New("invalid notification preferences structure")
		}
		if _, err := dec.Token(); err != nil {
			return errors.New("invalid notification preferences JSON")
		}
		return nil
	}
	want := envelope
	switch requestShape {
	case '{':
		want = object
	case '[':
		want = objectArray
	}
	return walk(0, want)
}
