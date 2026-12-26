package cloudsigma_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type notificationPreferencesSafetyBody struct {
	r      io.Reader
	closed *int32
}

func (b *notificationPreferencesSafetyBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *notificationPreferencesSafetyBody) Close() error               { atomic.AddInt32(b.closed, 1); return nil }

type notificationPreferencesSafetyWire struct {
	status      int
	body        io.ReadCloser
	headers     http.Header
	calls       int
	method      string
	requestBody []byte
}

func (w *notificationPreferencesSafetyWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	w.method = r.Method
	w.requestBody, _ = io.ReadAll(r.Body)
	return &http.Response{StatusCode: w.status, Header: w.headers, Body: w.body, Request: r}, nil
}
func notificationPreferencesSafetyInput(t *testing.T) sdk.NotificationPreferencesUpdateRequest {
	t.Helper()
	v, e := sdk.SingleNotificationPreference(json.RawMessage(`{"value":false,"unknown":null}`))
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func notificationPreferencesSafetyClient(w *notificationPreferencesSafetyWire, hc *http.Client) *sdk.Client {
	if hc == nil {
		hc = &http.Client{Transport: w}
	}
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://safe.invalid/api/2.0/"), sdk.WithHTTPClient(hc))
}

func TestNotificationPreferencesUpdateRequestAndResponseSelectors(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		make      func(json.RawMessage) (sdk.NotificationPreferencesUpdateRequest, error)
	}{
		{"single", `{"contact":"c","medium":"m","type":"t","value":false,"unknown":null}`, sdk.SingleNotificationPreference},
		{"multiple", `[{"contact":"c1","medium":"m1","type":"t1","value":false},{"contact":"c2","medium":"m2","type":"t2","value":true}]`, sdk.MultipleNotificationPreferences},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, e := tc.make(json.RawMessage(tc.raw))
			if e != nil {
				t.Fatal(e)
			}
			closed := int32(0)
			w := &notificationPreferencesSafetyWire{status: 200, body: &notificationPreferencesSafetyBody{r: strings.NewReader(`{"objects":[{"contact":"c","medium":"m","type":"t","value":false}],"unknown":1}`), closed: &closed}}
			got, resp, e := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(context.Background(), input)
			if e != nil || got == nil || resp == nil || w.calls != 1 || w.method != "PUT" || atomic.LoadInt32(&closed) != 1 {
				t.Fatalf("result=%v response=%v err=%v calls=%d close=%d", got, resp, e, w.calls, closed)
			}
			if string((*got)["objects"]) != `[{"contact":"c","medium":"m","type":"t","value":false}]` {
				t.Fatalf("objects raw lost: %s", (*got)["objects"])
			}
			if string((*got)["unknown"]) != "1" {
				t.Fatalf("unknown selector lost")
			}
			for _, selector := range []string{"contact", "medium", "type", "value"} {
				if !strings.Contains(string((*got)["objects"]), `"`+selector+`"`) {
					t.Fatalf("response selector %s missing", selector)
				}
			}
			var sent []map[string]json.RawMessage
			if tc.name == "single" {
				var object map[string]json.RawMessage
				if err := json.Unmarshal(w.requestBody, &object); err != nil {
					t.Fatal(err)
				}
				sent = []map[string]json.RawMessage{object}
			} else if err := json.Unmarshal(w.requestBody, &sent); err != nil {
				t.Fatal(err)
			}
			if len(sent) == 0 {
				t.Fatal("wire request contains no preference objects")
			}
			for _, object := range sent {
				for _, selector := range []string{"contact", "medium", "type", "value"} {
					if _, ok := object[selector]; !ok {
						t.Errorf("wire request omitted %s selector", selector)
					}
				}
				if string(object["value"]) != "false" && string(object["value"]) != "true" {
					t.Errorf("wire request value not boolean: %s", object["value"])
				}
			}
		})
	}
}

func TestNotificationPreferencesUpdateBoundedReadsAndExactNumbers(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		tooLarge   bool
	}{{"exact-one-e400", `{"n":1e400}`, false}, {"cap-plus-one", strings.Repeat(" ", 8<<20) + "{}", true}} {
		t.Run(tc.name, func(t *testing.T) {
			closed := int32(0)
			w := &notificationPreferencesSafetyWire{status: 200, body: &notificationPreferencesSafetyBody{r: strings.NewReader(tc.body), closed: &closed}}
			got, resp, e := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(context.Background(), notificationPreferencesSafetyInput(t))
			if tc.tooLarge {
				if got != nil || resp != nil || e == nil || !strings.Contains(e.Error(), "size limit") {
					t.Fatalf("expected bounded rejection, got %v %v %v", got, resp, e)
				}
			} else if e != nil || got == nil || string((*got)["n"]) != "1e400" {
				t.Fatalf("raw number lost: %v %v", got, e)
			}
			if atomic.LoadInt32(&closed) != 1 {
				t.Fatalf("body close=%d", closed)
			}
		})
	}
}

