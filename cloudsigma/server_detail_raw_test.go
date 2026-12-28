package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type serverRawRT func(*http.Request) (*http.Response, error)

func (f serverRawRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestServerDetailRawExample(t *testing.T) {
	const id = "synthetic-server-1"
	const body = `{
  "context": true,
  "cpu": 4,
  "cpu_model": null,
  "cpu_type": "synthetic",
  "cpus_instead_of_cores": false,
  "drives": [
    {
      "boot_order": 1,
      "dev_channel": "0:0",
      "device": "virtio",
      "drive": {
        "resource_uri": "/drives/synthetic-drive/",
        "uuid": "synthetic-drive"
      },
      "runtime": {
        "io": {
          "bytes_read": 9007199254740993,
          "bytes_written": 17,
          "count_flush": 2,
          "count_read": 3,
          "count_written": 4,
          "total_time_ns_flush": 5,
          "total_time_ns_read": 6,
          "total_time_ns_write": 7
        }
      }
    }
  ],
  "enable_numa": false,
  "grantees": [],
  "hv_relaxed": true,
  "hv_tsc": false,
  "hypervisor": "synthetic-hv",
  "jobs": [],
  "mem": 8192,
  "meta": {},
  "name": "synthetic",
  "nics": [
    {
      "boot_order": null,
      "ip_v4_conf": {
        "conf": "dhcp",
        "ip": null
      },
      "ip_v6_conf": null,
      "mac": "02:00:00:00:00:01",
      "model": "synthetic-nic",
      "runtime": {
        "interface_type": "virtio",
        "io": {
          "bytes_recv": 11,
          "bytes_sent": 12,
          "packets_recv": 13,
          "packets_sent": 14
        },
        "ip_v4": {
          "resource_uri": "/ips/synthetic-ip/",
          "uuid": "synthetic-ip"
        },
        "ip_v6": null
      },
      "vlan": null
    }
  ],
  "owner": {
    "resource_uri": "/users/synthetic-owner/",
    "uuid": "synthetic-owner"
  },
  "permissions": [],
  "pubkeys": [],
  "requirements": [],
  "resource_uri": "/servers/synthetic-server-1/",
  "runtime": {
    "active_since": "synthetic-time",
    "nics": [
      {
        "interface_type": "virtio",
        "io": {
          "bytes_recv": 21,
          "bytes_sent": 22,
          "packets_recv": 23,
          "packets_sent": 24
        },
        "ip_v4": {
          "resource_uri": "/ips/synthetic-runtime-ip/",
          "uuid": "synthetic-runtime-ip"
        },
        "ip_v6": null,
        "mac": "02:00:00:00:00:02"
      }
    ]
  },
  "smp": 2,
  "status": "running-synthetic",
  "tags": [],
  "uuid": "synthetic-server-1",
  "vnc_password": "SYNTHETIC-SECRET-MARKER"
}`
	calls := 0
	hc := &http.Client{Transport: serverRawRT(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.Path != "/api/servers/"+id+"/" || r.URL.RawQuery != "" ||
			r.Body != nil || r.GetBody != nil || r.ContentLength != 0 || r.Header.Get("Accept-Encoding") != "identity" ||
			r.URL.Scheme != "https" || r.URL.Host != "example.invalid" || r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatal("unexpected request shape")
		}
		return &http.Response{
			StatusCode: http.StatusOK, ContentLength: int64(len(body)),
			Header: http.Header{"Content-Length": {strconv.Itoa(len(body))}, "Content-Type": {"application/json"}},
			Body:   io.NopCloser(strings.NewReader(body)), Request: r,
		}, nil
	})}
	c := NewClient(NewTokenCredentialsProvider("synthetic-token"), WithEndpoint("https://example.invalid/api/"), WithHTTPClient(hc))
	got, resp, err := c.Servers.GetRaw(context.Background(), id)
	if err != nil || got == nil || resp == nil || resp.StatusCode != http.StatusOK || calls != 1 {
		t.Fatalf("read failed: response-present=%t calls=%d error-present=%t", resp != nil, calls, err != nil)
	}
	if string(got.Bytes()) != body {
		t.Fatal("raw bytes differ")
	}
	first := got.Bytes()
	first[0] = '!'
	if string(got.Bytes()) != body {
		t.Fatal("Bytes did not return an independent copy")
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(got.Bytes(), &root); err != nil {
		t.Fatal("could not decode the synthetic example")
	}
	rootKeys := []string{"context", "cpu", "cpu_model", "cpu_type", "cpus_instead_of_cores", "drives", "enable_numa", "grantees", "hv_relaxed", "hv_tsc", "hypervisor", "jobs", "mem", "meta", "name", "nics", "owner", "permissions", "pubkeys", "requirements", "resource_uri", "runtime", "smp", "status", "tags", "uuid", "vnc_password"}
	if len(root) != len(rootKeys) {
		t.Fatal("unexpected top-level key count")
	}
	for _, key := range rootKeys {
		if _, ok := root[key]; !ok {
			t.Fatal("missing expected top-level key")
		}
	}
	// Expected paths and values are independent literals, not decoded from
	// the fixture. Flatten only the bytes actually returned by the SDK.
	checks := map[string]string{
		"context":                                 "true",
		"cpu":                                     "4",
		"cpu_model":                               "null",
		"cpu_type":                                "\"synthetic\"",
		"cpus_instead_of_cores":                   "false",
		"drives":                                  "array",
		"drives[].boot_order":                     "1",
		"drives[].dev_channel":                    "\"0:0\"",
		"drives[].device":                         "\"virtio\"",
		"drives[].drive":                          "object",
		"drives[].drive.resource_uri":             "\"/drives/synthetic-drive/\"",
		"drives[].drive.uuid":                     "\"synthetic-drive\"",
		"drives[].runtime":                        "object",
		"drives[].runtime.io":                     "object",
		"drives[].runtime.io.bytes_read":          "9007199254740993",
		"drives[].runtime.io.bytes_written":       "17",
		"drives[].runtime.io.count_flush":         "2",
		"drives[].runtime.io.count_read":          "3",
		"drives[].runtime.io.count_written":       "4",
		"drives[].runtime.io.total_time_ns_flush": "5",
		"drives[].runtime.io.total_time_ns_read":  "6",
		"drives[].runtime.io.total_time_ns_write": "7",
		"enable_numa":                             "false",
		"grantees":                                "array",
		"hv_relaxed":                              "true",
		"hv_tsc":                                  "false",
		"hypervisor":                              "\"synthetic-hv\"",
		"jobs":                                    "array",
		"mem":                                     "8192",
		"meta":                                    "{}",
		"name":                                    "\"synthetic\"",
		"nics":                                    "array",
		"nics[].boot_order":                       "null",
		"nics[].ip_v4_conf":                       "object",
		"nics[].ip_v4_conf.conf":                  "\"dhcp\"",
		"nics[].ip_v4_conf.ip":                    "null",
		"nics[].ip_v6_conf":                       "null",
		"nics[].mac":                              "\"02:00:00:00:00:01\"",
		"nics[].model":                            "\"synthetic-nic\"",
		"nics[].runtime":                          "object",
		"nics[].runtime.interface_type":           "\"virtio\"",
		"nics[].runtime.io":                       "object",
		"nics[].runtime.io.bytes_recv":            "11",
		"nics[].runtime.io.bytes_sent":            "12",
		"nics[].runtime.io.packets_recv":          "13",
		"nics[].runtime.io.packets_sent":          "14",
		"nics[].runtime.ip_v4":                    "object",
		"nics[].runtime.ip_v4.resource_uri":       "\"/ips/synthetic-ip/\"",
		"nics[].runtime.ip_v4.uuid":               "\"synthetic-ip\"",
		"nics[].runtime.ip_v6":                    "null",
		"nics[].vlan":                             "null",
		"owner":                                   "object",
		"owner.resource_uri":                      "\"/users/synthetic-owner/\"",
		"owner.uuid":                              "\"synthetic-owner\"",
		"permissions":                             "array",
		"pubkeys":                                 "array",
		"requirements":                            "array",
		"resource_uri":                            "\"/servers/synthetic-server-1/\"",
		"runtime":                                 "object",
		"runtime.active_since":                    "\"synthetic-time\"",
		"runtime.nics":                            "array",
		"runtime.nics[].interface_type":           "\"virtio\"",
		"runtime.nics[].io":                       "object",
		"runtime.nics[].io.bytes_recv":            "21",
		"runtime.nics[].io.bytes_sent":            "22",
		"runtime.nics[].io.packets_recv":          "23",
		"runtime.nics[].io.packets_sent":          "24",
		"runtime.nics[].ip_v4":                    "object",
		"runtime.nics[].ip_v4.resource_uri":       "\"/ips/synthetic-runtime-ip/\"",
		"runtime.nics[].ip_v4.uuid":               "\"synthetic-runtime-ip\"",
		"runtime.nics[].ip_v6":                    "null",
		"runtime.nics[].mac":                      "\"02:00:00:00:00:02\"",
		"smp":                                     "2",
		"status":                                  "\"running-synthetic\"",
		"tags":                                    "array",
		"uuid":                                    "\"synthetic-server-1\"",
		"vnc_password":                            "\"SYNTHETIC-SECRET-MARKER\"",
	}
	observed := make(map[string]string)
	serverRawExampleFields(t, "", got.Bytes(), observed)
	if len(checks) != 77 || len(observed) != len(checks) {
		t.Fatal("unexpected number of documented field paths")
	}
	for key, want := range checks {
		if value, ok := observed[key]; !ok || value != want {
			t.Errorf("wrong or missing field: %s", key)
		}
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if s := fmt.Sprintf(verb, *got); s != "ServerRaw[redacted]" {
			t.Fatalf("value format leaked: %s", verb)
		}
		if s := fmt.Sprintf(verb, got); s != "ServerRaw[redacted]" {
			t.Fatalf("pointer format leaked: %s", verb)
		}
	}
	b, err := json.Marshal(*got)
	if err != nil || string(b) != `"ServerRaw[redacted]"` {
		t.Fatal("value JSON privacy")
	}
	b, err = json.Marshal(got)
	if err != nil || string(b) != `"ServerRaw[redacted]"` {
		t.Fatal("pointer JSON privacy")
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if s := fmt.Sprintf(verb, (*ServerRaw)(nil)); strings.Contains(s, "SYNTHETIC-SECRET-MARKER") {
			t.Fatal("nil pointer format leaked")
		}
	}
	if (*ServerRaw)(nil).Bytes() != nil {
		t.Fatal("nil Bytes")
	}
}

