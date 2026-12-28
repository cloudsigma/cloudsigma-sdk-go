package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type optionsTestCredentials struct{ calls int }

func (p *optionsTestCredentials) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "fixture"}, nil
}

type optionsTestTransport func(*http.Request) (*http.Response, error)

func (f optionsTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func optionsTestResponse(status int, body string) *http.Response {
	h := make(http.Header)
	h.Set("Content-Length", stringInt(len(body)))
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}
func stringInt(n int) string { return strconv.Itoa(n) }

func TestClientOptionsSuccessUsesDocumentedBodyAndConfiguredBase(t *testing.T) {
	p := &optionsTestCredentials{}
	calls := 0
	c := NewClient(p, WithEndpoint("https://fixture.invalid/custom/v7/"), WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodOptions || r.URL.String() != "https://fixture.invalid/custom/v7/servers/" || r.Body != nil || r.GetBody != nil || r.ContentLength != 0 {
			t.Fatal("unexpected OPTIONS request shape")
		}
		return optionsTestResponse(200, "GET,PUT,DELETE,POST"), nil
	})}))
	methods, resp, err := c.Options(context.Background(), "servers/")
	if err != nil || resp == nil || resp.StatusCode != 200 || strings.Join(methods, ",") != "GET,PUT,DELETE,POST" || calls != 1 || p.calls != 1 {
		t.Fatalf("unexpected OPTIONS result (transport calls=%d, credential calls=%d)", calls, p.calls)
	}
}

func TestClientOptionsIgnoresAllowHeaderAndParsesExtensionTokens(t *testing.T) {
	c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) {
		r := optionsTestResponse(200, " GET\t, FOO! ")
		r.Header.Set("Allow", "DELETE")
		return r, nil
	})}))
	methods, _, err := c.Options(context.Background(), "resource/")
	if err != nil || strings.Join(methods, ",") != "GET,FOO!" {
		t.Fatal("valid extension token response was rejected")
	}
}

func TestClientOptionsRejectsInvalidInputsBeforeCredentialsOrTransport(t *testing.T) {
	p := &optionsTestCredentials{}
	calls := 0
	c := NewClient(p, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) { calls++; return optionsTestResponse(200, "GET"), nil })}))
	for _, path := range []string{"", "/servers/", "//evil.invalid/", "https://evil.invalid/", "servers", "servers//x/", "../servers/", "servers/../x/", "a?b/", "a#b/", "a\\b/", "a%2fb/", "a\nb/"} {
		if _, _, err := c.Options(context.Background(), path); err == nil {
			t.Errorf("accepted invalid resource path (length=%d)", len(path))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Options(ctx, "servers/"); !errors.Is(err, context.Canceled) {
		t.Error("canceled context was not preserved")
	}
	deadline, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()
	if _, _, err := c.Options(deadline, "servers/"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("deadline error was not preserved")
	}
	if calls != 0 || p.calls != 0 {
		t.Fatalf("unexpected side effects: transport=%d credentials=%d", calls, p.calls)
	}
}

func TestClientOptionsRejectsMalformedAndOversizedBody(t *testing.T) {
	for _, body := range []string{"", " \t\n", "GET,,POST", ",GET", "GET,", "GET POST", "GET,GET", strings.Repeat("A", optionsMaxBody+1)} {
		c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) { return optionsTestResponse(200, body), nil })}))
		if _, _, err := c.Options(context.Background(), "servers/"); err == nil {
			t.Errorf("accepted malformed response body (length=%d)", len(body))
		}
	}
}

func TestClientOptionsSanitizesStatusAndRefusesRedirect(t *testing.T) {
	for _, status := range []int{400, 500} {
		c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Transport: optionsTestTransport(func(*http.Request) (*http.Response, error) {
			return optionsTestResponse(status, `{"secret":"do-not-leak"}`), nil
		})}))
		_, resp, err := c.Options(context.Background(), "servers/")
		if err == nil || strings.Contains(err.Error(), "do-not-leak") || resp == nil || resp.StatusCode != status {
			t.Fatalf("unexpected sanitized status handling for status %d", status)
		}
	}
	calls := 0
	c := NewClient(&optionsTestCredentials{}, WithHTTPClient(&http.Client{Jar: optionsTestCookieJar{}, Transport: optionsTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return optionsTestResponse(302, "https://secret.invalid/"), nil
	})}))
	_, _, err := c.Options(context.Background(), "servers/")
	if err == nil || calls != 1 {
		t.Fatalf("redirect was not refused safely (transport calls=%d)", calls)
	}
}

type optionsTestCookieJar struct{}

func (optionsTestCookieJar) Cookies(*url.URL) []*http.Cookie {
	return []*http.Cookie{{Name: "secret", Value: "x"}}
}
func (optionsTestCookieJar) SetCookies(*url.URL, []*http.Cookie) {}