type notificationPreferencesSafetyEmptyReader struct{ n int }

func (r *notificationPreferencesSafetyEmptyReader) Read([]byte) (int, error) {
	r.n++
	if r.n > 1000 {
		return 0, io.EOF
	}
	return 0, nil
}
func TestNotificationPreferencesUpdateNoProgressBound(t *testing.T) {
	closed := int32(0)
	source := &notificationPreferencesSafetyEmptyReader{}
	w := &notificationPreferencesSafetyWire{status: 200, body: &notificationPreferencesSafetyBody{r: source, closed: &closed}}
	got, resp, e := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(context.Background(), notificationPreferencesSafetyInput(t))
	if got != nil || resp != nil || !errors.Is(e, io.ErrNoProgress) || source.n != 100 || atomic.LoadInt32(&closed) != 1 {
		t.Fatalf("got=%v resp=%v err=%v reads=%d closed=%d", got, resp, e, source.n, closed)
	}
}

func TestNotificationPreferencesUpdateRefusesAllRedirectsAndCookies(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			closed := int32(0)
			w := &notificationPreferencesSafetyWire{status: code, headers: http.Header{"Location": []string{"https://safe.invalid/secret"}, "Set-Cookie": []string{"root=bad; Path=/"}}, body: &notificationPreferencesSafetyBody{r: strings.NewReader("{}"), closed: &closed}}
			jar, _ := cookiejar.New(nil)
			hc := &http.Client{Transport: w, Jar: jar}
			got, resp, e := notificationPreferencesSafetyClient(w, hc).NotificationPreferences.UpdateRaw(context.Background(), notificationPreferencesSafetyInput(t))
			if got != nil || resp != nil || e == nil || w.calls != 1 || atomic.LoadInt32(&closed) != 1 || len(jar.Cookies(mustNotificationPreferencesSafetyURL(t, "https://safe.invalid/"))) != 0 {
				t.Fatalf("result=%v response=%v err=%v calls=%d closes=%d cookies=%v", got, resp, e, w.calls, closed, jar.Cookies(mustNotificationPreferencesSafetyURL(t, "https://safe.invalid/")))
			}
		})
	}
}
func mustNotificationPreferencesSafetyURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, e := url.Parse(s)
	if e != nil {
		t.Fatal(e)
	}
	return u
}

func TestNotificationPreferencesUpdateNilAndCancelledContext(t *testing.T) {
	w := &notificationPreferencesSafetyWire{status: 200, body: io.NopCloser(strings.NewReader(`{}`))}
	var nilContext context.Context
	got, resp, e := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(nilContext, notificationPreferencesSafetyInput(t))
	if got != nil || resp != nil || e == nil || w.calls != 0 {
		t.Fatalf("nil context result %v %v %v calls=%d", got, resp, e, w.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, resp, e = notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(ctx, notificationPreferencesSafetyInput(t))
	if got != nil || resp != nil || !errors.Is(e, context.Canceled) || w.calls != 0 {
		t.Fatalf("cancel result %v %v %v calls=%d", got, resp, e, w.calls)
	}
}

func TestNotificationPreferencesUpdateMalformedObjects(t *testing.T) {
	for _, body := range []string{`{"objects":null}`, `{"objects":{}}`, `{"objects":[null]}`, `{"objects":[1]}`, `{"objects":[{}]} {"x":1}`} {
		closed := int32(0)
		w := &notificationPreferencesSafetyWire{status: 200, body: &notificationPreferencesSafetyBody{r: strings.NewReader(body), closed: &closed}}
		got, resp, e := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(context.Background(), notificationPreferencesSafetyInput(t))
		if got != nil || resp != nil || e == nil || atomic.LoadInt32(&closed) != 1 {
			t.Errorf("accepted malformed %q: %v %v", body, e, resp)
		}
	}
}

func TestNotificationPreferencesUpdateConstructorAndMissingNull(t *testing.T) {
	for _, raw := range []string{`{"x":1,"x":2}`, `{"x":1,"\u0078":2}`, `{"n":{"x":1,"x":2}}`, `[]`} {
		if _, err := sdk.SingleNotificationPreference(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid/ambiguous input %s", raw)
		}
	}
	if _, err := sdk.MultipleNotificationPreferences(json.RawMessage(`[]`)); err == nil {
		t.Fatal("accepted empty batch")
	}
	closed := int32(0)
	w := &notificationPreferencesSafetyWire{status: 200, body: &notificationPreferencesSafetyBody{r: strings.NewReader(`{"missing":{"value":false},"present":null}`), closed: &closed}}
	got, _, err := notificationPreferencesSafetyClient(w, nil).NotificationPreferences.UpdateRaw(context.Background(), notificationPreferencesSafetyInput(t))
	if err != nil || string((*got)["missing"]) != `{"value":false}` || string((*got)["present"]) != `null` {
		t.Fatalf("missing/null ownership: got=%v err=%v", got, err)
	}
}
