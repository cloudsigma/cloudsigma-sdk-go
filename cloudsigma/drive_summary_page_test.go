package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

type summaryPageTransport func(*http.Request) (*http.Response, error)

func (f summaryPageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func summaryPageClient(rt summaryPageTransport, creds CredentialsProvider) *Client {
	return NewClient(creds, WithHTTPClient(&http.Client{Transport: rt}))
}
func summaryPageResponse(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r, ContentLength: int64(len(body))}
}

type summaryCreds struct{ calls int }

func (c *summaryCreds) Retrieve() (Credentials, error) {
	c.calls++
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type summaryFailCreds struct {
	calls int
	err   error
	onGet func()
}

func (c *summaryFailCreds) Retrieve() (Credentials, error) {
	c.calls++
	if c.onGet != nil {
		c.onGet()
	}
	return Credentials{}, c.err
}

func checkSummaryFixture(t *testing.T, fixture, wantURI string, full bool) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + fixture)
	if err != nil {
		t.Fatal("fixture read")
	}
	var expected struct {
		Meta    map[string]json.RawMessage   `json:"meta"`
		Objects []map[string]json.RawMessage `json:"objects"`
	}
	if err := json.Unmarshal(raw, &expected); err != nil {
		t.Fatal("fixture decode")
	}
	calls := 0
	c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.RequestURI() != wantURI || (r.Body != nil && r.Body != http.NoBody) || r.GetBody != nil {
			t.Fatal("request shape")
		}
		return summaryPageResponse(r, string(raw)), nil
	}), NewTokenCredentialsProvider("synthetic"))
	page, response, err := c.Drives.ListSummaryPage(context.Background(), func() *DriveSummaryPageOptions {
		if full {
			f := []string{"uuid", "status"}
			z := 0
			return &DriveSummaryPageOptions{Limit: &z, Fields: f}
		}
		z := 0
		return &DriveSummaryPageOptions{Limit: &z}
	}())
	if err != nil || response == nil || response.StatusCode != 200 || calls != 1 {
		t.Fatal("single successful response")
	}
	var rawMeta map[string]json.RawMessage
	var rawRows []json.RawMessage
	if page == nil || json.Unmarshal((*page)["meta"], &rawMeta) != nil || json.Unmarshal((*page)["objects"], &rawRows) != nil || len(rawRows) != len(expected.Objects) || len(rawMeta) == 0 {
		t.Fatal("envelope counts")
	}
	for _, key := range []string{"limit", "offset", "total_count"} {
		if !reflect.DeepEqual(rawMeta[key], expected.Meta[key]) {
			t.Fatal("metadata field")
		}
	}
	for i, row := range expected.Objects {
		var got map[string]json.RawMessage
		if json.Unmarshal(rawRows[i], &got) != nil {
			t.Fatal("row shape")
		}
		for _, key := range []string{"status", "uuid"} {
			if !reflect.DeepEqual(got[key], row[key]) {
				t.Fatal("projected row field")
			}
		}
		if !full {
			for _, key := range []string{"owner", "resource_uri"} {
				if !reflect.DeepEqual(got[key], row[key]) {
					t.Fatal("full row field")
				}
			}
			var goOwner, wantOwner map[string]json.RawMessage
			if json.Unmarshal(got["owner"], &goOwner) != nil || json.Unmarshal(row["owner"], &wantOwner) != nil {
				t.Fatal("owner shape")
			}
			for _, key := range []string{"resource_uri", "uuid"} {
				if !reflect.DeepEqual(goOwner[key], wantOwner[key]) {
					t.Fatal("owner field")
				}
			}
		} else if _, ok := got["owner"]; ok {
			t.Fatal("unexpected owner field")
		} else if _, ok := got["resource_uri"]; ok {
			t.Fatal("unexpected resource URI field")
		}
	}
}

func TestDriveSummaryPageDefaultExample(t *testing.T) {
	checkSummaryFixture(t, "drive_summary_default.json", "/api/2.0/drives/?limit=0", false)
}
func TestDriveSummaryPageFieldsExample(t *testing.T) {
	checkSummaryFixture(t, "drive_summary_fields.json", "/api/2.0/drives/?fields=uuid%2Cstatus&limit=0", true)
}

