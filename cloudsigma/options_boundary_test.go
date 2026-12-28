package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

type optionsBoundaryBody struct {
	reader io.Reader
	closed int
}

func (b *optionsBoundaryBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *optionsBoundaryBody) Close() error               { b.closed++; return nil }

type optionsBoundaryNoProgress struct{}

func (optionsBoundaryNoProgress) Read([]byte) (int, error) { return 0, nil }

type optionsBoundaryTimeout struct{}

func (optionsBoundaryTimeout) Error() string   { return "private timeout detail" }
func (optionsBoundaryTimeout) Timeout() bool   { return true }
func (optionsBoundaryTimeout) Temporary() bool { return true }

func TestClientOptionsNilReceiverAndContext(t *testing.T) {
	var c *Client
	if _, _, err := c.Options(context.Background(), "servers/"); err == nil {
		t.Fatal("nil receiver accepted")
	}
	var ctx context.Context
	c = NewClient(&optionsTestCredentials{})
	if _, _, err := c.Options(ctx, "servers/"); err == nil {
		t.Fatal("nil context accepted")
	}
}

func TestClientOptionsPathAndTokenBoundaries(t *testing.T) {
	if !validOptionsPath(strings.Repeat("a", 128)+"/") || validOptionsPath(strings.Repeat("a", 129)+"/") {
		t.Fatal("segment boundary mismatch")
	}
	path512 := strings.Repeat("a", 127) + "/" + strings.Repeat("b", 127) + "/" + strings.Repeat("c", 127) + "/" + strings.Repeat("d", 127) + "/"
	if len(path512) != 512 || !validOptionsPath(path512) || validOptionsPath(path512[:len(path512)-1]+"d/") {
		t.Fatal("path boundary mismatch")
	}
	if _, ok := parseOptionsMethods(strings.Repeat("A", 128)); !ok {
		t.Fatal("128-byte token rejected")
	}
	if _, ok := parseOptionsMethods(strings.Repeat("A", 129)); ok {
		t.Fatal("129-byte token accepted")
	}
	if _, ok := parseOptionsMethods("GET,POST\n"); !ok {
		t.Fatal("terminal newline rejected")
	}
	if _, ok := parseOptionsMethods("GET\r\n\n"); ok {
		t.Fatal("multiple terminal newlines accepted")
	}
}

func TestClientOptionsFramingRejectsAliasesAndConflicts(t *testing.T) {
	cases := []http.Header{
		{"Content-Length": {"2", "2"}},
		{"Content-Length": {"2", "3"}},
		{"content-length": {"2"}, "Content-Length": {"2"}},
		{"Content-Length": {"2, 2"}},
		{"Transfer-Encoding": {"chunked"}},
		{"Content-Encoding": {"gzip"}},
		{"Content-Length": {"2"}, "Transfer-Encoding": {"chunked"}},
	}
	for i, h := range cases {
		r := &http.Response{Header: h, ContentLength: 2}
		if _, ok := optionsFraming(r); ok {
			t.Errorf("accepted invalid framing case %d", i)
		}
	}
	r := &http.Response{Header: http.Header{"Content-Length": {"2"}}, ContentLength: 2}
	if n, ok := optionsFraming(r); !ok || n != 2 {
		t.Fatal("valid content length rejected")
	}
}

func TestClientOptionsBoundedReadAndNoProgress(t *testing.T) {
	b, err := readOptionsBody(context.Background(), strings.NewReader(strings.Repeat("x", optionsMaxBody+1)))
	if err != nil || len(b) != optionsMaxBody+1 {
		t.Fatal("did not stop at the hard response bound")
	}
	if _, err := readOptionsBody(context.Background(), optionsBoundaryNoProgress{}); !errors.Is(err, io.ErrNoProgress) {
		t.Fatal("no-progress reader was not rejected")
	}
}

func TestClientOptionsCancellationDuringReadAndClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	canceling := readerCancel{cancel: cancel}
	if _, err := readOptionsBody(ctx, canceling); !errors.Is(err, context.Canceled) {
		t.Fatal("read cancellation not preserved")
	}
	body := &optionsBoundaryBody{reader: strings.NewReader("GET")}
	p := &optionsTestCredentials{}
	c := NewClient(p, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Length": {"3"}}, ContentLength: 3, Body: body}, nil
	})}))
	_, _, err := c.Options(context.Background(), "servers/")
	if err != nil || body.closed != 1 {
		t.Fatal("response body was not closed exactly once")
	}
	closeBody := &optionsBoundaryCloseBody{reader: strings.NewReader("GET")}
	c = NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Length": {"3"}}, ContentLength: 3, Body: closeBody}, nil
	})}))
	if _, _, err := c.Options(context.Background(), "servers/"); err == nil || closeBody.closed != 1 {
		t.Fatal("close failure was not handled safely")
	}
}

type readerCancel struct{ cancel context.CancelFunc }

func (r readerCancel) Read([]byte) (int, error) { r.cancel(); return 0, io.EOF }

type optionsBoundaryCloseBody struct {
	reader io.Reader
	closed int
}

func (b *optionsBoundaryCloseBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *optionsBoundaryCloseBody) Close() error {
	b.closed++
	return errors.New("private close detail")
}

func TestClientOptionsTimeoutAndSanitizedTransportError(t *testing.T) {
	c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) {
		return nil, optionsBoundaryTimeout{}
	})}))
	_, _, err := c.Options(context.Background(), "servers/")
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() || strings.Contains(err.Error(), "private") {
		t.Fatal("timeout identity or sanitization mismatch")
	}
}

func TestClientOptionsRefusesRedirectBeforeLocationAndOmitsCookies(t *testing.T) {
	calls := 0
	c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Jar: optionsTestCookieJar{}, Transport: optionsTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Cookie") != "" {
			t.Fatal("cookie jar was used")
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://private.invalid/"}}, Body: io.NopCloser(strings.NewReader("private redirect body"))}, nil
	})}))
	_, _, err := c.Options(context.Background(), "servers/")
	if err == nil || strings.Contains(err.Error(), "private") || calls != 1 {
		t.Fatal("redirect was not safely refused")
	}
}
