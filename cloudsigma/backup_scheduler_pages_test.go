package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBackupSchedulerPageRoutesAndQuery(t *testing.T) {
	for _, tc := range []struct {
		detail        bool
		kind          string
		limit, offset *int
		want          string
	}{
		{false, "", nil, nil, "/api/2.0/backupschedulers/"},
		{false, "backup", nil, nil, "/api/2.0/backupschedulers/?type=backup"},
		{true, "snapshot", nil, nil, "/api/2.0/backupschedulers/detail/?type=snapshot"},
		{false, "migration", pageInt(0), pageInt(3), "/api/2.0/backupschedulers/?limit=0&offset=3&type=migration"},
		{true, "dr", pageInt(4), pageInt(0), "/api/2.0/backupschedulers/detail/?limit=4&offset=0&type=dr"},
	} {
		calls := 0
		c := pageClient(func(r *http.Request) (*http.Response, error) {
			calls++
			if got := r.URL.RequestURI(); got != tc.want {
				t.Errorf("request URI mismatch")
			}
			return pageResponse(200, `{"meta":{"limit":7,"offset":11,"total_count":19},"objects":[{"id":"x","future":null,"flag":false,"count":999999999999999999999}]}`), nil
		})
		o := &BackupSchedulerPageOptions{Type: tc.kind, Limit: tc.limit, Offset: tc.offset}
		var got []BackupScheduler
		var resp *Response
		var err error
		if tc.detail {
			got, resp, err = c.BackupSchedulers.ListDetailPage(context.Background(), o)
		} else {
			got, resp, err = c.BackupSchedulers.ListPage(context.Background(), o)
		}
		if err != nil || len(got) != 1 || resp == nil || resp.Meta == nil || resp.Meta.Limit != 7 || resp.Meta.Offset != 11 || resp.Meta.TotalCount != 19 || string(got[0]["future"]) != "null" || string(got[0]["flag"]) != "false" || string(got[0]["count"]) != "999999999999999999999" || calls != 1 {
			t.Fatalf("page metadata/objects assertion failed")
		}
	}
}

func TestBackupSchedulerPageLegacyZeroAndNewOmission(t *testing.T) {
	calls := 0
	c := pageClient(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 && r.URL.Query().Get("limit") != "0" {
			t.Errorf("legacy zero limit assertion failed")
		}
		if calls == 2 && r.URL.Query().Has("limit") {
			t.Errorf("new nil limit omission assertion failed")
		}
		return pageResponse(200, `{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}`), nil
	})
	if _, _, err := c.BackupSchedulers.List(context.Background(), &BackupSchedulerListOptions{}); err != nil {
		t.Fatal(err)
	}
	got, _, err := c.BackupSchedulers.ListPage(context.Background(), nil)
	if err != nil || got == nil || len(got) != 0 || calls != 2 {
		t.Fatalf("empty page assertion failed")
	}
}

func TestBackupSchedulerPageValidationAndTypeChoices(t *testing.T) {
	calls := 0
	c := pageClient(func(*http.Request) (*http.Response, error) {
		calls++
		return pageResponse(200, `{"meta":{"limit":1,"offset":0,"total_count":0},"objects":[]}`), nil
	})
	for _, kind := range []string{"backup", "migration", "dr", "snapshot"} {
		if _, _, err := c.BackupSchedulers.ListPage(context.Background(), &BackupSchedulerPageOptions{Type: kind}); err != nil {
			t.Fatalf("valid type assertion failed")
		}
	}
	for _, o := range []*BackupSchedulerPageOptions{{Type: "bad"}, {Type: "backup&foo=bar"}, {Limit: pageInt(-1)}, {Offset: pageInt(-1)}} {
		before := calls
		if _, _, err := c.BackupSchedulers.ListPage(context.Background(), o); err != ErrBackupSchedulerPageInvalid || calls != before {
			t.Fatalf("invalid options reached transport")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := calls
	if _, _, err := c.BackupSchedulers.ListPage(ctx, nil); err != context.Canceled || calls != before {
		t.Fatalf("canceled request reached transport")
	}
	var nilCtx context.Context
	provider := &pageCountingCredentials{}
	prevalidation := NewClient(provider, WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: availabilityWire(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid context reached transport")
		return nil, nil
	})}))
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{{nilCtx, ErrEmptyArgument}, {ctx, context.Canceled}} {
		if _, _, err := prevalidation.BackupSchedulers.ListPage(tc.ctx, nil); err != tc.want {
			t.Fatal("context prevalidation failed")
		}
	}
	if provider.calls != 0 {
		t.Fatal("context prevalidation retrieved credentials")
	}
}