func TestDriveSummaryPageQueryAndValidation(t *testing.T) {
	for _, tc := range []struct {
		opts *DriveSummaryPageOptions
		want string
	}{
		{nil, "/api/2.0/drives/"}, {&DriveSummaryPageOptions{}, "/api/2.0/drives/"},
		{func() *DriveSummaryPageOptions { z := 0; return &DriveSummaryPageOptions{Offset: &z} }(), "/api/2.0/drives/?offset=0"},
		{func() *DriveSummaryPageOptions {
			n := 9
			z := 0
			return &DriveSummaryPageOptions{Limit: &n, Offset: &z, Fields: []string{"z", "a", "z"}}
		}(), "/api/2.0/drives/?fields=z%2Ca%2Cz&limit=9&offset=0"},
	} {
		calls := 0
		c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.RequestURI() != tc.want {
				t.Fatal("query")
			}
			return summaryPageResponse(r, `{"meta":{},"objects":[]}`), nil
		}), NewTokenCredentialsProvider("synthetic"))
		if _, _, err := c.Drives.ListSummaryPage(context.Background(), tc.opts); err != nil || calls != 1 {
			t.Fatal("request")
		}
	}
	creds := &summaryCreds{}
	calls := 0
	c := summaryPageClient(summaryPageTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("synthetic") }), creds)
	negative := -1
	for _, opts := range []*DriveSummaryPageOptions{{Limit: &negative}, {Offset: &negative}, {Fields: []string{"x&offset=0"}}, {Fields: []string{""}}, {Fields: make([]string, 257)}} {
		if _, r, e := c.Drives.ListSummaryPage(context.Background(), opts); !errors.Is(e, ErrDriveSummaryPageInvalid) || r != nil {
			t.Fatal("prevalidation")
		}
	}
	if calls != 0 || creds.calls != 0 {
		t.Fatal("invalid request reached credentials or transport")
	}
}

func TestDriveSummaryPageStrictEnvelopeAndOwnership(t *testing.T) {
	for _, body := range []string{`null`, `[]`, `{}`, `{"meta":null,"objects":[]}`, `{"meta":{},"objects":null}`, `{"meta":[],"objects":[]}`, `{"meta":{},"objects":[null]}`, `{"meta":{},"objects":[]} {}`, `{"meta":{},"meta":{},"objects":[]}`, `{"meta":{"x":1,"x":2},"objects":[]}`, `{"meta":{},"objects":[{"x":"\ud800"}]}`} {
		c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) { return summaryPageResponse(r, body), nil }), NewTokenCredentialsProvider("synthetic"))
		if _, _, err := c.Drives.ListSummaryPage(context.Background(), nil); !errors.Is(err, ErrDriveSummaryPageResponse) {
			t.Fatal("strict response")
		}
	}
	for _, body := range []string{`{"meta":{"x":"\\ud800"},"objects":[{"future":9007199254740993}]}`, `{"meta":{"x":"\ud83d\ude00"},"objects":[{"next":"opaque"}]}`} {
		c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) { return summaryPageResponse(r, body), nil }), NewTokenCredentialsProvider("synthetic"))
		p, _, err := c.Drives.ListSummaryPage(context.Background(), nil)
		var rows []json.RawMessage
		if p != nil {
			_ = json.Unmarshal((*p)["objects"], &rows)
		}
		if err != nil || len(rows) != 1 {
			t.Fatal("preserve valid raw values")
		}
	}
}

func TestDriveSummaryPagePreCanceledBeforeCredentials(t *testing.T) {
	creds := &summaryCreds{}
	c := summaryPageClient(summaryPageTransport(func(*http.Request) (*http.Response, error) { t.Fatal("transport"); return nil, nil }), creds)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Drives.ListSummaryPage(ctx, nil); !errors.Is(err, context.Canceled) || creds.calls != 0 {
		t.Fatal("pre-cancel")
	}
}

type summaryPageTimeoutError struct{}

func (summaryPageTimeoutError) Error() string   { return "private synthetic detail" }
func (summaryPageTimeoutError) Timeout() bool   { return true }
func (summaryPageTimeoutError) Temporary() bool { return false }

var _ net.Error = summaryPageTimeoutError{}

