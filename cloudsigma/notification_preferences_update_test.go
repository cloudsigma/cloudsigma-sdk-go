package cloudsigma_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type preferencesUpdateBody struct {
	io.Reader
	closed *int32
}

func (b *preferencesUpdateBody) Close() error { atomic.AddInt32(b.closed, 1); return nil }

type preferencesUpdateWire struct {
	t        *testing.T
	mu       sync.Mutex
	calls    int
	closed   int32
	status   int
	response string
	err      error
	want     string
	redirect bool
}

func (w *preferencesUpdateWire) RoundTrip(q *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	if q.Method != http.MethodPut || q.URL.RequestURI() != "/custom/api/2.0/notification_preferences/" {
		w.t.Errorf("route %s %s", q.Method, q.URL)
	}
	if q.Header.Get("Authorization") != "Bearer synthetic" || q.Header.Get("Content-Type") != "application/json" || q.Header.Get("Accept") != "application/json" {
		w.t.Error("required headers missing")
	}
	body, err := io.ReadAll(q.Body)
	if err != nil {
		w.t.Error(err)
	}
	if strings.TrimSpace(string(body)) != w.want {
		w.t.Errorf("body %s, want %s", body, w.want)
	}
	if w.redirect {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://elsewhere.invalid/secret"}, "Set-Cookie": []string{"secret=value"}}, Body: io.NopCloser(strings.NewReader("")), Request: q}, nil
	}
	if w.err != nil {
		return nil, w.err
	}
	return &http.Response{StatusCode: w.status, Header: http.Header{"X-Request-Id": []string{"synthetic-request"}}, Body: &preferencesUpdateBody{strings.NewReader(w.response), &w.closed}, Request: q}, nil
}
func preferencesUpdateClient(w *preferencesUpdateWire) *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
}
func TestNotificationPreferencesUpdateRawPayloads(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		make func(json.RawMessage) (sdk.NotificationPreferencesUpdateRequest, error)
	}{
		{"single", `{"contact":"synthetic-contact","medium":"email","type":"trial_expire","value":false,"future":{"n":90071992547409931234567890},"nullable":null}`, sdk.SingleNotificationPreference},
		{"multiple", `[{"contact":"synthetic-contact","medium":"sms","type":"payment_failed","value":false,"future":123456789012345678901},{"contact":null,"medium":"email","type":"other","value":true}]`, sdk.MultipleNotificationPreferences},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input, err := tc.make(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			w := &preferencesUpdateWire{t: t, status: 202, response: `{"meta":{"n":9007199254740993},"objects":[{"value":false,"nullable":null}],"future":null}`, want: tc.raw}
			got, resp, err := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), input)
			if err != nil || got == nil || resp == nil || resp.StatusCode != 202 || resp.RequestID != "synthetic-request" || w.calls != 1 || atomic.LoadInt32(&w.closed) != 1 {
				t.Fatalf("result %v %v %v calls=%d close=%d", got, resp, err, w.calls, w.closed)
			}
			if string((*got)["objects"]) != `[{"value":false,"nullable":null}]` || string((*got)["future"]) != "null" || string((*got)["meta"]) != `{"n":9007199254740993}` {
				t.Fatal("response raw preservation")
			}
		})
	}
}
func TestNotificationPreferencesUpdateStatusAndMalformedResponses(t *testing.T) {
	for _, status := range []int{200, 202} {
		w := &preferencesUpdateWire{t: t, status: status, response: `{"objects":[]}`, want: `{}`}
		in, _ := sdk.SingleNotificationPreference(json.RawMessage(`{}`))
		got, r, e := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), in)
		if e != nil || got == nil || r == nil || r.StatusCode != status || atomic.LoadInt32(&w.closed) != 1 {
			t.Fatalf("status %d: %v", status, e)
		}
	}
	for _, body := range []string{``, `{`, `[]`, `null`, `{"x":1} {"y":2}`, `{"x":1,"x":2}`} {
		w := &preferencesUpdateWire{t: t, status: 200, response: body, want: `{}`}
		in, _ := sdk.SingleNotificationPreference(json.RawMessage(`{}`))
		got, r, e := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), in)
		if got != nil || r != nil || e == nil || w.calls != 1 || atomic.LoadInt32(&w.closed) != 1 {
			t.Errorf("malformed %q: %v", body, e)
		}
	}
}
func TestNotificationPreferencesUpdateErrorsAndCancellation(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 409, 429, 500} {
		w := &preferencesUpdateWire{t: t, status: code, response: `[{"error_type":"synthetic","error_message":"synthetic refusal","error_point":null}]`, want: `{}`}
		in, _ := sdk.SingleNotificationPreference(json.RawMessage(`{}`))
		got, r, e := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), in)
		var api *sdk.ErrorResponse
		if got != nil || r == nil || r.StatusCode != code || r.RequestID != "synthetic-request" || !errors.As(e, &api) || api.Response != r || len(api.Errors) != 1 || atomic.LoadInt32(&w.closed) != 1 {
			t.Errorf("HTTP%d: %v", code, e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := &preferencesUpdateWire{t: t, status: 200, response: `{}`, want: `{}`}
	in, _ := sdk.SingleNotificationPreference(json.RawMessage(`{}`))
	got, r, e := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(ctx, in)
	if got != nil || r != nil || !errors.Is(e, context.Canceled) || w.calls != 0 {
		t.Errorf("pre-canceled result %v %v %v calls=%d", got, r, e, w.calls)
	}
	ctx, cancel = context.WithCancel(context.Background())
	w = &preferencesUpdateWire{t: t, err: context.Canceled, want: `{}`}
	got, r, e = preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(ctx, in)
	cancel()
	if got != nil || r != nil || !errors.Is(e, context.Canceled) || w.calls != 1 {
		t.Errorf("transport cancellation %v %v %v calls=%d", got, r, e, w.calls)
	}
}
func TestNotificationPreferencesUpdateRequestValidationOwnershipAndConcurrency(t *testing.T) {
	for _, raw := range []string{``, `null`, `[]`, `1`, `{"x":`, `{} {}`} {
		if _, e := sdk.SingleNotificationPreference(json.RawMessage(raw)); e == nil {
			t.Errorf("accepted object %q", raw)
		}
	}
	for _, raw := range []string{``, `null`, `{}`, `[1]`, `[null]`, `[{]`} {
		if _, e := sdk.MultipleNotificationPreferences(json.RawMessage(raw)); e == nil {
			t.Errorf("accepted array %q", raw)
		}
	}
	raw := json.RawMessage(`{"value":false}`)
	in, e := sdk.SingleNotificationPreference(raw)
	if e != nil {
		t.Fatal(e)
	}
	raw[2] = '['
	w := &preferencesUpdateWire{t: t, status: 200, response: `{}`, want: `{"value":false}`}
	client := preferencesUpdateClient(w)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := client.NotificationPreferences.UpdateRaw(context.Background(), in)
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if w.calls != 8 || atomic.LoadInt32(&w.closed) != 8 {
		t.Fatalf("calls %d closes %d", w.calls, w.closed)
	}
	if !reflect.DeepEqual(in, in) {
		t.Fatal("request ownership")
	}
}
func TestNotificationPreferencesUpdateTransportAndRedirect(t *testing.T) {
	sentinel := errors.New("synthetic transport failure")
	w := &preferencesUpdateWire{t: t, err: sentinel, want: `{}`}
	in, _ := sdk.SingleNotificationPreference(json.RawMessage(`{}`))
	got, r, e := preferencesUpdateClient(w).NotificationPreferences.UpdateRaw(context.Background(), in)
	if got != nil || r != nil || !errors.Is(e, sentinel) || w.calls != 1 {
		t.Fatalf("transport %v", e)
	}
	w = &preferencesUpdateWire{t: t, redirect: true, want: `{}`}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Transport: w, Jar: jar}
	client := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"), sdk.WithHTTPClient(hc))
	got, r, e = client.NotificationPreferences.UpdateRaw(context.Background(), in)
	if got != nil || r != nil || e == nil || w.calls != 1 || len(jar.Cookies(mustUpdateURL(t, "https://example.invalid/"))) != 0 {
		t.Fatalf("redirect %v calls=%d", e, w.calls)
	}
}
func mustUpdateURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, e := url.Parse(s)
	if e != nil {
		t.Fatal(e)
	}
	return u
}