func TestBackupSchedulerPageStrictMetadataAndEnvelope(t *testing.T) {
	for _, body := range []string{
		`{"meta":{"limit":1,"offset":0},"objects":[]}`,
		`{"meta":{"limit":1.0,"offset":0,"total_count":1},"objects":[]}`,
		`{"meta":{"limit":1,"offset":0,"total_count":1},"meta":{"limit":1,"offset":0,"total_count":1},"objects":[]}`,
		`{"meta":{"Limit":1,"offset":0,"total_count":1},"objects":[]}`,
		`{"meta":{"limit":999999999999999999999999,"offset":0,"total_count":1},"objects":[]}`,
		`{"meta":{"limit":1,"offset":0,"total_count":1},"objects":[null]}`,
		`{"meta":{"limit":1,"offset":0,"total_count":1},"objects":[{"a":1,"a":2}]}`,
		`{"meta":{"limit":1,"offset":0,"total_count":1},"objects":[{"a":"\ud800"}]}`,
		`{"meta":{"limit":1,"offset":0,"total_count":1},"objects":null}`,
	} {
		if _, _, err := decodeBackupSchedulerPage([]byte(body)); err == nil {
			t.Errorf("accepted malformed envelope")
		}
	}
	rows := strings.Repeat(`{"id":"x"},`, backupSchedulerPageMaxObjects+1)
	body := `{"meta":{"limit":1,"offset":0,"total_count":1},"objects":[` + strings.TrimSuffix(rows, ",") + `]}`
	if _, _, err := decodeBackupSchedulerPage([]byte(body)); err == nil {
		t.Error("accepted object cap overflow")
	}
}

func TestBackupSchedulerPageRejectsInvalidMediaType(t *testing.T) {
	c := pageClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader(`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}`))}, nil
	})
	if _, _, err := c.BackupSchedulers.ListPage(context.Background(), nil); err != ErrBackupSchedulerPageResponse {
		t.Fatal("invalid media type was accepted")
	}
}

func TestBackupSchedulerPageTransportErrorsAreSafe(t *testing.T) {
	calls := 0
	c := pageClient(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("synthetic secret diagnostic")
	})
	_, _, err := c.BackupSchedulers.ListPage(context.Background(), nil)
	if err != ErrBackupSchedulerPageTransport || strings.Contains(err.Error(), "synthetic secret") {
		t.Fatal("transport diagnostic was not sanitized")
	}
	if calls != 1 {
		t.Fatalf("transport call count assertion failed")
	}
	c = pageClient(func(*http.Request) (*http.Response, error) { return nil, pageTimeoutError{} })
	_, _, err = c.BackupSchedulers.ListPage(context.Background(), nil)
	var timeout interface{ Timeout() bool }
	if !errors.As(err, &timeout) || !timeout.Timeout() || err.Error() != "backup scheduler page request timed out" {
		t.Fatal("timeout class was not preserved safely")
	}
}

type pageTimeoutError struct{}

func (pageTimeoutError) Error() string   { return "synthetic private timeout detail" }
func (pageTimeoutError) Timeout() bool   { return true }
func (pageTimeoutError) Temporary() bool { return false }

func TestBackupSchedulerPageSnapshotsOptionsBeforeCredentials(t *testing.T) {
	limit, offset := 2, 4
	options := &BackupSchedulerPageOptions{Type: "backup", Limit: &limit, Offset: &offset}
	provider := &pageMutatingCredentials{mutate: func() { options.Type = "bad"; limit = -10; offset = -10 }}
	c := NewClient(provider, WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: availabilityWire(func(r *http.Request) (*http.Response, error) {
		if r.URL.RequestURI() != "/api/2.0/backupschedulers/?limit=2&offset=4&type=backup" {
			t.Errorf("option snapshot assertion failed")
		}
		return pageResponse(200, `{"meta":{"limit":1,"offset":0,"total_count":0},"objects":[]}`), nil
	})}))
	if _, _, err := c.BackupSchedulers.ListPage(context.Background(), options); err != nil {
		t.Fatal("page request failed")
	}
}

func TestBackupSchedulerPageClosesBodiesAndRefusesRedirect(t *testing.T) {
	closed := 0
	body := &pageCloseBody{Reader: strings.NewReader(`{"meta":{"limit":0,"offset":0,"total_count":0},"objects":[]}`), closed: &closed}
	c := pageClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: body}, nil
	})
	if _, _, err := c.BackupSchedulers.ListPage(context.Background(), nil); err != nil || closed != 1 {
		t.Fatal("successful body not closed exactly once")
	}
	redirectClosed := 0
	c = pageClient(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://elsewhere.invalid/"}, "Content-Type": []string{"application/json"}}, Body: &pageCloseBody{Reader: strings.NewReader("x"), closed: &redirectClosed}, Request: r}, nil
	})
	if _, _, err := c.BackupSchedulers.ListPage(context.Background(), nil); err != ErrBackupSchedulerPageRedirect || redirectClosed != 1 {
		t.Fatal("redirect was not refused and closed")
	}
}

type pageCountingCredentials struct{ calls int }

func (p *pageCountingCredentials) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type pageMutatingCredentials struct{ mutate func() }

func (p *pageMutatingCredentials) Retrieve() (Credentials, error) {
	p.mutate()
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type pageCloseBody struct {
	io.Reader
	closed *int
}

func (b *pageCloseBody) Close() error { *b.closed++; return nil }

func pageInt(n int) *int { return &n }
func pageClient(rt availabilityWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: rt}))
}
func pageResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}
