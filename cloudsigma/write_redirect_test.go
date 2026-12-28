package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type writeRedirectTransport func(*http.Request) (*http.Response, error)

func (f writeRedirectTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type writeRedirectBody struct {
	reads  atomic.Int32
	closes atomic.Int32
}

func (b *writeRedirectBody) Read([]byte) (int, error) { b.reads.Add(1); return 0, io.EOF }
func (b *writeRedirectBody) Close() error             { b.closes.Add(1); return nil }

func TestWriteRedirectRefusesWriteStatusesBeforeRedirectProcessing(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "pOsT"} {
		for _, status := range []int{301, 302, 303, 307, 308} {
			t.Run(method+"/"+http.StatusText(status), func(t *testing.T) {
				var calls, callbacks atomic.Int32
				body := &writeRedirectBody{}
				jar, _ := cookiejar.New(nil)
				base, _ := url.Parse("https://zrh.cloudsigma.com/api/2.0/")
				jar.SetCookies(base, []*http.Cookie{{Name: "sessionid", Value: "safe", Path: "/", Secure: true}})
				source := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return nil }, Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
					calls.Add(1)
					if r.Method != method {
						t.Errorf("method changed: %q", r.Method)
					}
					return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{"https://other.invalid/secret"}, "Set-Cookie": []string{"sessionid=poison; Path=/"}}, Body: body, Request: r}, nil
				})}
				c := NewClient(&endpointCredentials{}, WithHTTPClient(source))
				req, _ := http.NewRequest(method, "https://zrh.cloudsigma.com/api/2.0/write/", strings.NewReader("inert"))
				req.Header.Set("X-Caller", "untouched")
				getBody := req.GetBody
				resp, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil)
				if resp != nil || err != ErrWriteRedirect || !errors.Is(err, ErrWriteRedirect) {
					t.Fatalf("response=%v err=%v", resp, err)
				}
				if calls.Load() != 1 || callbacks.Load() != 0 || body.reads.Load() != 0 || body.closes.Load() != 1 {
					t.Fatalf("calls=%d callbacks=%d reads=%d closes=%d", calls.Load(), callbacks.Load(), body.reads.Load(), body.closes.Load())
				}
				if req.GetBody == nil || getBody == nil || req.Header.Get("X-Caller") != "untouched" {
					t.Fatal("caller request mutated")
				}
				cookies := jar.Cookies(base)
				if len(cookies) != 1 || cookies[0].Value != "safe" {
					t.Fatal("redirect cookie processed")
				}
				if source.CheckRedirect == nil || source.Jar != jar {
					t.Fatal("caller client mutated")
				}
			})
		}
	}
}

func TestWriteRedirectIsOptInAndContextScoped(t *testing.T) {
	for _, method := range []string{"GET", "HEAD", "OPTIONS", "", "TRACE", "POST"} {
		t.Run(method, func(t *testing.T) {
			var calls, callbacks atomic.Int32
			source := &http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{"https://fixture.invalid/api/2.0/next/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
			}), CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return nil }}
			c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(source))
			req, _ := http.NewRequest(method, "https://fixture.invalid/api/2.0/read/", nil)
			ctx := context.Background()
			if method == "POST" {
				ctx = WithNoWriteRedirects(ctx)
			}
			resp, err := c.Do(ctx, req, nil)
			if method == "POST" {
				if resp != nil || err != ErrWriteRedirect || calls.Load() != 1 || callbacks.Load() != 0 {
					t.Fatal("opted-in POST redirect was not refused")
				}
				return
			}
			if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
				t.Fatal("redirect result did not reach successful response")
			}
			if calls.Load() != 2 || callbacks.Load() != 1 {
				t.Fatalf("calls=%d callbacks=%d", calls.Load(), callbacks.Load())
			}
		})
	}
}

func TestWriteRedirectLocationVariantsAreRefused(t *testing.T) {
	for _, location := range []string{"", "https://fixture.invalid/next", "https://other.invalid/next", "http://[broken"} {
		t.Run("location", func(t *testing.T) {
			var calls atomic.Int32
			body := &writeRedirectBody{}
			c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				h := make(http.Header)
				if location != "" {
					h.Set("Location", location)
				}
				return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: h, Body: body, Request: r}, nil
			})}))
			req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", nil)
			resp, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil)
			if resp != nil || err != ErrWriteRedirect || calls.Load() != 1 || body.closes.Load() != 1 || body.reads.Load() != 0 {
				t.Fatal("redirect not refused cleanly")
			}
		})
	}
}

func TestWriteRedirectNamedAndSpecializedPaths(t *testing.T) {
	t.Run("tags", func(t *testing.T) {
		var calls atomic.Int32
		c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: 302, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})}))
		_, resp, err := c.Tags.Create(WithNoWriteRedirects(context.Background()), &TagCreateRequest{})
		if resp != nil || err != ErrWriteRedirect || calls.Load() != 1 {
			t.Fatal("Tags.Create did not use write policy")
		}
	})
	t.Run("clone", func(t *testing.T) {
		var calls atomic.Int32
		c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: 302, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})}))
		_, _, err := c.Drives.CloneWithOptions(context.Background(), "fixture", nil)
		if err != ErrDriveCloneOptionsRedirect || calls.Load() != 1 {
			t.Fatal("specialized clone refusal changed")
		}
	})
}

func TestWriteRedirectInvalidDestinationAndNilRequest(t *testing.T) {
	var calls atomic.Int32
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("unexpected dispatch")
	})}))
	if _, err := c.Do(WithNoWriteRedirects(context.Background()), nil, nil); err == nil {
		t.Fatal("nil request accepted")
	}
	req, _ := http.NewRequest(http.MethodPost, "https://other.invalid/write", nil)
	if _, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil); err == nil || calls.Load() != 0 {
		t.Fatal("invalid destination dispatched")
	}
}

func TestWriteRedirectResponseErrorClosesAndPreservesError(t *testing.T) {
	transportErr := errors.New("synthetic transport failure")
	body := &writeRedirectBody{}
	c := NewClient(&endpointCredentials{}, WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: make(http.Header), Body: body, Request: r}, transportErr
	})}))
	req, _ := http.NewRequest(http.MethodPost, "https://zrh.cloudsigma.com/api/2.0/write/", nil)
	_, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil)
	if !errors.Is(err, transportErr) || errors.Is(err, ErrWriteRedirect) {
		t.Fatalf("transport error changed: %v", err)
	}
	if body.closes.Load() != 1 || body.reads.Load() != 0 {
		t.Fatalf("reads=%d closes=%d", body.reads.Load(), body.closes.Load())
	}
}
