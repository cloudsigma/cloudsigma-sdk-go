package cloudsigma

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type redirectPayloadBody struct {
	*bytes.Reader
	closes atomic.Int32
}

func (b *redirectPayloadBody) Close() error { b.closes.Add(1); return nil }

func TestWriteRedirectBoundaryDefault307And308ReplayWrite(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(method+"/"+http.StatusText(status), func(t *testing.T) {
				var calls, callbacks atomic.Int32
				var first, second string
				var methods []string
				bodies := []*redirectPayloadBody{{Reader: bytes.NewReader(nil)}, {Reader: bytes.NewReader(nil)}}
				transport := writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
					n := int(calls.Add(1))
					methods = append(methods, r.Method)
					data, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					if n == 1 {
						first = string(data)
						bodies[0].Reader = bytes.NewReader(nil)
						return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{"https://fixture.invalid/api/2.0/next/"}}, Body: bodies[0], Request: r}, nil
					}
					second = string(data)
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: bodies[1], Request: r}, nil
				})
				httpClient := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return nil }}
				c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(httpClient))
				req, _ := http.NewRequest(method, "https://fixture.invalid/api/2.0/write/", strings.NewReader("boundary-body"))
				resp, err := c.Do(context.Background(), req, nil)
				if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
					t.Fatalf("response=%v err=%v", resp, err)
				}
				if calls.Load() != 2 || callbacks.Load() != 1 || len(methods) != 2 || methods[0] != method || methods[1] != method || first != "boundary-body" || second != first {
					t.Fatalf("calls=%d callbacks=%d methods=%v", calls.Load(), callbacks.Load(), methods)
				}
				if bodies[0].closes.Load() != 1 || bodies[1].closes.Load() != 1 {
					t.Fatalf("response closes=%d,%d", bodies[0].closes.Load(), bodies[1].closes.Load())
				}
			})
		}
	}
}

func TestWriteRedirectBoundaryDerivedContextAndDefaultIsolation(t *testing.T) {
	var calls, callbacks atomic.Int32
	transport := writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path == "/api/2.0/write/" {
			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{"https://fixture.invalid/api/2.0/next/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	})
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return nil }}))
	ctx, cancel := context.WithCancel(WithNoWriteRedirects(context.Background()))
	defer cancel()
	req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", strings.NewReader("inert"))
	if _, err := c.Do(ctx, req, nil); err != ErrWriteRedirect || calls.Load() != 1 || callbacks.Load() != 0 {
		t.Fatal("derived opted-in context did not refuse redirect")
	}
	defaultReq, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", strings.NewReader("inert"))
	resp, err := c.Do(context.Background(), defaultReq, nil)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK || calls.Load() != 3 || callbacks.Load() != 1 {
		t.Fatalf("default request isolation failed: calls=%d callbacks=%d", calls.Load(), callbacks.Load())
	}
}

func TestWriteRedirectBoundarySharedClientConcurrentProtectedAndDefault(t *testing.T) {
	const n = 16
	var calls, hops, refused, followed atomic.Int32
	transport := writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/2.0/next/" {
			hops.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		}
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{"https://fixture.invalid/api/2.0/next/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: transport}))
	var wg sync.WaitGroup
	errCh := make(chan error, n*2)
	for i := 0; i < n; i++ {
		for _, protect := range []bool{false, true} {
			wg.Add(1)
			go func(protect bool) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if protect {
					ctx = WithNoWriteRedirects(ctx)
				}
				req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", strings.NewReader("unique"))
				resp, err := c.Do(ctx, req, nil)
				if protect {
					if resp != nil || err != ErrWriteRedirect {
						errCh <- fmt.Errorf("protected result mismatch")
						return
					}
					refused.Add(1)
					return
				}
				if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
					errCh <- fmt.Errorf("default result mismatch")
					return
				}
				followed.Add(1)
			}(protect)
		}
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent calls did not finish")
	}
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if refused.Load() != n || followed.Load() != n || calls.Load() != n*2 || hops.Load() != n {
		t.Fatalf("refused=%d followed=%d initial=%d hops=%d", refused.Load(), followed.Load(), calls.Load(), hops.Load())
	}
}