func TestDriveSummaryPageTransportBoundaries(t *testing.T) {
	for _, code := range []int{429, 500, 503} {
		calls := 0
		c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			x := summaryPageResponse(r, `{"ignored":"opaque"}`)
			x.StatusCode = code
			return x, nil
		}), NewTokenCredentialsProvider("synthetic"))
		p, resp, err := c.Drives.ListSummaryPage(context.Background(), nil)
		if p != nil || err == nil || calls != 1 || resp == nil || resp.StatusCode != code || strings.Contains(err.Error(), "opaque") {
			t.Fatal("status boundary")
		}
	}
	calls := 0
	c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("private synthetic detail")
	}), NewTokenCredentialsProvider("synthetic"))
	if _, _, err := c.Drives.ListSummaryPage(context.Background(), nil); !errors.Is(err, ErrDriveSummaryPageTransport) || strings.Contains(err.Error(), "private") || calls != 1 {
		t.Fatal("transport sanitization")
	}
	c = summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) { return nil, summaryPageTimeoutError{} }), NewTokenCredentialsProvider("synthetic"))
	if _, _, err := c.Drives.ListSummaryPage(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "drive summary page") || !strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "private") {
		t.Fatal("timeout sanitization")
	}
	closed := false
	c = summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		x := summaryPageResponse(r, `{"meta":{},"objects":[]}`)
		x.Body = summaryPageCloseReader{Reader: strings.NewReader(`{"meta":{},"objects":[]}`), close: func() { closed = true }}
		return x, nil
	}), NewTokenCredentialsProvider("synthetic"))
	if _, _, err := c.Drives.ListSummaryPage(context.Background(), nil); err != nil || !closed {
		t.Fatal("response close")
	}
}

type summaryPageCloseReader struct {
	io.Reader
	close func()
}

func (r summaryPageCloseReader) Close() error { r.close(); return nil }

func TestDriveSummaryPagePreservesUnknownEnvelopeAndRequestID(t *testing.T) {
	c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		x := summaryPageResponse(r, `{"meta":{"future":12345678901234567890},"objects":[{"opaque":null}],"future_top":{"x":true}}`)
		x.Header.Set(headerRequestID, "safe-id")
		return x, nil
	}), NewTokenCredentialsProvider("synthetic"))
	p, response, err := c.Drives.ListSummaryPage(context.Background(), nil)
	if err != nil || response == nil || response.RequestID != "safe-id" || string((*p)["future_top"]) != `{"x":true}` || string((*p)["meta"]) != `{"future":12345678901234567890}` {
		t.Fatal("raw envelope preservation")
	}
}

func TestDriveSummaryPageCredentialSetupClassificationAndPrivacy(t *testing.T) {
	wrappedCancel := fmt.Errorf("private-wrapper: %w", context.Canceled)
	wrappedDeadline := fmt.Errorf("private-wrapper: %w", context.DeadlineExceeded)
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"wrapped cancel", wrappedCancel, context.Canceled},
		{"wrapped deadline", wrappedDeadline, context.DeadlineExceeded},
		{"provider failure", errors.New("private-provider-value"), ErrDriveSummaryPageInvalid},
		{"provider timeout", fmt.Errorf("private-timeout: %w", summaryPageTimeoutError{}), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			creds := &summaryFailCreds{err: tc.err}
			calls := 0
			c := summaryPageClient(summaryPageTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }), creds)
			_, _, err := c.Drives.ListSummaryPage(context.Background(), nil)
			if calls != 0 || creds.calls != 1 || err == nil {
				t.Fatal("credential failure boundary")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatal("credential error class")
			}
			if tc.want == nil {
				var timeout interface{ Timeout() bool }
				if !errors.As(err, &timeout) || !timeout.Timeout() {
					t.Fatal("timeout class")
				}
			}
			for _, secret := range []string{"private-provider-value", "private-wrapper", "private-timeout"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("provider detail leaked")
				}
			}
			if errors.Unwrap(err) != nil {
				t.Fatal("sanitized error unwraps")
			}
		})
	}
}

