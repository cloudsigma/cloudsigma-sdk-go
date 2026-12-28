package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type cloneRequestCountingCredentials struct {
	calls  int
	failAt int
}

func (p *cloneRequestCountingCredentials) Retrieve() (Credentials, error) {
	p.calls++
	if p.calls == p.failAt {
		return Credentials{}, errors.New("synthetic credential refusal")
	}
	return Credentials{Source: TokenCredentialsName, Token: "synthetic-" + string(rune('0'+p.calls))}, nil
}

type cloneRequestTransport struct {
	calls    int
	wantPath string
	wantBody string
	wantAuth string
	status   int
}

func (f *cloneRequestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	if req.Method != http.MethodPost || req.URL.RequestURI() != f.wantPath || req.Header.Get("Authorization") != f.wantAuth {
		return nil, errors.New("synthetic request mismatch")
	}
	body, err := io.ReadAll(req.Body)
	if err != nil || string(body) != f.wantBody {
		return nil, errors.New("synthetic body mismatch")
	}
	return &http.Response{StatusCode: f.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"objects":[{"uuid":"clone-result"}]}`)), Request: req}, nil
}

func cloneRequestClient(provider *cloneRequestCountingCredentials, transport http.RoundTripper) *Client {
	return NewClient(provider, WithHTTPClient(&http.Client{Transport: transport}))
}

func TestCloneRequestMethodsRetrieveCredentialsOnce(t *testing.T) {
	cases := []struct {
		name string
		call func(*Client) error
		path string
		body string
	}{
		{"drive", func(c *Client) error {
			_, _, e := c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{Name: "copy"}})
			return e
		}, "/api/2.0/drives/source/action/?do=clone", "{\"name\":\"copy\"}\n"},
		{"options", func(c *Client) error {
			_, _, e := c.Drives.CloneWithOptions(context.Background(), "source", &DriveCloneOptions{Definition: &Drive{Name: "copy"}})
			return e
		}, "/api/2.0/drives/source/action/?do=clone", "{\"name\":\"copy\"}\n"},
		{"library", func(c *Client) error {
			_, _, e := c.LibraryDrives.Clone(context.Background(), "source", &LibraryDriveCloneRequest{LibraryDrive: &LibraryDrive{UUID: "legacy-id", Name: "copy"}})
			return e
		}, "/api/2.0/libdrives/source/action/?do=clone", "{\"name\":\"copy\",\"uuid\":\"legacy-id\"}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &cloneRequestCountingCredentials{failAt: 2}
			wire := &cloneRequestTransport{wantPath: tc.path, wantBody: tc.body, wantAuth: "Bearer synthetic-1", status: http.StatusAccepted}
			err := tc.call(cloneRequestClient(p, wire))
			if err != nil || p.calls != 1 || wire.calls != 1 {
				t.Fatalf("clone request failed: err=%v provider_calls=%d dispatches=%d", err, p.calls, wire.calls)
			}
		})
	}
}

func TestCloneRequestNilAndEmptyBodySemantics(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options *DriveCloneOptions
		want    string
	}{
		{"nil", nil, ""}, {"empty", &DriveCloneOptions{}, "{}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &cloneRequestCountingCredentials{}
			wire := &cloneRequestTransport{wantPath: "/api/2.0/drives/source/action/?do=clone", wantBody: tc.want, wantAuth: "Bearer synthetic-1", status: http.StatusAccepted}
			_, _, err := cloneRequestClient(p, wire).Drives.CloneWithOptions(context.Background(), "source", tc.options)
			if err != nil || p.calls != 1 || wire.calls != 1 {
				t.Fatalf("clone request failed: err=%v provider_calls=%d dispatches=%d", err, p.calls, wire.calls)
			}
		})
	}
}

func TestCloneRequestExplicitFalseOverridesInheritedTrue(t *testing.T) {
	no := false
	definition := &Drive{AllowMultimount: true, Name: "copy"}
	options := &DriveCloneOptions{Definition: definition, AllowMultimount: &no}
	p := &cloneRequestCountingCredentials{}
	wire := &cloneRequestTransport{wantPath: "/api/2.0/drives/source/action/?do=clone", wantBody: "{\"name\":\"copy\",\"allow_multimount\":false}\n", wantAuth: "Bearer synthetic-1", status: http.StatusAccepted}
	_, _, err := cloneRequestClient(p, wire).Drives.CloneWithOptions(context.Background(), "source", options)
	if err != nil || p.calls != 1 || wire.calls != 1 || !definition.AllowMultimount {
		t.Fatal("explicit false was not preserved without mutating definition")
	}
}

func TestCloneRequestInheritedTrueAndSecondLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		call             func(*Client) error
	}{
		{"drive", "/api/2.0/drives/source/action/?do=clone", "{}\n", func(c *Client) error {
			_, _, e := c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{}})
			return e
		}},
		{"options", "/api/2.0/drives/source/action/?do=clone", "{\"allow_multimount\":true}\n", func(c *Client) error {
			_, _, e := c.Drives.CloneWithOptions(context.Background(), "source", &DriveCloneOptions{Definition: &Drive{AllowMultimount: true}})
			return e
		}},
		{"library", "/api/2.0/libdrives/source/action/?do=clone", "{\"uuid\":\"legacy-id\"}\n", func(c *Client) error {
			_, _, e := c.LibraryDrives.Clone(context.Background(), "source", &LibraryDriveCloneRequest{LibraryDrive: &LibraryDrive{UUID: "legacy-id"}})
			return e
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &cloneRequestCountingCredentials{failAt: 2}
			w := &cloneRequestTransport{wantPath: tc.path, wantBody: tc.body, wantAuth: "Bearer synthetic-1", status: http.StatusAccepted}
			if tc.call(cloneRequestClient(p, w)) != nil || p.calls != 1 || w.calls != 1 {
				t.Fatal("one valid credential retrieval and dispatch required")
			}
		})
	}
}

func TestCloneRequestInvalidIdentifiersAndEncodingDoNotRetrieve(t *testing.T) {
	p := &cloneRequestCountingCredentials{}
	w := &cloneRequestTransport{}
	c := cloneRequestClient(p, w)
	_, _, e := c.Drives.Clone(context.Background(), "", &DriveCloneRequest{})
	if e != ErrEmptyArgument || p.calls != 0 || w.calls != 0 {
		t.Fatal("invalid drive ID reached credentials or transport")
	}
	_, _, e = c.Drives.CloneWithOptions(context.Background(), "", &DriveCloneOptions{})
	if e != ErrEmptyArgument || p.calls != 0 || w.calls != 0 {
		t.Fatal("invalid options ID reached credentials or transport")
	}
	_, _, e = c.LibraryDrives.Clone(context.Background(), "", &LibraryDriveCloneRequest{})
	if e != ErrEmptyArgument || p.calls != 0 || w.calls != 0 {
		t.Fatal("invalid library ID reached credentials or transport")
	}
	_, _, e = c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{Meta: map[string]interface{}{"bad": make(chan int)}}})
	if e == nil || p.calls != 0 || w.calls != 0 {
		t.Fatal("encoding failure reached credentials or transport")
	}
}

func TestCloneRequestRedirectIsNotRetried(t *testing.T) {
	p := &cloneRequestCountingCredentials{}
	base := &cloneRequestTransport{wantPath: "/api/2.0/drives/source/action/?do=clone", wantBody: "{}\n", wantAuth: "Bearer synthetic-1", status: http.StatusFound}
	_, _, err := cloneRequestClient(p, base).Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{}})
	if err != ErrDriveCloneRedirect || p.calls != 1 || base.calls != 1 {
		t.Fatal("redirect was not refused as one uncertain dispatch")
	}
}

func TestCloneRequestFailureAndEncodingAcrossMethods(t *testing.T) {
	cases := []struct {
		name, path string
		call       func(*Client) error
		malformed  func(*Client) error
	}{
		{"drive", "/api/2.0/drives/source/action/?do=clone", func(c *Client) error {
			_, _, e := c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{Name: "copy"}})
			return e
		}, func(c *Client) error {
			_, _, e := c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{Meta: map[string]interface{}{"bad": make(chan int)}}})
			return e
		}},
		{"options", "/api/2.0/drives/source/action/?do=clone", func(c *Client) error {
			_, _, e := c.Drives.CloneWithOptions(context.Background(), "source", &DriveCloneOptions{Definition: &Drive{Name: "copy"}})
			return e
		}, func(c *Client) error {
			_, _, e := c.Drives.CloneWithOptions(context.Background(), "source", &DriveCloneOptions{Definition: &Drive{Meta: map[string]interface{}{"bad": make(chan int)}}})
			return e
		}},
		{"library", "/api/2.0/libdrives/source/action/?do=clone", func(c *Client) error {
			_, _, e := c.LibraryDrives.Clone(context.Background(), "source", &LibraryDriveCloneRequest{LibraryDrive: &LibraryDrive{Name: "copy"}})
			return e
		}, func(c *Client) error {
			_, _, e := c.LibraryDrives.Clone(context.Background(), "source", &LibraryDriveCloneRequest{LibraryDrive: &LibraryDrive{Meta: map[string]interface{}{"bad": make(chan int)}}})
			return e
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &cloneRequestCountingCredentials{failAt: 1}
			w := &cloneRequestTransport{wantPath: tc.path}
			if tc.call(cloneRequestClient(p, w)) == nil || p.calls != 1 || w.calls != 0 {
				t.Fatal("first credential failure did not stop before dispatch")
			}
			p = &cloneRequestCountingCredentials{}
			w = &cloneRequestTransport{}
			if tc.malformed(cloneRequestClient(p, w)) == nil || p.calls != 0 || w.calls != 0 {
				t.Fatal("malformed payload reached credentials or dispatch")
			}
			p = &cloneRequestCountingCredentials{}
			w = &cloneRequestTransport{wantPath: tc.path, status: http.StatusFound}
			if tc.call(cloneRequestClient(p, w)) == nil || p.calls != 1 || w.calls != 1 {
				t.Fatal("redirect path retried or credential count changed")
			}
		})
	}
}

type cloneRequestRedirectBody struct {
	io.Reader
	closes int
}

func (b *cloneRequestRedirectBody) Close() error {
	b.closes++
	return nil
}

type cloneRequestRedirectTransport struct {
	calls    int
	valid    bool
	body     *cloneRequestRedirectBody
	wantPath string
	wantBody string
}

func (f *cloneRequestRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	got, err := io.ReadAll(req.Body)
	location := req.URL.Scheme + "://" + req.URL.Host + "/redirect-target"
	f.valid = err == nil && req.Body != nil && req.Method == http.MethodPost &&
		req.URL.Scheme == "https" && req.URL.Host != "" &&
		req.URL.Path == strings.Split(f.wantPath, "?")[0] &&
		req.URL.RawQuery == "do=clone" && req.URL.RequestURI() == f.wantPath &&
		req.Header.Get("Authorization") == "Bearer synthetic-1" && string(got) == f.wantBody
	f.body = &cloneRequestRedirectBody{Reader: strings.NewReader("")}
	return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{location}}, Body: f.body, Request: req}, nil
}

func TestCloneRequestRedirectSentinelsReachedAndClosed(t *testing.T) {
	cases := []struct {
		name, path, body string
		wantErr          error
		call             func(*Client) (*Drive, *Response, error)
	}{
		{"drive", "/api/2.0/drives/source/action/?do=clone", "{}\n", ErrDriveCloneRedirect, func(c *Client) (*Drive, *Response, error) {
			return c.Drives.Clone(context.Background(), "source", &DriveCloneRequest{Drive: &Drive{}})
		}},
		{"options", "/api/2.0/drives/source/action/?do=clone", "{}\n", ErrDriveCloneOptionsRedirect, func(c *Client) (*Drive, *Response, error) {
			return c.Drives.CloneWithOptions(context.Background(), "source", &DriveCloneOptions{Definition: &Drive{}})
		}},
		{"library", "/api/2.0/libdrives/source/action/?do=clone", "{\"uuid\":\"\"}\n", ErrLibraryDriveCloneRedirect, func(c *Client) (*Drive, *Response, error) {
			v, r, e := c.LibraryDrives.Clone(context.Background(), "source", &LibraryDriveCloneRequest{LibraryDrive: &LibraryDrive{}})
			if v != nil {
				return nil, r, errors.New("unexpected library result")
			}
			return nil, r, e
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &cloneRequestCountingCredentials{}
			wire := &cloneRequestRedirectTransport{wantPath: tc.path, wantBody: tc.body}
			callback := false
			client := NewClient(p, WithEndpoint("https://clone.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: wire, CheckRedirect: func(*http.Request, []*http.Request) error { callback = true; return nil }}))
			value, response, err := tc.call(client)
			if err != tc.wantErr || value != nil || response != nil || p.calls != 1 || wire.calls != 1 || !wire.valid || wire.body == nil || wire.body.closes != 1 || callback {
				t.Fatalf("redirect proof failed: exact_refusal=%t nil_results=%t credentials=%d dispatches=%d valid_request=%t close_count=%d callback=%t", err == tc.wantErr, value == nil && response == nil, p.calls, wire.calls, wire.valid, func() int {
					if wire.body == nil {
						return 0
					}
					return wire.body.closes
				}(), callback)
			}
		})
	}
}