func TestWriteRedirectBoundaryOptedInReadMethodsStillFollow(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			var calls, callbacks atomic.Int32
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { callbacks.Add(1); return nil }, Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{"https://fixture.invalid/api/2.0/read-next/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
			})}
			c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(client))
			req, _ := http.NewRequest(method, "https://fixture.invalid/api/2.0/read/", nil)
			resp, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil)
			if err != nil || resp == nil || resp.StatusCode != http.StatusOK || calls.Load() != 2 || callbacks.Load() != 1 {
				t.Fatalf("read redirect was not followed: calls=%d callbacks=%d", calls.Load(), callbacks.Load())
			}
		})
	}
}

func TestWriteRedirectBoundaryRequestCopyPreservesCaller(t *testing.T) {
	var calls atomic.Int32
	var sentGetBody bool
	var sentHeader, sentCookie string
	transport := writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		sentGetBody = r.GetBody != nil
		sentHeader = r.Header.Get("X-Boundary")
		sentCookie = r.Header.Get("Cookie")
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: transport}))
	req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", strings.NewReader("sentinel-body"))
	req.Header.Set("X-Boundary", "sentinel-header")
	req.Header.Set("Cookie", "session=sentinel-cookie")
	getBody := req.GetBody
	_, err := c.Do(WithNoWriteRedirects(context.Background()), req, nil)
	if err != ErrWriteRedirect || calls.Load() != 1 || sentGetBody || sentHeader != "sentinel-header" || sentCookie != "session=sentinel-cookie" {
		t.Fatal("protected request copy boundary failed")
	}
	if req.GetBody == nil || getBody == nil || req.Header.Get("X-Boundary") != "sentinel-header" || req.Header.Get("Cookie") != "session=sentinel-cookie" {
		t.Fatal("caller request was mutated")
	}
}

func TestWriteRedirectBoundarySuccessErrorsAndWriter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		writer bool
	}{{"success", 200, "writer-sentinel", true}, {"client-error", 400, `[{"error_message":"sentinel"}]`, false}, {"server-error", 503, `[{"error_message":"sentinel"}]`, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			body := &redirectPayloadBody{Reader: bytes.NewReader([]byte(tc.body))}
			c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: body, Request: r}, nil
			})}))
			req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", nil)
			var out strings.Builder
			var v interface{}
			if tc.writer {
				v = &out
			}
			resp, err := c.Do(WithNoWriteRedirects(context.Background()), req, v)
			if calls.Load() != 1 || resp == nil || resp.StatusCode != tc.status {
				t.Fatalf("response=%v calls=%d", resp, calls.Load())
			}
			if tc.writer {
				if err != nil || out.String() != tc.body {
					t.Fatal("writer success did not preserve body")
				}
			} else {
				var apiErr *ErrorResponse
				if !errors.As(err, &apiErr) || apiErr.Response.StatusCode != tc.status {
					t.Fatalf("error mapping lost: %T", err)
				}
			}
			if body.closes.Load() != 1 {
				t.Fatalf("response closes=%d", body.closes.Load())
			}
		})
	}
}

func TestWriteRedirectBoundaryCancellationIsCooperativeAndSingleSend(t *testing.T) {
	entered := make(chan struct{})
	calls := atomic.Int32{}
	transport := writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: transport}))
	ctx, cancel := context.WithTimeout(WithNoWriteRedirects(context.Background()), 100*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequest(http.MethodPost, "https://fixture.invalid/api/2.0/write/", strings.NewReader("inert"))
	done := make(chan error, 1)
	go func() { _, err := c.Do(ctx, req, nil); done <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("transport was not entered")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancellation error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cooperative transport did not finish")
	}
	if calls.Load() != 1 {
		t.Fatalf("dispatches=%d", calls.Load())
	}
}

func TestWriteRedirectBoundarySpecializedCloneSentinelPersists(t *testing.T) {
	var calls atomic.Int32
	c := NewClient(&endpointCredentials{}, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: writeRedirectTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}))
	_, _, err := c.Drives.CloneWithOptions(WithNoWriteRedirects(context.Background()), "fixture", nil)
	if err != ErrDriveCloneOptionsRedirect || calls.Load() != 1 {
		t.Fatalf("specialized sentinel not preserved: %v", err)
	}
}