// The paired guide sample contains only empty arrays or a single object per
// array. Reject unexpected rows instead of letting one overwrite another.
func serverRawExampleFields(t *testing.T, path string, raw json.RawMessage, fields map[string]string) {
	t.Helper()
	value := strings.TrimSpace(string(raw))
	if len(value) == 0 {
		t.Fatal("empty field")
	}
	switch value[0] {
	case '{':
		var children map[string]json.RawMessage
		if json.Unmarshal(raw, &children) != nil {
			t.Fatal("invalid object in example")
		}
		if len(children) > 0 {
			value = "object"
		} else {
			value = "{}"
		}
		for name, child := range children {
			if path != "" {
				name = path + "." + name
			}
			serverRawExampleFields(t, name, child, fields)
		}
	case '[':
		var children []json.RawMessage
		if json.Unmarshal(raw, &children) != nil || len(children) > 1 {
			t.Fatal("invalid example array")
		}
		if len(children) == 1 {
			if path != "drives" && path != "nics" && path != "runtime.nics" {
				t.Fatal("expected empty array")
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal(children[0], &obj) != nil || len(obj) == 0 {
				t.Fatal("expected one object in array")
			}
			for name, child := range obj {
				serverRawExampleFields(t, path+"[]."+name, child, fields)
			}
		}
		value = "array"
	}
	if path != "" {
		if _, ok := fields[path]; ok {
			t.Fatal("duplicate example path")
		}
		fields[path] = value
	}
}

const serverRawSample = `{"uuid":"server_8","value":1.234567890123456789e25,"unknown":null,"vnc_password":"synthetic-private"}`

type serverRawCreds struct {
	n    int
	hook func()
	err  error
}

func (p *serverRawCreds) Retrieve() (Credentials, error) {
	p.n++
	if p.hook != nil {
		p.hook()
	}
	return Credentials{Source: TokenCredentialsName, Token: "synthetic-token"}, p.err
}

type serverRawBody struct {
	io.Reader
	reads, closes   int
	closeErr        error
	onRead, onClose func()
}

func (b *serverRawBody) Read(buf []byte) (int, error) {
	n, err := b.Reader.Read(buf)
	b.reads += n
	if b.onRead != nil {
		b.onRead()
	}
	return n, err
}

func (b *serverRawBody) Close() error {
	b.closes++
	if b.onClose != nil {
		b.onClose()
	}
	return b.closeErr
}

type serverRawProbe struct {
	creds  serverRawCreds
	body   serverRawBody
	reply  *http.Response
	err    error
	calls  int
	client *Client
}

func newServerRawProbe(t *testing.T, text string) *serverRawProbe {
	t.Helper()
	p := new(serverRawProbe)
	p.body.Reader = strings.NewReader(text)
	p.reply = &http.Response{StatusCode: 200, ContentLength: -1, Header: http.Header{
		"Content-Type": {"application/json; charset=utf-8"}, "X-Request-Id": {"safe-id"}, "Set-Cookie": {"private=synthetic-private"}}, Body: &p.body}
	hc := &http.Client{Transport: serverRawRT(func(r *http.Request) (*http.Response, error) {
		p.calls++
		if p.calls != 1 || r.Method != http.MethodGet || r.URL.String() != "https://unit.invalid:444/api/servers/server_8/" ||
			r.GetBody != nil || r.Body != nil || r.ContentLength != 0 || r.Header.Get("Accept-Encoding") != "identity" {
			t.Fatal("unexpected network request")
		}
		return p.reply, p.err
	}), CheckRedirect: func(*http.Request, []*http.Request) error { t.Fatal("redirect callback used"); return nil }}
	p.client = NewClient(&p.creds, WithEndpoint("https://unit.invalid:444/api/"), WithHTTPClient(hc))
	return p
}

func TestServerDetailRawIdentityAndShape(t *testing.T) {
	for i, body := range []string{"", `null`, `[]`, `{}`, `{"uuid":null}`, `{"uuid":4}`, `{"uuid":"other"}`, `{"UUID":"server_8"}`, `{"uuid":"server_8","objects":[]}`, `{"uuid":"server_8","action":"start"}`, `{"uuid":"server_8","\u0075uid":"server_8"}`, `{"uuid":"server_8","x":[{"k":1,"\u006b":2}]}`, `{"uuid":"server_8","x":"\udc00"}`, `{"uuid":"server_8","x":"\ud800a"}`, `{"uuid":"server_8","x":"` + string([]byte{0xff}) + `"}`, serverRawSample + ` {}`, serverRawSample + `!`} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			p := newServerRawProbe(t, body)
			v, resp, err := p.client.Servers.GetRaw(context.Background(), "server_8")
			if !errors.Is(err, ErrServerRawResponse) || v != nil || resp != nil || p.body.closes != 1 || p.calls != 1 {
				t.Fatal("invalid singleton or closure")
			}
		})
	}
}

