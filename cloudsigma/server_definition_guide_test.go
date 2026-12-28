package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

type guideCreds struct{ calls int }

func (p *guideCreds) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type guideRoundTrip func(*http.Request) (*http.Response, error)

func (f guideRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Compare wire JSON without treating numbers as float64, collapsing duplicate
// object members, or changing array order. Fixtures are deliberately small.
func guideEqual(a, b string) bool {
	decode := func(s string) (any, error) {
		if len(s) > guideBodyLimit || !utf8.ValidString(s) {
			return nil, errors.New("invalid fixture size or encoding")
		}
		d := json.NewDecoder(strings.NewReader(s))
		d.UseNumber()
		var parse func(int) (any, error)
		parse = func(depth int) (any, error) {
			if depth > 32 {
				return nil, errors.New("fixture depth")
			}
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			if z, ok := t.(json.Delim); ok {
				switch z {
				case '{':
					m := map[string]any{}
					for d.More() {
						k, e := d.Token()
						if e != nil {
							return nil, e
						}
						key, ok := k.(string)
						if !ok {
							return nil, errors.New("invalid object key")
						}
						if _, ok := m[key]; ok {
							return nil, io.ErrUnexpectedEOF
						}
						v, e := parse(depth + 1)
						if e != nil {
							return nil, e
						}
						m[key] = v
					}
					_, e = d.Token()
					return m, e
				case '[':
					a := make([]any, 0)
					for d.More() {
						v, e := parse(depth + 1)
						if e != nil {
							return nil, e
						}
						a = append(a, v)
					}
					_, e = d.Token()
					return a, e
				}
			}
			return t, nil
		}
		v, e := parse(0)
		if e != nil {
			return nil, e
		}
		var x any
		if e = d.Decode(&x); e != io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		return v, nil
	}
	x, e := decode(a)
	if e != nil {
		return false
	}
	y, e := decode(b)
	return e == nil && reflect.DeepEqual(x, y)
}

const guideBodyLimit = 16 << 10

// The injected RoundTripper owns the request body, including on error.
func guideRequest(t *testing.T, r *http.Request, method, path, want string) {
	t.Helper()
	if r.Body == nil {
		t.Fatal("expected request body")
	}
	data, readErr := io.ReadAll(io.LimitReader(r.Body, guideBodyLimit+1))
	closeErr := r.Body.Close()
	if readErr != nil || closeErr != nil || len(data) > guideBodyLimit || int64(len(data)) != r.ContentLength {
		t.Fatal("request body framing")
	}
	if r.Method != method || r.URL.String() != "https://fixture.invalid/api/2.0/"+path || r.URL.RawQuery != "" ||
		r.URL.Fragment != "" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" ||
		len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Authorization") != "Bearer synthetic" {
		t.Fatal("request contract mismatch")
	}
	if !guideEqual(string(data), want) {
		t.Fatal("request body mismatch (redacted)")
	}
}

func guideClient(rt guideRoundTrip, p *guideCreds) *Client {
	return NewClient(p, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: rt}))
}

func guideResponse(code int, body string, r *http.Request) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func guideCopy(v ServerDefinition) ServerDefinition {
	o := make(ServerDefinition, len(v))
	for k, b := range v {
		o[k] = append(json.RawMessage(nil), b...)
	}
	return o
}

