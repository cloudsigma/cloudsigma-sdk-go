package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type placementBoundaryRT func(*http.Request) (*http.Response, error)

func (f placementBoundaryRT) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type placementBoundaryBody struct {
	*strings.Reader
	closed int
	cancel context.CancelFunc
}

func (b *placementBoundaryBody) Close() error {
	b.closed++
	if b.cancel != nil {
		b.cancel()
	}
	return nil
}

const placementAck = `{"objects":[{"uuid":"new-drive"}]}`

func TestDrivePlacementFraming(t *testing.T) {
	for _, tc := range []struct {
		name    string
		header  string
		value   string
		chunked bool
		valid   bool
	}{
		{"known", "Content-Length", strconv.Itoa(len(placementAck)), false, true},
		{"unknown", "", "", false, true},
		{"chunked", "", "", true, true},
		{"contradiction", "content-length", "1", false, false},
		{"signed", "Content-Length", "+13", false, false},
		{"ambiguous", "Content-Length", strconv.Itoa(len(placementAck)), true, false},
		{"unparsed-transfer", "Transfer-Encoding", "chunked", false, false},
		{"mixed-case-encoding", "content-encoding", "gzip", false, false},
		{"duplicate-media", "content-type", "application/json", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &placementBoundaryBody{Reader: strings.NewReader(placementAck)}
			calls := 0
			rt := placementBoundaryRT(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Body != nil {
					defer req.Body.Close()
				}
				resp := &http.Response{StatusCode: 202, ContentLength: -1, Body: body, Header: make(http.Header)}
				resp.Header.Set("Content-Type", "application/json")
				if tc.header != "" {
					resp.Header[tc.header] = []string{tc.value}
				}
				if tc.chunked {
					resp.TransferEncoding = []string{"chunked"}
				}
				return resp, nil
			})
			c := NewClient(new(placementCred), WithHTTPClient(&http.Client{Transport: rt}))
			got, resp, err := c.Drives.CloneWithAvoid(context.Background(), "source", nil, nil)
			if calls != 1 || body.closed != 1 {
				t.Fatal("expected exactly one request and one close")
			}
			if tc.valid {
				if err != nil || got == nil || resp == nil || resp.StatusCode != 202 {
					t.Fatal("valid response framing rejected")
				}
			} else if !errors.Is(err, ErrDrivePlacementResponse) || got != nil || resp != nil {
				t.Fatal("unsafe response framing admitted")
			}
		})
	}
}

type placementCancelProvider struct{ cancel context.CancelFunc }

func (p placementCancelProvider) Retrieve() (Credentials, error) {
	p.cancel()
	return Credentials{}, errors.New("synthetic credential failure")
}

func TestDrivePlacementCancellationPriority(t *testing.T) {
	for _, stage := range []string{"credentials", "rejected-close", "media-close", "success-close", "orphan-deadline"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(WithErrorDetails(context.Background()), 2*time.Second)
			defer cancel()
			body := &placementBoundaryBody{Reader: strings.NewReader(placementAck), cancel: cancel}
			var cred CredentialsProvider = new(placementCred)
			want, expected := 1, context.Canceled
			if stage == "credentials" {
				cred, want = placementCancelProvider{cancel}, 0
			}
			if stage == "orphan-deadline" {
				body.cancel, expected = nil, context.DeadlineExceeded
			}
			calls := 0
			rt := placementBoundaryRT(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Body != nil {
					defer req.Body.Close()
				}
				r := &http.Response{StatusCode: 202, ContentLength: -1, Header: make(http.Header), Body: body}
				r.Header.Set("Content-Type", "application/json")
				switch stage {
				case "rejected-close":
					r.StatusCode = 409
				case "media-close":
					r.Header.Set("Content-Type", "text/plain")
				case "orphan-deadline":
					return r, fmt.Errorf("private: %w", context.DeadlineExceeded)
				}
				return r, nil
			})
			c := NewClient(cred, WithHTTPClient(&http.Client{Transport: rt}))
			got, resp, err := c.Drives.CloneWithAvoid(ctx, "source", nil, nil)
			if err != expected || got != nil || resp != nil || calls != want || body.closed != want || ErrorDetailsFromContext(ctx) != nil {
				t.Fatal("lost cancellation, private cause leaked, or wrong response custody")
			}
		})
	}
}

type placementQuotaReader struct{ used int }

func (r *placementQuotaReader) Read(p []byte) (int, error) {
	if r.used > driveAvoidMaxResponse {
		return 0, io.EOF
	}
	clear(p)
	r.used += len(p)
	return len(p), nil
}

func TestDrivePlacementReadQuota(t *testing.T) {
	r := new(placementQuotaReader)
	if b, err := placementRead(context.Background(), r); b != nil || !errors.Is(err, ErrDrivePlacementResponse) || r.used != driveAvoidMaxResponse+1 {
		t.Fatal("expected one overflow detection byte")
	}
}

func TestDrivePlacementSharedClientIsolation(t *testing.T) {
	const workers = 16
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse("https://fixture.invalid/custom/")
	jar.SetCookies(u, []*http.Cookie{{Name: "marker", Value: "original", Path: "/", Secure: true}})
	var calls, callbacks atomic.Int32
	rt := placementBoundaryRT(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.Body != nil {
			defer req.Body.Close()
		}
		if req.GetBody != nil || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") == "" {
			return nil, errors.New("request isolation failure")
		}
		r := &http.Response{StatusCode: 202, ContentLength: -1, Body: io.NopCloser(strings.NewReader(placementAck)), Header: make(http.Header)}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Set-Cookie", "marker=changed; Secure; Path=/")
		r.Header.Set(headerRequestID, strings.Repeat("q", 257))
		if req.URL.Query().Get("avoid") == "redirect" {
			r.StatusCode = 307
			r.Header.Set("Location", "/second")
		}
		return r, nil
	})
	hc := &http.Client{Transport: rt, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return http.ErrUseLastResponse }}
	c := NewClient(NewTokenCredentialsProvider("offline-only"), WithEndpoint(u.String()), WithHTTPClient(hc))
	results := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		go func(redirect bool) {
			hint := "hint"
			if redirect {
				hint = "redirect"
			}
			got, resp, err := c.Drives.CloneWithAvoid(ctx, "source", nil, []string{hint})
			if redirect {
				results <- got == nil && resp == nil && err == ErrDriveCloneOptionsRedirect
				return
			}
			results <- err == nil && got != nil && resp != nil && resp.RequestID == "" && resp.Request == nil && resp.Body == nil && len(resp.Header) == 0
		}(i%2 == 0)
	}
	for i := 0; i < workers; i++ {
		select {
		case ok := <-results:
			if !ok {
				t.Error("unexpected response or retained private metadata")
			}
		case <-ctx.Done():
			t.Fatal("concurrent requests did not settle")
		}
	}
	cookies := jar.Cookies(u)
	if calls.Load() != workers || callbacks.Load() != 0 || hc.Jar != jar || len(cookies) != 1 || cookies[0].Value != "original" {
		t.Fatal("request count or caller state changed")
	}
}