func TestServerDetailRawOwnership(t *testing.T) {
	p := newServerRawProbe(t, serverRawSample)
	v, resp, err := p.client.Servers.GetRaw(context.Background(), "server_8")
	if err != nil || resp == nil || v == nil || resp.RequestID != "safe-id" || resp.Body != nil || resp.Request != nil || len(resp.Header) != 1 || p.body.closes != 1 || p.calls != 1 || p.creds.n != 1 {
		t.Fatal("ownership or response metadata")
	}
	alias := *v
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				raw := alias.Bytes()
				if string(raw) != serverRawSample {
					t.Error("mutated private response")
					return
				}
				raw[j] = 0
			}
		}()
	}
	wg.Wait()
	if string(v.Bytes()) != serverRawSample {
		t.Fatal("private buffer changed")
	}
}

func TestServerDetailRawNoCredentialsOnInvalidInput(t *testing.T) {
	p := newServerRawProbe(t, serverRawSample)
	ctx := WithErrorDetails(context.Background())
	retainErrorDetailsContext(ctx, []byte(`{"error":"synthetic-private"}`), nil)
	for _, id := range []string{"", "x/y", "%2F", "#bad", ".", "..", "?a", "x y", "dé", "a\x00", "Detail", "SCHEMA", "availability_groups", strings.Repeat("a", 129)} {
		v, r, e := p.client.Servers.GetRaw(ctx, id)
		if e == nil || v != nil || r != nil || id == "" && !errors.Is(e, ErrEmptyArgument) || ErrorDetailsFromContext(ctx) != nil {
			t.Fatal("invalid segment or stale error details")
		}
	}
	var svc *ServersService
	if _, _, e := svc.GetRaw(ctx, "server_8"); e == nil {
		t.Fatal("nil receiver")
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
			v, r, e := p.client.Servers.GetRaw(tc.ctx, "server_8")
			if !errors.Is(e, tc.want) || v != nil || r != nil {
				t.Fatalf("invalid context result: value=%v response=%v error=%v", v, r, e)
			}
			if p.creds.n != 0 || p.calls != 0 {
				t.Fatal("invalid context reached credentials or transport")
			}
		})
	}
	if p.creds.n != 0 || p.calls != 0 {
		t.Fatal("invalid request reached credentials or transport")
	}
}