func TestDriveSummaryPageCredentialCancellationWinsAndNilInputs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	creds := &summaryFailCreds{err: errors.New("private failure"), onGet: cancel}
	calls := 0
	c := summaryPageClient(summaryPageTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }), creds)
	if _, _, err := c.Drives.ListSummaryPage(ctx, nil); !errors.Is(err, context.Canceled) || errors.Unwrap(err) != nil || calls != 0 || creds.calls != 1 {
		t.Fatal("context cancellation precedence")
	}
	var nilService *DrivesService
	if _, _, err := nilService.ListSummaryPage(context.Background(), nil); !errors.Is(err, ErrDriveSummaryPageInvalid) {
		t.Fatal("nil service")
	}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "nil context", ctx: nil, want: ErrEmptyArgument},
		{name: "canceled context", ctx: func() context.Context { ctx, cancel := context.WithCancel(context.Background()); cancel(); return ctx }(), want: context.Canceled},
		{name: "expired deadline", ctx: func() context.Context {
			ctx, cancel := context.WithTimeout(context.Background(), -1)
			t.Cleanup(cancel)
			return ctx
		}(), want: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, resp, err := c.Drives.ListSummaryPage(tc.ctx, nil)
			if !errors.Is(err, tc.want) || v != nil || resp != nil {
				t.Fatalf("invalid context result: value=%v response=%v error=%v", v, resp, err)
			}
			if calls != 0 || creds.calls != 1 {
				t.Fatal("invalid context reached credentials or transport")
			}
		})
	}
	var nilClient *Client
	service := (*DrivesService)(&service{client: nilClient})
	if _, _, err := service.ListSummaryPage(context.Background(), nil); !errors.Is(err, ErrDriveSummaryPageInvalid) {
		t.Fatal("nil client")
	}
}

func TestDriveSummaryPageSnapshotsFieldsBeforeCredentials(t *testing.T) {
	fields := []string{"uuid", "status"}
	creds := &summaryFailCreds{onGet: func() { fields[0] = "mutated" }}
	calls := 0
	c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.RawQuery != "fields=uuid%2Cstatus" {
			t.Fatal("caller mutation changed request")
		}
		return summaryPageResponse(r, `{"meta":{},"objects":[]}`), nil
	}), creds)
	if _, _, err := c.Drives.ListSummaryPage(context.Background(), &DriveSummaryPageOptions{Fields: fields}); err != nil || calls != 1 {
		t.Fatal("snapshot request")
	}
}

func TestDriveSummaryPageRejectsLateNonObjectWithoutRowMaps(t *testing.T) {
	var body strings.Builder
	body.WriteString(`{"meta":{},"objects":[`)
	for i := 0; i < 1024; i++ {
		if i != 0 {
			body.WriteByte(',')
		}
		body.WriteString(`{}`)
	}
	body.WriteString(`,null]}`)
	c := summaryPageClient(summaryPageTransport(func(r *http.Request) (*http.Response, error) {
		return summaryPageResponse(r, body.String()), nil
	}), NewTokenCredentialsProvider("synthetic"))
	if _, _, err := c.Drives.ListSummaryPage(context.Background(), nil); !errors.Is(err, ErrDriveSummaryPageResponse) {
		t.Fatal("late invalid row")
	}
}

// Exercise the inherited transport through the public method, not just its helpers.
type summaryPageAuditBody struct {
	reader    io.Reader
	read      int
	closed    int
	bytes     int
	onRead    func()
	onClose   func()
	closeErr  error
	noAdvance bool
}

func (b *summaryPageAuditBody) Read(p []byte) (int, error) {
	b.read++
	if b.noAdvance {
		// Keep a regression of the SDK's progress limit from hanging the test.
		if b.read > 100 {
			return 0, io.ErrNoProgress
		}
		return 0, nil
	}
	n, err := b.reader.Read(p)
	b.bytes += n
	if b.onRead != nil {
		b.onRead()
	}
	return n, err
}

func (b *summaryPageAuditBody) Close() error {
	b.closed++
	if b.onClose != nil {
		b.onClose()
	}
	return b.closeErr
}

