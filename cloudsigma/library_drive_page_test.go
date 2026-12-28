package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type libraryDrivePageWire struct {
	t          *testing.T
	path, body string
	calls      int
	code       int
}

func (w *libraryDrivePageWire) RoundTrip(q *http.Request) (*http.Response, error) {
	w.calls++
	if q.Method != http.MethodGet || q.URL.RequestURI() != w.path || q.Body != nil || q.ContentLength != 0 || q.GetBody != nil || q.URL.Scheme != "https" || q.URL.Host != "example.invalid" || q.Header.Get("Authorization") != "Bearer synthetic" || q.Header.Get("Accept-Encoding") != "identity" {
		w.t.Fatal("unexpected request shape")
	}
	return &http.Response{StatusCode: w.code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(w.body)), Request: q}, nil
}
func libraryDrivePageClient(w *libraryDrivePageWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: w}))
}

func TestLibraryDrivePageWireAndMeta(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		options     *LibraryDrivePageOptions
	}{{"omitted", "", nil}, {"literal-zero", "?limit=0&offset=0", &LibraryDrivePageOptions{Limit: ptrIntPage(0), Offset: ptrIntPage(0)}}, {"page", "?limit=5", &LibraryDrivePageOptions{Limit: ptrIntPage(5)}}} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"meta":{"limit":5,"offset":0,"total_count":158},"objects":[{"name":"synthetic"}]}`
			w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/" + tc.query, body: body, code: 200}
			p, r, e := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), tc.options)
			if e != nil || r == nil || r.Meta == nil || p == nil || *r.Meta != (Meta{Limit: 5, Offset: 0, TotalCount: 158}) || string(p.Bytes()) != body || w.calls != 1 {
				t.Fatal("page result")
			}
		})
	}
}
func ptrIntPage(n int) *int { return &n }

func TestLibraryDrivePageRejectsBadEnvelopeAndOptions(t *testing.T) {
	for _, body := range []string{`null`, `[]`, `{}`, `{"meta":{"limit":1,"offset":0,"total_count":2},"objects":[null]}`, `{"meta":{"limit":1,"limit":2,"offset":0,"total_count":2},"objects":[]}`, `{"meta":{"limit":-1,"offset":0,"total_count":2},"objects":[]}`, `{"meta":{"limit":1,"offset":0,"total_count":2},"objects":[],"objects":[]}`, `{"meta":{"limit":1,"offset":0,"total_count":2},"objects":[],"bad":"\ud800"}`} {
		w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/", body: body, code: 200}
		p, _, e := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), nil)
		if p != nil || e == nil {
			t.Fatal("accepted invalid envelope")
		}
	}
	w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/", body: `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}`, code: 200}
	c := libraryDrivePageClient(w)
	for _, opts := range []*LibraryDrivePageOptions{{Limit: ptrIntPage(-1)}, {Offset: ptrIntPage(-1)}} {
		if _, _, e := c.LibraryDrives.ListRawPage(context.Background(), opts); !errors.Is(e, ErrLibraryDrivePageInvalid) {
			t.Fatal("negative options")
		}
	}
	if w.calls != 0 {
		t.Fatal("invalid request reached transport")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e := c.LibraryDrives.ListRawPage(ctx, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("cancel")
	}
}

func TestLibraryDrivePageBytesArePrivateAndFormattingRedacted(t *testing.T) {
	body := `{"meta":{"limit":1,"offset":0,"total_count":1},"objects":[{"secret":"SYNTHETIC_CANARY"}]}`
	w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/", body: body, code: 200}
	p, _, e := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), nil)
	if e != nil {
		t.Fatal("page")
	}
	b := p.Bytes()
	if len(b) != len(body) {
		t.Fatal("missing page bytes")
	}
	b[0] = 'X'
	if string(p.Bytes()) != body {
		t.Fatal("aliasing")
	}
	for _, s := range []string{fmt.Sprint(p), fmt.Sprintf("%#v", p), fmt.Sprintf("%999q", p)} {
		if strings.Contains(s, "SYNTHETIC_CANARY") {
			t.Fatal("format leak")
		}
	}
	j, e := json.Marshal(p)
	if e != nil || strings.Contains(string(j), "SYNTHETIC_CANARY") {
		t.Fatal("json leak")
	}
}

// https://docs.cloudsigma.com/en/latest/libdrives.html#listing pre:1 and pre:2
// The listing contains five rows. Keep the key inventory separate from the
// synthetic values so an accidental omission cannot update the assertion.
func TestLibraryDrivePageGuideListingShape(t *testing.T) {
	keys := strings.Fields("affinities allow_multimount arch category description distribution favourite image_type install_notes jobs licenses media meta mounted_on name os owner paid resource_uri size status storage_type tags url uuid version")
	const row = `{"affinities":[],"allow_multimount":false,"arch":"synthetic","category":%s,"description":"example","distribution":%s,"favourite":false,"image_type":"synthetic","install_notes":"","jobs":[],"licenses":%s,"media":"disk","meta":{},"mounted_on":[],"name":"row-%d","os":"example","owner":null,"paid":false,"resource_uri":"/synthetic/%d/","size":31,"status":"ready","storage_type":null,"tags":[],"url":"https://example.invalid/","uuid":"row-%d","version":%s}`
	const license = `{"amount":1,"license":{"burstable":false,"long_name":"Synthetic %d","name":"license-%d","resource_uri":"/licenses/%d/","type":"synthetic","user_metric":"unit"},"user":null}`
	var rows []string
	for i := 0; i < 5; i++ {
		category, distribution, version, licenses := `["one"]`, `null`, `null`, `[]`
		if i < 2 {
			category, distribution, version = `["one","two","three"]`, `"synthetic"`, `"v1"`
		}
		if i == 4 {
			licenses = "[" + fmt.Sprintf(license, 1, 1, 1) + "," + fmt.Sprintf(license, 2, 2, 2) + "]"
		}
		rows = append(rows, fmt.Sprintf(row, category, distribution, licenses, i, i, i, version))
	}
	body := `{"meta":{"limit":5,"offset":0,"total_count":158},"objects":[` + strings.Join(rows, ",") + "]}"
	w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/?limit=5", body: body, code: 200}
	p, r, err := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), &LibraryDrivePageOptions{Limit: ptrIntPage(5)})
	if err != nil || p == nil || r == nil || r.Meta == nil || *r.Meta != (Meta{Limit: 5, Offset: 0, TotalCount: 158}) || string(p.Bytes()) != body || w.calls != 1 {
		t.Fatal("fixture fidelity")
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(p.Bytes(), &root) != nil || len(root) != 2 {
		t.Fatal("envelope")
	}
	var got []map[string]json.RawMessage
	if json.Unmarshal(root["objects"], &got) != nil || len(got) != 5 {
		t.Fatal("rows")
	}
	for i, m := range got {
		if len(m) != 26 || len(keys) != 26 {
			t.Fatal("documented key count")
		}
		for _, k := range keys {
			if _, ok := m[k]; !ok {
				t.Fatal("missing documented key")
			}
		}
		if string(m["uuid"]) != fmt.Sprintf(`"row-%d"`, i) || string(m["owner"]) != "null" || string(m["storage_type"]) != "null" {
			t.Fatal("row order or nullable member")
		}
		for _, k := range []string{"distribution", "version"} {
			if (string(m[k]) == "null") != (i >= 2) {
				t.Fatal("unexpected nullable string")
			}
		}
		var categories []string
		if json.Unmarshal(m["category"], &categories) != nil || len(categories) != []int{3, 3, 1, 1, 1}[i] {
			t.Fatal("category shape")
		}
		var licenses []map[string]json.RawMessage
		if json.Unmarshal(m["licenses"], &licenses) != nil || len(licenses) != []int{0, 0, 0, 0, 2}[i] {
			t.Fatal("licenses")
		}
		for j, l := range licenses {
			if len(l) != 3 || string(l["amount"]) != "1" || string(l["user"]) != "null" {
				t.Fatal("license nesting")
			}
			var def map[string]json.RawMessage
			if json.Unmarshal(l["license"], &def) != nil || len(def) != 6 || string(def["name"]) != fmt.Sprintf(`"license-%d"`, j+1) || string(def["burstable"]) != "false" {
				t.Fatal("definition nesting")
			}
			for _, k := range []string{"long_name", "name", "resource_uri", "type", "user_metric"} {
				if len(def[k]) < 2 || def[k][0] != '"' {
					t.Fatal("license member type")
				}
			}
		}
	}
}

const libraryPageEmpty = `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}`

type libraryPageCredentials struct {
	calls  int
	before func()
	err    error
}

func (p *libraryPageCredentials) Retrieve() (Credentials, error) {
	p.calls++
	if p.before != nil {
		p.before()
	}
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, p.err
}
func libraryPageWithCredentials(p CredentialsProvider, rt http.RoundTripper) *Client {
	return NewClient(p, WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: rt}))
}

func TestLibraryDrivePageBeforeCredentials(t *testing.T) {
	creds := &libraryPageCredentials{}
	wire := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/?limit=7&offset=11", body: libraryPageEmpty, code: 200}
	c := libraryPageWithCredentials(creds, wire)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer stop()
	var empty context.Context
	for _, tc := range []struct {
		ctx  context.Context
		opts *LibraryDrivePageOptions
		want error
	}{
		{empty, nil, ErrEmptyArgument}, {ctx, nil, context.Canceled}, {expired, nil, context.DeadlineExceeded},
		{context.Background(), &LibraryDrivePageOptions{Limit: ptrIntPage(-1)}, ErrLibraryDrivePageInvalid},
		{context.Background(), &LibraryDrivePageOptions{Offset: ptrIntPage(-2)}, ErrLibraryDrivePageInvalid},
	} {
		if p, r, e := c.LibraryDrives.ListRawPage(tc.ctx, tc.opts); p != nil || r != nil || e != tc.want {
			t.Fatal("prevalidation result")
		}
	}
	if creds.calls != 0 || wire.calls != 0 {
		t.Fatal("invalid call had side effects")
	}
	limit, offset := 7, 11
	opts := &LibraryDrivePageOptions{Limit: &limit, Offset: &offset}
	creds.before = func() { limit, offset = -1, -2; opts.Limit, opts.Offset = nil, nil }
	p, _, err := c.LibraryDrives.ListRawPage(context.Background(), opts)
	if err != nil || p == nil || creds.calls != 1 || wire.calls != 1 {
		t.Fatal("pagination snapshot")
	}
}

func TestLibraryDrivePageRejectsAmbiguousMetadata(t *testing.T) {
	const open = `{"meta":{"limit":`
	const closeMeta = `,"offset":0,"total_count":0},"objects":[]}`
	for _, v := range []string{`"1"`, `"0"`, `null`, `false`, `1e1`, `1.0`, `-1`, `18446744073709551616`, `[]`, `{}`} {
		if _, ok := libraryDrivePageValidate([]byte(open + v + closeMeta)); ok {
			t.Fatal("invalid metadata type or range accepted")
		}
	}
	for _, v := range []string{
		`{"meta":{"limit":0,"offset":0},"objects":[]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0,"LIMIT":1},"objects":[]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[],"Objects":[{}]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[],"META":{}}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[{"nested":{"k":1,"\u006b":2}}]}`,
		`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[false]}`,
		libraryPageEmpty + ` {}`, strings.Replace(libraryPageEmpty, "objects", "\xff", 1),
	} {
		if _, ok := libraryDrivePageValidate([]byte(v)); ok {
			t.Fatal("ambiguous or malformed page accepted")
		}
	}
	max := strconv.FormatUint(uint64(^uint(0)>>1), 10)
	if _, ok := libraryDrivePageValidate([]byte(open + max + closeMeta)); !ok {
		t.Fatal("native integer boundary")
	}
}

func TestLibraryDrivePageBounds(t *testing.T) {
	const prefix = `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[`
	for _, n := range []int{4096, 4097} {
		body := prefix + strings.Repeat("{},", n-1) + "{}]}"
		if _, ok := libraryDrivePageValidate([]byte(body)); ok != (n == 4096) {
			t.Fatal("row cap")
		}
	}
	for _, n := range []int{driveAvoidMaxResponse, driveAvoidMaxResponse + 1} {
		body := libraryPageEmpty + strings.Repeat(" ", n-len(libraryPageEmpty))
		w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/", body: body, code: 200}
		p, _, err := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), nil)
		if n == driveAvoidMaxResponse {
			if err != nil || p == nil || len(p.Bytes()) != n {
				t.Fatal("byte limit rejected")
			}
		} else if p != nil || err != ErrLibraryDrivePageResponse {
			t.Fatal("excess bytes accepted")
		}
	}
}

type libraryPageBody struct {
	io.Reader
	closes int
	after  func()
	err    error
}

func (b *libraryPageBody) Close() error {
	b.closes++
	if b.after != nil {
		b.after()
	}
	return b.err
}

func TestLibraryDrivePageClosesEveryResponse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		media  string
		want   error
	}{
		{"success", 200, "application/json", nil}, {"redirect", 302, "application/json", ErrLibraryDrivePageRedirect},
		{"status", 401, "application/json", ErrLibraryDrivePageResponse}, {"media", 200, "text/html", ErrLibraryDrivePageResponse},
		{"cancel-close", 200, "application/json", context.Canceled}, {"failed-close", 200, "application/json", ErrLibraryDrivePageResponse},
		{"length", 200, "application/json", ErrLibraryDrivePageResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := &libraryPageBody{Reader: strings.NewReader(libraryPageEmpty)}
			if tc.name == "cancel-close" {
				body.after = cancel
			}
			if tc.name == "failed-close" {
				body.err = errors.New("PRIVATE-CLOSE")
			}
			calls := 0
			c := libraryPageWithCredentials(&libraryPageCredentials{}, availabilityWire(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls != 1 {
					t.Fatal("follow-up request")
				}
				header := http.Header{"Content-Type": {tc.media}, "Location": {"https://redirect.invalid/PRIVATE"}, "Set-Cookie": {"PRIVATE"}}
				if tc.name == "length" {
					header.Set("Content-Length", "1")
				}
				return &http.Response{StatusCode: tc.status, Header: header, Body: body, Request: req}, nil
			}))
			p, r, err := c.LibraryDrives.ListRawPage(ctx, nil)
			if err != tc.want || calls != 1 || body.closes != 1 || (p == nil) != (err != nil) {
				t.Fatal("status, closure or failure mapping")
			}
			if r != nil && (r.Request != nil || r.Body != nil || r.Header.Get("Set-Cookie") != "" || r.Header.Get("Location") != "") {
				t.Fatal("response retained transport data")
			}
		})
	}
}

type libraryPageTimeoutProbe struct{}

func (libraryPageTimeoutProbe) Error() string   { return "PRIVATE-TIMEOUT" }
func (libraryPageTimeoutProbe) Timeout() bool   { return true }
func (libraryPageTimeoutProbe) Temporary() bool { return false }

func TestLibraryDrivePageSanitizesFailures(t *testing.T) {
	for _, tc := range []struct {
		credential bool
		cause      error
		want       error
	}{
		{true, errors.New("PRIVATE-CREDENTIAL"), ErrLibraryDrivePageInvalid},
		{false, errors.New("PRIVATE-TRANSPORT"), ErrLibraryDrivePageTransport},
		{true, libraryPageTimeoutProbe{}, libraryDrivePageTimeout{}}, {false, libraryPageTimeoutProbe{}, libraryDrivePageTimeout{}},
		{false, context.DeadlineExceeded, context.DeadlineExceeded}, {false, context.Canceled, context.Canceled},
	} {
		creds := &libraryPageCredentials{}
		if tc.credential {
			creds.err = tc.cause
		}
		calls := 0
		c := libraryPageWithCredentials(creds, availabilityWire(func(*http.Request) (*http.Response, error) { calls++; return nil, tc.cause }))
		p, r, err := c.LibraryDrives.ListRawPage(context.Background(), nil)
		if p != nil || r != nil || err != tc.want || creds.calls != 1 || calls > 1 || (calls == 0) != tc.credential || errors.Unwrap(err) != nil {
			t.Fatal("unexpected failure class")
		}
		if strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), "invalid/") {
			t.Fatal("private failure detail exposed")
		}
	}
}

func TestLibraryDrivePageSensitiveExtensions(t *testing.T) {
	const payload = ` {"meta":{"limit":1,"offset":0,"total_count":1,"extension":true},"objects":[{"default_pass":"SYNTHETIC_CANARY","ext":{"counter":9007199254740993,"value":null,"amount":1.500},"literal":"\\ud800"}],"unknown":false} `
	w := &libraryDrivePageWire{t: t, path: "/api/2.0/libdrives/", body: payload, code: 200}
	p, _, err := libraryDrivePageClient(w).LibraryDrives.ListRawPage(context.Background(), nil)
	if err != nil || p == nil || string(p.Bytes()) != payload {
		t.Fatal("unknown or raw values lost")
	}
	var nilPage *LibraryDrivePage
	var zero LibraryDrivePage
	if nilPage.Bytes() != nil || zero.Bytes() != nil {
		t.Fatal("empty page bytes")
	}
	type embedded struct{ nested LibraryDrivePage }
	for _, value := range []any{p, *p, embedded{nested: *p}, []LibraryDrivePage{*p}, struct{ P *LibraryDrivePage }{p}} {
		for _, format := range []string{"%s", "%q", "%+v", "%#v", "%x", "%d", "%c", "%b"} {
			text := fmt.Sprintf(format, value)
			if strings.Contains(text, "SYNTHETIC_CANARY") || strings.Contains(text, "default_pass") || strings.Contains(text, "9007199254740993") {
				t.Fatal("nested formatting exposed payload")
			}
		}
		b, err := json.Marshal(value)
		if err != nil || strings.Contains(string(b), "CANARY") {
			t.Fatal("JSON retained payload")
		}
	}
	if b, err := json.Marshal(p); err != nil || string(b) != `"LibraryDrivePage[redacted]"` {
		t.Fatal("implicit JSON not redacted")
	}
}