func TestServerDetailRawHTTPAndRedirects(t *testing.T) {
	for _, status := range []int{201, 202, 204, 206, 300, 301, 302, 303, 307, 308, 399, 400, 401, 403, 404, 409, 429, 500, 502, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			p := newServerRawProbe(t, serverRawSample)
			p.reply.StatusCode = status
			p.reply.Header.Set("Location", "https://other.invalid/%xx")
			v, r, e := p.client.Servers.GetRaw(context.Background(), "server_8")
			if v != nil || e == nil || p.calls != 1 || p.body.reads != 0 || p.body.closes != 1 {
				t.Fatal("rejection was not one-shot")
			}
			if status >= 300 && status < 400 {
				if r != nil || !errors.Is(e, ErrServerRawRedirect) {
					t.Fatal("redirect not refused")
				}
				return
			}
			if !errors.Is(e, ErrServerRawResponse) || r == nil || r.StatusCode != status || r.Body != nil || r.Request != nil || len(r.Header) != 1 {
				t.Fatal("unsanitized HTTP rejection")
			}
		})
	}
}

func TestServerDetailRawCancellation(t *testing.T) {
	for _, stage := range []string{"before", "credentials", "read", "close"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := newServerRawProbe(t, serverRawSample)
			creds, calls := 1, 1
			switch stage {
			case "before":
				cancel()
				creds, calls = 0, 0
			case "credentials":
				p.creds.hook = cancel
				calls = 0
			case "read":
				p.body.onRead = cancel
			case "close":
				p.body.onClose = cancel
			}
			v, r, e := p.client.Servers.GetRaw(ctx, "server_8")
			if v != nil || r != nil || !errors.Is(e, context.Canceled) || p.creds.n != creds || p.calls != calls || p.body.closes != calls {
				t.Fatal("cancellation boundary")
			}
		})
	}
}