func TestDriveSummaryPageAuditFraming(t *testing.T) {
	const page = `{"meta":{},"objects":[]}`
	for _, tc := range []struct {
		name   string
		alter  func(*http.Response)
		accept bool
	}{
		{"missing-type", func(r *http.Response) { r.Header.Del("Content-Type") }, false},
		{"duplicate-type", func(r *http.Response) { r.Header["content-type"] = []string{"application/json"} }, false},
		{"wrong-type", func(r *http.Response) { r.Header.Set("Content-Type", "text/plain") }, false},
		{"wrong-charset", func(r *http.Response) { r.Header.Set("Content-Type", "application/json; charset=utf-16") }, false},
		{"utf8", func(r *http.Response) { r.Header.Set("Content-Type", "application/json; charset=UTF-8") }, true},
		{"encoded", func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") }, false},
		{"decoded", func(r *http.Response) { r.Uncompressed = true }, false},
		{"transfer-header", func(r *http.Response) { r.Header.Set("Transfer-Encoding", "chunked") }, false},
		{"zero-length", func(r *http.Response) { r.Header.Set("Content-Length", "0") }, false},
		{"length-mismatch", func(r *http.Response) { r.ContentLength++ }, false},
		{"oversize-declaration", func(r *http.Response) { r.ContentLength = (8 << 20) + 1 }, false},
		{"parsed-chunked", func(r *http.Response) {
			r.ContentLength = -1
			r.TransferEncoding = []string{"chunked"}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &summaryPageAuditBody{reader: strings.NewReader(page)}
			calls := 0
			c := summaryPageClient(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("response compression was not disabled")
				}
				r := summaryPageResponse(req, page)
				r.Body = body
				tc.alter(r)
				return r, nil
			}, NewTokenCredentialsProvider("synthetic"))
			v, r, err := c.Drives.ListSummaryPage(context.Background(), nil)
			if calls != 1 || body.closed != 1 {
				t.Fatal("dispatch or closure count")
			}
			if tc.accept {
				if err != nil || v == nil || r == nil || r.StatusCode != http.StatusOK {
					t.Fatal("valid framing rejected")
				}
			} else if !errors.Is(err, ErrDriveSummaryPageResponse) || v != nil || r != nil {
				t.Fatal("invalid framing accepted or misclassified")
			}
		})
	}
}

func TestDriveSummaryPageAuditReadLimit(t *testing.T) {
	const page = `{"meta":{},"objects":[]}`
	const capBytes = 8 << 20
	for _, extra := range []int{0, 2} {
		t.Run(fmt.Sprintf("extra-%d", extra), func(t *testing.T) {
			data := page + strings.Repeat(" ", capBytes-len(page)+extra)
			body := &summaryPageAuditBody{reader: strings.NewReader(data)}
			c := summaryPageClient(func(req *http.Request) (*http.Response, error) {
				r := summaryPageResponse(req, page)
				r.ContentLength, r.Body = -1, body
				return r, nil
			}, NewTokenCredentialsProvider("synthetic"))
			v, _, err := c.Drives.ListSummaryPage(context.Background(), nil)
			if body.closed != 1 || body.bytes != capBytes+min(extra, 1) {
				t.Fatal("read or close boundary")
			}
			if extra == 0 {
				if err != nil || v == nil {
					t.Fatal("exact boundary rejected")
				}
			} else if !errors.Is(err, ErrDriveSummaryPageResponse) || v != nil {
				t.Fatal("recognizable prefix must not hide overflow")
			}
		})
	}
}

func TestDriveSummaryPageAuditBodyFailures(t *testing.T) {
	const page = `{"meta":{},"objects":[]}`
	for _, mode := range []string{"cancel-read", "cancel-close", "close-error", "read-error", "empty-reads"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(WithErrorDetails(context.Background()))
			defer cancel()
			retainErrorDetailsContext(ctx, []byte("stale"), nil)
			body := &summaryPageAuditBody{reader: strings.NewReader(page)}
			want := ErrDriveSummaryPageResponse
			switch mode {
			case "cancel-read":
				body.onRead, want = cancel, context.Canceled
			case "cancel-close":
				body.onClose, want = cancel, context.Canceled
				body.closeErr = errors.New("private close detail")
			case "close-error":
				body.closeErr = errors.New("private close detail")
			case "read-error":
				reader, writer := io.Pipe()
				defer reader.Close()
				if err := writer.CloseWithError(errors.New("private read detail")); err != nil {
					t.Fatal("pipe setup")
				}
				body.reader = reader
			case "empty-reads":
				body.noAdvance = true
			}
			calls := 0
			c := summaryPageClient(func(req *http.Request) (*http.Response, error) {
				calls++
				r := summaryPageResponse(req, page)
				r.Body = body
				return r, nil
			}, NewTokenCredentialsProvider("synthetic"))
			v, r, err := c.Drives.ListSummaryPage(ctx, nil)
			if !errors.Is(err, want) || errors.Unwrap(err) != nil || v != nil || r != nil || calls != 1 || body.closed != 1 {
				t.Fatal("body failure lost or retried")
			}
			if ErrorDetailsFromContext(ctx) != nil || body.noAdvance && body.read != 100 {
				t.Fatal("stale error details or wrong no-progress boundary")
			}
		})
	}
}