func TestServerDefinitionGuideCreate(t *testing.T) {
	cases := []struct {
		name, ref, body string
		code            int
		input           ServerDefinition
	}{
		// https://docs.cloudsigma.com/en/latest/acls.html#full-example-of-sharing-a-resource, pre 21
		{"sharing", "acls.html#full-example-of-sharing-a-resource:21", `{"objects":[{"cpu":2,"mem":4096,"name":"synthetic-share","tags":["synthetic-tag"],"vnc_password":"synthetic-pass"}]}`, 201, ServerDefinition{
			"name":         json.RawMessage(`"synthetic-share"`),
			"cpu":          json.RawMessage(`2`),
			"mem":          json.RawMessage(`4096`),
			"tags":         json.RawMessage(` [ "synthetic-tag" ] `),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
		// https://docs.cloudsigma.com/en/latest/audit_logs.html#example, pre 3
		{"audit", "audit_logs.html#example:3", `{"objects":[{"cpu":2,"mem":4096,"name":"synthetic-audit","vnc_password":"synthetic-pass"}]}`, 201, ServerDefinition{
			"cpu":          json.RawMessage(`2`),
			"mem":          json.RawMessage(`4096`),
			"name":         json.RawMessage(`"synthetic-audit"`),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
		// https://docs.cloudsigma.com/en/latest/keypairs.html#attaching-pubkeys-to-a-server, pre 23
		{"pubkeys", "keypairs.html#attaching-pubkeys-to-a-server:23", `{"objects":[{"cpu":2,"cpu_type":"synthetic-cpu","drives":[],"hypervisor":"synthetic-hv","mem":4096,"name":"synthetic-keys","nics":[{"ip_v4_conf":{"conf":"synthetic-conf"},"model":"synthetic-model"}],"pubkeys":["synthetic-key-one","synthetic-key-two"],"vnc_password":"synthetic-pass"}]}`, 201, ServerDefinition{
			"cpu":          json.RawMessage(`2`),
			"cpu_type":     json.RawMessage(`"synthetic-cpu"`),
			"drives":       json.RawMessage(`[]`),
			"hypervisor":   json.RawMessage(`"synthetic-hv"`),
			"mem":          json.RawMessage(`4096`),
			"name":         json.RawMessage(`"synthetic-keys"`),
			"nics":         json.RawMessage(`[ {"model":"synthetic-model","ip_v4_conf":{"conf":"synthetic-conf"}} ]`),
			"pubkeys":      json.RawMessage(`["synthetic-key-one","synthetic-key-two"]`),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
		// https://docs.cloudsigma.com/en/latest/servers.html#creating, pre 5
		{"creating", "servers.html#creating:5", `{"objects":[{"cpu":2,"mem":4096,"name":"synthetic-create","vnc_password":"synthetic-pass"}]}`, 201, ServerDefinition{
			"cpu":          json.RawMessage(`2`),
			"mem":          json.RawMessage(`4096`),
			"name":         json.RawMessage(`"synthetic-create"`),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := guideCopy(tc.input)
			before := guideCopy(obj)
			calls := 0
			p := new(guideCreds)
			c := guideClient(func(r *http.Request) (*http.Response, error) {
				calls++
				guideRequest(t, r, "POST", "servers/", tc.body)
				return guideResponse(tc.code, `{"objects":[{"uuid":"synthetic-id"}]}`, r), nil
			}, p)
			got, resp, err := c.Servers.CreateDefinition(context.Background(), []ServerDefinition{obj})
			if err != nil || resp == nil || resp.StatusCode != tc.code || len(got) != 1 || got[0].UUID != "synthetic-id" || calls != 1 || p.calls != 1 {
				t.Fatal("create outcome mismatch")
			}
			if !reflect.DeepEqual(before, obj) {
				t.Fatal("caller definition mutated")
			}
			if tc.ref == "" {
				t.Fatal("guide reference missing")
			}
		})
	}
}

func TestServerDefinitionGuideUpdate(t *testing.T) {
	cases := []struct {
		name, ref, id, body string
		input               ServerDefinition
	}{
		// https://docs.cloudsigma.com/en/latest/servers.html#attach-a-drive, pre 9
		{"attach", "servers.html#attach-a-drive:9", "synthetic-id", `{"cpu":2,"drives":[{"boot_order":0,"dev_channel":"synthetic-channel","device":"synthetic-device","drive":"synthetic-drive"}],"mem":4096,"name":"synthetic-attach","vnc_password":"synthetic-pass"}`, ServerDefinition{
			"cpu":          json.RawMessage(`2`),
			"drives":       json.RawMessage(`[{"boot_order":0,"dev_channel":"synthetic-channel","device":"synthetic-device","drive":"synthetic-drive"}]`),
			"mem":          json.RawMessage(`4096`),
			"name":         json.RawMessage(`"synthetic-attach"`),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
		// https://docs.cloudsigma.com/en/latest/servers.html#editing, pre 7
		{"editing", "servers.html#editing:7", "synthetic-id", `{"cpu":2,"mem":4096,"name":"synthetic-edit","vnc_password":"synthetic-pass"}`, ServerDefinition{
			"cpu":          json.RawMessage(`2`),
			"mem":          json.RawMessage(`4096`),
			"name":         json.RawMessage(`"synthetic-edit"`),
			"vnc_password": json.RawMessage(`"synthetic-pass"`),
		}},
		// https://docs.cloudsigma.com/en/latest/servers.html#server-nic-configurations, pre 37
		{"nic", "servers.html#server-nic-configurations:37", "synthetic-id", `{"nics":[{"vlan":"synthetic-vlan"}]}`, ServerDefinition{"nics": json.RawMessage(`[ {"vlan":"synthetic-vlan"} ]`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := guideCopy(tc.input)
			before := guideCopy(obj)
			calls := 0
			p := new(guideCreds)
			c := guideClient(func(r *http.Request) (*http.Response, error) {
				calls++
				guideRequest(t, r, "PUT", "servers/"+tc.id+"/", tc.body)
				return guideResponse(200, `{"uuid":"synthetic-id"}`, r), nil
			}, p)
			got, resp, err := c.Servers.UpdateDefinition(context.Background(), tc.id, obj)
			if err != nil || resp == nil || resp.StatusCode != 200 || got == nil || got.UUID != "synthetic-id" || calls != 1 || p.calls != 1 {
				t.Fatal("update outcome mismatch")
			}
			if !reflect.DeepEqual(before, obj) {
				t.Fatal("caller definition mutated")
			}
			if tc.ref == "" {
				t.Fatal("guide reference missing")
			}
		})
	}
}

func TestServerDefinitionGuideSubset(t *testing.T) {
	// Synthetic-only projection; not a guide example or writable-schema claim.
	input := ServerDefinition{
		"context":               json.RawMessage(`false`),
		"cpu_model":             json.RawMessage(`null`),
		"cpu_type":              json.RawMessage(`"synthetic-type"`),
		"cpus_instead_of_cores": json.RawMessage(`true`),
		"enable_numa":           json.RawMessage(`false`),
		"grantees":              json.RawMessage(`[]`),
		"hv_relaxed":            json.RawMessage(`true`),
		"hv_tsc":                json.RawMessage(`false`),
		"hypervisor":            json.RawMessage(`"synthetic-hv"`),
		"meta":                  json.RawMessage(`{}`),
		"nics":                  json.RawMessage(`[{"boot_order":null,"ip_v4_conf":{"conf":"synthetic-conf","ip":"synthetic-ip"},"ip_v6_conf":null,"mac":"synthetic-mac","model":"synthetic-nic"}]`),
		"permissions":           json.RawMessage(`[]`),
		"pubkeys":               json.RawMessage(`[]`),
		"requirements":          json.RawMessage(`[]`),
		"smp":                   json.RawMessage(`9007199254740993`),
		"tags":                  json.RawMessage(`[]`),
	}
	want := `{"context":false,"cpu_model":null,"cpu_type":"synthetic-type","cpus_instead_of_cores":true,"enable_numa":false,"grantees":[],"hv_relaxed":true,"hv_tsc":false,"hypervisor":"synthetic-hv","meta":{},"nics":[{"boot_order":null,"ip_v4_conf":{"conf":"synthetic-conf","ip":"synthetic-ip"},"ip_v6_conf":null,"mac":"synthetic-mac","model":"synthetic-nic"}],"permissions":[],"pubkeys":[],"requirements":[],"smp":9007199254740993,"tags":[]}`
	before := guideCopy(input)
	p := new(guideCreds)
	calls := 0
	c := guideClient(func(r *http.Request) (*http.Response, error) {
		calls++
		guideRequest(t, r, "PUT", "servers/synthetic-id/", want)
		return guideResponse(200, `{"uuid":"synthetic-id"}`, r), nil
	}, p)
	got, resp, err := c.Servers.UpdateDefinition(WithNoWriteRedirects(context.Background()), "synthetic-id", input)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK || got == nil || got.UUID != "synthetic-id" ||
		calls != 1 || p.calls != 1 || !reflect.DeepEqual(before, input) {
		t.Fatal("synthetic subset outcome mismatch")
	}
}

func TestServerDefinitionGuideOracle(t *testing.T) {
	want := `{"items":[1,2],"n":9007199254740993,"z":0,"f":false,"empty":[],"nil":null}`
	good := ` {"nil":null,"empty":[],"f":false,"z":0,"n":9007199254740993,"items":[1,2]} `
	if !guideEqual(want, good) {
		t.Fatal("oracle rejected equivalent JSON")
	}
	for _, bad := range []string{
		strings.Replace(want, `9007199254740993`, `9007199254740992`, 1),
		strings.Replace(want, `[1,2]`, `[2,1]`, 1),
		strings.Replace(want, `"z":0,`, "", 1),
		strings.Replace(want, `"f":false,`, "", 1),
		strings.Replace(want, `,"nil":null`, "", 1),
		strings.Replace(want, `"empty":[],`, "", 1),
		strings.Replace(want, `"empty":[]`, `"empty":null`, 1),
		strings.Replace(want, `"f":false`, `"f":"false"`, 1),
		strings.Replace(want, `"n":9007199254740993`, `"n":9007199254740993,"extra":true`, 1),
		strings.Replace(want, `"n":`, `"n":1,"n":`, 1),
		strings.Replace(want, `"f":false`, `"\u0066":false,"f":false`, 1),
		`{"n":1,"n":2}`,
		`{"\u006e":1,"n":1}`,
		want + `{}`,
	} {
		if bad == want {
			t.Fatal("ineffective fixture mutation")
		}
		if guideEqual(want, bad) || guideEqual(bad, want) {
			t.Fatal("oracle accepted malformed or changed shape")
		}
	}
	nested := `{"o":[{"x":1}]}`
	for _, bad := range []string{`{"o":[{"x":1,"x":1}]}`, `{"o":[{"x":1,"\u0078":1}]}`} {
		if guideEqual(nested, bad) || guideEqual(bad, nested) {
			t.Fatal("duplicate nested key accepted")
		}
	}
	deep := strings.Repeat("[", 40) + strings.Repeat("]", 40)
	if guideEqual(deep, deep) || guideEqual(`1`, `1.0`) {
		t.Fatal("unsafe nesting or numeric normalization")
	}
}

func TestServerDefinitionGuidePresence(t *testing.T) {
	// Synthetic wire controls, not documentation-derived writable fields.
	input := ServerDefinition{"context": json.RawMessage(`false`), "smp": json.RawMessage(`0`),
		"meta":      json.RawMessage(`{"n":9007199254740993,"future":1.00000000000000001e23}`),
		"cpu_model": json.RawMessage(`null`), "tags": json.RawMessage(`[]`)}
	const expected = `{"smp":0,"context":false,"meta":{"n":9007199254740993,"future":1.00000000000000001e23},"tags":[],"cpu_model":null}`
	before := guideCopy(input)
	p := new(guideCreds)
	calls := 0
	c := guideClient(func(r *http.Request) (*http.Response, error) {
		calls++
		guideRequest(t, r, "PUT", "servers/synthetic-id/", expected)
		return guideResponse(200, `{"uuid":"synthetic-id"}`, r), nil
	}, p)
	got, resp, err := c.Servers.UpdateDefinition(WithNoWriteRedirects(context.Background()), "synthetic-id", input)
	if err != nil || got == nil || got.UUID != "synthetic-id" || resp == nil || resp.StatusCode != 200 || calls != 1 || p.calls != 1 || !reflect.DeepEqual(input, before) {
		t.Fatal("explicit presence, numeric precision or ownership changed")
	}
}

func TestServerDefinitionGuideNoReplay(t *testing.T) {
	for _, method := range []string{"POST", "PUT"} {
		for _, code := range []int{301, 302, 303, 307, 308} {
			for _, loc := range []string{"https://elsewhere.invalid/", "%zz"} {
				label := "external"
				if loc == "%zz" {
					label = "malformed"
				}
				t.Run(method+"-redirect-"+strconv.Itoa(code)+"-"+label, func(t *testing.T) {
					calls, callbacks := 0, 0
					p := new(guideCreds)
					hc := &http.Client{Transport: guideRoundTrip(func(r *http.Request) (*http.Response, error) {
						calls++
						if r.Body != nil {
							_ = r.Body.Close()
						}
						return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{loc}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
					}), CheckRedirect: func(*http.Request, []*http.Request) error { callbacks++; return nil }}
					c := NewClient(p, WithEndpoint("https://fixture.invalid/api/2.0/"), WithHTTPClient(hc))
					var err error
					if method == "POST" {
						got, resp, callErr := c.Servers.CreateDefinition(context.Background(), []ServerDefinition{{"cpu": json.RawMessage(`1`)}})
						err = callErr
						if got != nil || resp != nil {
							t.Fatal("POST redirect returned model or response")
						}
						if !errors.Is(err, ErrServerCreateDefinitionRedirect) {
							t.Fatal("POST redirect sentinel missing")
						}
					} else {
						got, resp, callErr := c.Servers.UpdateDefinition(WithNoWriteRedirects(context.Background()), "synthetic-id", ServerDefinition{"cpu": json.RawMessage(`1`)})
						err = callErr
						if got != nil || resp != nil {
							t.Fatal("PUT redirect returned model or response")
						}
						if !errors.Is(err, ErrWriteRedirect) {
							t.Fatal("PUT redirect accepted")
						}
					}
					if err == nil || calls != 1 || p.calls != 1 || callbacks != 0 {
						t.Fatal("redirect replay or callback")
					}
				})
			}
		}
	}
	for _, method := range []string{"POST", "PUT"} {
		t.Run(method+"-ambiguous", func(t *testing.T) {
			calls := 0
			p := new(guideCreds)
			c := guideClient(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Body != nil {
					_ = r.Body.Close()
				}
				return nil, io.ErrUnexpectedEOF
			}, p)
			var err error
			var got []Server
			var updated *Server
			var resp *Response
			if method == "POST" {
				got, resp, err = c.Servers.CreateDefinition(context.Background(), []ServerDefinition{{"cpu": json.RawMessage(`1`)}})
			} else {
				updated, resp, err = c.Servers.UpdateDefinition(WithNoWriteRedirects(context.Background()), "synthetic-id", ServerDefinition{"cpu": json.RawMessage(`1`)})
			}
			if got != nil || updated != nil || resp != nil {
				t.Fatal("ambiguous transport returned model or response")
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) || calls != 1 || p.calls != 1 {
				t.Fatal("ambiguous outcome retried or lost error")
			}
		})
	}
}