func TestServerDetailRawBoundedResponse(t *testing.T) {
	for _, stage := range []string{"missing-type", "encoded", "duplicate-type", "wrong-length", "zero-with-header", "oversized", "credential", "transport", "timeout", "close"} {
		t.Run(stage, func(t *testing.T) {
			p := newServerRawProbe(t, serverRawSample)
			privateErr := errors.New("synthetic-private")
			calls := 1
			switch stage {
			case "missing-type":
				p.reply.Header.Del("Content-Type")
			case "encoded":
				p.reply.Header.Set("Content-Encoding", "gzip")
			case "duplicate-type":
				p.reply.Header["content-type"] = []string{"application/json"}
			case "wrong-length":
				p.reply.ContentLength = int64(len(serverRawSample) + 1)
			case "zero-with-header":
				p.reply.ContentLength = 0
				p.reply.Header.Set("Content-Length", strconv.Itoa(len(serverRawSample)))
			case "oversized":
				p.reply.ContentLength = (8 << 20) + 1
			case "credential":
				p.creds.err = privateErr
				calls = 0
			case "transport":
				p.err = privateErr
			case "timeout":
				p.creds.err = serverRawTimeout{}
				calls = 0
			case "close":
				p.body.closeErr = privateErr
			}
			v, r, e := p.client.Servers.GetRaw(context.Background(), "server_8")
			if v != nil || r != nil || e == nil || p.calls != calls || p.body.closes != calls || strings.Contains(e.Error(), "synthetic-private") || errors.Is(e, privateErr) {
				t.Fatal("unsafe response failure")
			}
			if stage == "timeout" {
				var timeout net.Error
				if !errors.As(e, &timeout) || !timeout.Timeout() {
					t.Fatal("timeout classification")
				}
			}
		})
	}
}

// A bad pointer verb on a non-pointer bypasses Formatter and uses reflection
// to build a diagnostic. Check both direct and nested, copied values without
// printing the private bytes or their decimal representation on failure.
func TestServerDetailRawFormattingFallback(t *testing.T) {
	p := newServerRawProbe(t, serverRawSample)
	v, _, err := p.client.Servers.GetRaw(context.Background(), "server_8")
	if err != nil || v == nil || p.calls != 1 || p.body.closes != 1 {
		t.Fatal("raw read failed")
	}
	type embedded struct{ raw ServerRaw }
	for _, item := range []any{*v, embedded{raw: *v}} {
		for _, verb := range []string{"%p", "%v", "%+v", "%#v"} {
			text := fmt.Sprintf(verb, item)
			if strings.Contains(text, "synthetic-private") || strings.Contains(text, "115 121 110 116 104") || strings.Contains(text, "73796e7468") || strings.Contains(text, "0x73, 0x79, 0x6e") {
				t.Errorf("unsafe server detail diagnostic for %s", verb)
			}
		}
	}
	if (&ServerRaw{}).Bytes() != nil {
		t.Fatal("zero-value data")
	}
}