func TestDriveSummaryPageAuditRedirectAndHTTPStatus(t *testing.T) {
	for _, code := range []int{201, 204, 301, 302, 303, 307, 308, 400, 401, 403, 404, 409, 429, 500, 502, 503, 504} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			ctx := WithErrorDetails(context.Background())
			body := &summaryPageAuditBody{reader: strings.NewReader("private body")}
			calls := 0
			c := summaryPageClient(func(req *http.Request) (*http.Response, error) {
				calls++
				r := summaryPageResponse(req, "private body")
				r.StatusCode, r.Body = code, body
				r.Header.Set("Location", "/elsewhere/")
				r.Header.Set("Set-Cookie", "private")
				r.Header.Set(headerRequestID, "safe-id")
				return r, nil
			}, NewTokenCredentialsProvider("synthetic"))
			v, r, err := c.Drives.ListSummaryPage(ctx, nil)
			if v != nil || calls != 1 || body.closed != 1 || body.read != 0 || ErrorDetailsFromContext(ctx) != nil {
				t.Fatal("unexpected body capture, dispatch or closure")
			}
			if code >= 300 && code < 400 {
				if !errors.Is(err, ErrDriveSummaryPageRedirect) || r != nil {
					t.Fatal("redirect should fail before any second dispatch")
				}
				return
			}
			if !errors.Is(err, ErrDriveSummaryPageResponse) || r == nil || r.StatusCode != code || r.RequestID != "safe-id" {
				t.Fatal("missing sanitized status")
			}
			if r.Request != nil || r.Body != nil || r.Meta != nil || len(r.Header) != 1 || r.Header.Get(headerRequestID) != "safe-id" {
				t.Fatal("unexpected response exposure")
			}
		})
	}
}

func TestDriveSummaryPageAuditStrictJSON(t *testing.T) {
	const page = `{"meta":{},"objects":[]}`
	for name, input := range map[string]string{
		"root-case":        `{"Meta":{},"objects":[]}`,
		"array-case":       `{"meta":{},"Objects":[]}`,
		"numeric-row":      `{"meta":{},"objects":[1]}`,
		"array-row":        `{"meta":{},"objects":[[]]}`,
		"adjacent-roots":   page + page,
		"escaped-envelope": `{"meta":{},"m\u0065ta":{},"objects":[]}`,
		"escaped-member":   `{"meta":{},"objects":[{"k":0,"\u006b":1}]}`,
		"invalid-utf8":     `{"meta":{},"objects":[],"x":"` + string([]byte{0xff}) + `"}`,
		"surrogate-key":    `{"meta":{"\uDC00":0},"objects":[]}`,
		"surrogate-pair":   `{"meta":{},"objects":[{"x":"\uD800\u0061"}]}`,
		"deep":             `{"meta":{},"objects":[],"x":` + strings.Repeat("[", 70) + "0" + strings.Repeat("]", 70) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := decodeDriveSummaryPage([]byte(input))
			if !errors.Is(err, ErrDriveSummaryPageResponse) || v != nil {
				t.Fatal("invalid page accepted")
			}
		})
	}
}

func TestDriveSummaryPageAuditIndependentCalls(t *testing.T) {
	const page = `{"meta":{"next":"/elsewhere/"},"objects":[{"opaque":null}],"future":false}`
	calls := 0
	c := summaryPageClient(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 2 || r.URL.Path != "/api/2.0/drives/" {
			t.Fatal("unexpected traversal")
		}
		return summaryPageResponse(r, page), nil
	}, NewTokenCredentialsProvider("synthetic"))
	a, _, err := c.Drives.ListSummaryPage(context.Background(), nil)
	if err != nil || a == nil || calls != 1 {
		t.Fatal("first page")
	}
	b, _, err := c.Drives.ListSummaryPage(context.Background(), nil)
	if err != nil || b == nil || calls != 2 {
		t.Fatal("second page")
	}
	for _, key := range []string{"meta", "objects", "future"} {
		if len((*a)[key]) == 0 || len((*b)[key]) == 0 {
			t.Fatal("missing raw field")
		}
		before := string((*b)[key])
		(*a)[key][0] = '!'
		if string((*b)[key]) != before {
			t.Fatal("separate pages share storage")
		}
	}
}
