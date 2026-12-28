package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type updateSafetyProvider struct {
	calls atomic.Int32
	err   error
}

func (p *updateSafetyProvider) Retrieve() (Credentials, error) {
	p.calls.Add(1)
	if p.err != nil {
		return Credentials{}, p.err
	}
	return Credentials{Source: TokenCredentialsName, Token: "synthetic"}, nil
}

type updateSafetyBody struct {
	reader *strings.Reader
	closed atomic.Int32
}

func (b *updateSafetyBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *updateSafetyBody) Close() error               { b.closed.Add(1); return nil }

type updateSafetyTransport struct {
	calls atomic.Int32
	path  string
	want  map[string]interface{}
	code  int
	body  string
	err   error
	bad   bool
	seen  atomic.Bool
	close *updateSafetyBody
}

func (f *updateSafetyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	if req.Method != http.MethodPut || req.URL.Path != f.path || req.URL.RawQuery != "" || req.URL.Fragment != "" {
		return nil, errors.New("unexpected synthetic request target")
	}
	if req.Body == nil {
		return nil, errors.New("missing synthetic request body")
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if err := req.Body.Close(); err != nil {
		return nil, err
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		return nil, err
	}
	if f.bad || !reflect.DeepEqual(got, f.want) {
		return nil, errors.New("synthetic request shape mismatch")
	}
	f.seen.Store(true)
	if f.err != nil {
		return nil, f.err
	}
	f.close = &updateSafetyBody{reader: strings.NewReader(f.body)}
	return &http.Response{StatusCode: f.code, Header: http.Header{"X-Request-Id": []string{"synthetic-response"}}, Request: req, Body: f.close}, nil
}

func updateSafetyClient(p CredentialsProvider, f *updateSafetyTransport) *Client {
	return NewClient(p, WithHTTPClient(&http.Client{Transport: f}))
}

func TestUpdateSafetyDrive(t *testing.T) {
	const id = "target-id"
	original := &Drive{UUID: "caller-id", Name: "disks", Media: "disk", Meta: map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, Tags: []Tag{}, Owner: &ResourceLink{UUID: "owner-id", ResourceURI: "/owner/"}}
	input := &DriveUpdateRequest{Drive: original}
	wantCaller := &Drive{UUID: "caller-id", Name: "disks", Media: "disk", Meta: map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, Tags: []Tag{}, Owner: &ResourceLink{UUID: "owner-id", ResourceURI: "/owner/"}}
	wantWire := map[string]interface{}{"name": "disks", "media": "disk", "meta": map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, "owner": map[string]interface{}{"uuid": "owner-id", "resource_uri": "/owner/"}}
	response := `{"uuid":"target-id","name":"disks","meta":{"response":"yes"}}`
	f := &updateSafetyTransport{path: "/api/2.0/drives/target-id/", want: wantWire, code: 200, body: response}
	p := &updateSafetyProvider{}
	got, resp, err := updateSafetyClient(p, f).Drives.Update(context.Background(), id, input)
	if err != nil {
		t.Fatal("drive success returned error")
	}
	if got == nil || got.UUID != id || got.Name != "disks" {
		t.Fatal("drive decoded response mismatch")
	}
	if resp == nil || resp.StatusCode != 200 || resp.RequestID != "synthetic-response" {
		t.Fatal("drive response metadata mismatch")
	}
	if input.Drive != original || !reflect.DeepEqual(original, wantCaller) || f.calls.Load() != 1 || p.calls.Load() != 1 || !f.seen.Load() || f.close.closed.Load() != 1 {
		t.Fatal("drive success ownership or dispatch mismatch")
	}
	updateSafetyDriveFailures(t, wantCaller)
}

func updateSafetyDriveFailures(t *testing.T, want *Drive) {
	t.Helper()
	sentinel := errors.New("synthetic provider or transport failure")
	cases := []struct {
		name string
		id   string
		wrap *DriveUpdateRequest
		prov error
		wire *updateSafetyTransport
		want error
	}{
		{name: "empty-id-precedence", id: "", wrap: nil, want: ErrEmptyArgument},
		{name: "nil-wrapper", id: "target-id", wrap: nil, want: ErrEmptyPayloadNotAllowed},
		{name: "nil-model", id: "target-id", wrap: &DriveUpdateRequest{}, want: ErrEmptyPayloadNotAllowed},
		{name: "marshal-failure", id: "target-id", wrap: &DriveUpdateRequest{Drive: &Drive{UUID: "caller-id", Meta: map[string]interface{}{"bad": make(chan int)}}}, want: errors.New("marshal")},
		{name: "provider-failure", id: "target-id", wrap: &DriveUpdateRequest{Drive: &Drive{Name: "disks"}}, prov: sentinel, want: sentinel},
		{name: "transport-failure", id: "target-id", wrap: &DriveUpdateRequest{Drive: &Drive{Name: "disks"}}, wire: &updateSafetyTransport{path: "/api/2.0/drives/target-id/", want: map[string]interface{}{"name": "disks"}, err: sentinel}, want: sentinel},
		{name: "http-failure", id: "target-id", wrap: &DriveUpdateRequest{Drive: &Drive{Name: "disks"}}, wire: &updateSafetyTransport{path: "/api/2.0/drives/target-id/", want: map[string]interface{}{"name": "disks"}, code: 403, body: `[{"error_type":"denied","error_message":"synthetic"}]`}},
		{name: "malformed-response", id: "target-id", wrap: &DriveUpdateRequest{Drive: &Drive{Name: "disks"}}, wire: &updateSafetyTransport{path: "/api/2.0/drives/target-id/", want: map[string]interface{}{"name": "disks"}, code: 200, body: "{"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &updateSafetyProvider{err: tc.prov}
			f := tc.wire
			if f == nil {
				f = &updateSafetyTransport{}
			}
			c := updateSafetyClient(p, f)
			var before *Drive
			var ptr *Drive
			if tc.wrap != nil && tc.wrap.Drive != nil {
				ptr = tc.wrap.Drive
				before = &Drive{UUID: ptr.UUID, Name: ptr.Name, Meta: ptr.Meta}
				if ptr.Meta != nil {
					before.Meta = map[string]interface{}{}
					for k, v := range ptr.Meta {
						before.Meta[k] = v
					}
				}
			}
			got, resp, err := c.Drives.Update(context.Background(), tc.id, tc.wrap)
			if tc.name == "marshal-failure" {
				if err == nil || got != nil || resp != nil || p.calls.Load() != 0 || f.calls.Load() != 0 || tc.wrap.Drive.UUID != "caller-id" {
					t.Fatal("marshal failure contract mismatch")
				}
				return
			}
			if tc.want != nil {
				if !errors.Is(err, tc.want) || got != nil || resp != nil {
					t.Fatal("local/provider/transport failure contract mismatch")
				}
			} else if tc.name == "http-failure" {
				var apiErr *ErrorResponse
				if !errors.As(err, &apiErr) || resp == nil || apiErr.Response != resp || resp.StatusCode != 403 || f.close.closed.Load() != 1 {
					t.Fatal("drive HTTP failure contract mismatch")
				}
			} else if err == nil || resp != nil || f.close.closed.Load() != 1 {
				t.Fatal("drive malformed response contract mismatch")
			}
			if tc.name == "empty-id-precedence" || tc.name == "nil-wrapper" || tc.name == "nil-model" {
				if p.calls.Load() != 0 || f.calls.Load() != 0 {
					t.Fatal("invalid drive request reached provider or transport")
				}
			} else if tc.name == "provider-failure" {
				if p.calls.Load() != 1 || f.calls.Load() != 0 {
					t.Fatal("drive provider failure counts mismatch")
				}
			} else if p.calls.Load() != 1 || f.calls.Load() != 1 {
				t.Fatal("drive dispatch counts mismatch")
			}
			if tc.wrap != nil && tc.wrap.Drive != nil && (tc.wrap.Drive != ptr || !reflect.DeepEqual(ptr, before)) {
				t.Fatal("drive failure modified caller")
			}
		})
	}
	_ = want
}

func TestUpdateSafetyServer(t *testing.T) {
	const id = "target-id"
	original := &Server{UUID: "caller-id", Name: "compute", Meta: map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, Tags: []Tag{}, Drives: []ServerDrive{{Device: "virtio0", Drive: &Drive{UUID: "nested-drive", Name: "data"}}}, Jobs: json.RawMessage(`["response-only"]`)}
	input := &ServerUpdateRequest{Server: original}
	wantCaller := &Server{UUID: "caller-id", Name: "compute", Meta: map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, Tags: []Tag{}, Drives: []ServerDrive{{Device: "virtio0", Drive: &Drive{UUID: "nested-drive", Name: "data"}}}, Jobs: json.RawMessage(`["response-only"]`)}
	wantWire := map[string]interface{}{"name": "compute", "meta": map[string]interface{}{"nested": map[string]interface{}{"value": "kept"}}, "drives": []interface{}{map[string]interface{}{"device": "virtio0", "drive": map[string]interface{}{"uuid": "nested-drive", "name": "data"}}}}
	f := &updateSafetyTransport{path: "/api/2.0/servers/target-id/", want: wantWire, code: 200, body: `{"uuid":"target-id","name":"compute","jobs":["response-only"]}`}
	p := &updateSafetyProvider{}
	got, resp, err := updateSafetyClient(p, f).Servers.Update(context.Background(), id, input)
	if err != nil {
		t.Fatal("server success returned error")
	}
	if got == nil || got.UUID != id || got.Jobs == nil || string(got.Jobs) != `["response-only"]` {
		t.Fatal("server decoded response mismatch")
	}
	if resp == nil || resp.StatusCode != 200 {
		t.Fatal("server response metadata mismatch")
	}
	if input.Server != original || !reflect.DeepEqual(original, wantCaller) || f.calls.Load() != 1 || p.calls.Load() != 1 || !f.seen.Load() || f.close.closed.Load() != 1 {
		t.Fatal("server success ownership or dispatch mismatch")
	}
	updateSafetyServerFailures(t)
}

func updateSafetyServerFailures(t *testing.T) {
	t.Helper()
	sentinel := errors.New("synthetic provider or transport failure")
	for _, tc := range []struct {
		name, id string
		wrap     *ServerUpdateRequest
		prov     error
		wire     *updateSafetyTransport
	}{
		{name: "empty-id-precedence", id: ""},
		{name: "nil-wrapper", id: "target-id"},
		{name: "nil-model", id: "target-id", wrap: &ServerUpdateRequest{}},
		{name: "marshal-failure", id: "target-id", wrap: &ServerUpdateRequest{Server: &Server{UUID: "caller-id", Meta: map[string]interface{}{"bad": make(chan int)}}}},
		{name: "provider-failure", id: "target-id", wrap: &ServerUpdateRequest{Server: &Server{Name: "compute"}}, prov: sentinel},
		{name: "transport-failure", id: "target-id", wrap: &ServerUpdateRequest{Server: &Server{Name: "compute"}}, wire: &updateSafetyTransport{path: "/api/2.0/servers/target-id/", want: map[string]interface{}{"name": "compute"}, err: sentinel}},
		{name: "http-failure", id: "target-id", wrap: &ServerUpdateRequest{Server: &Server{Name: "compute"}}, wire: &updateSafetyTransport{path: "/api/2.0/servers/target-id/", want: map[string]interface{}{"name": "compute"}, code: 400, body: `[{"error_type":"denied","error_message":"synthetic"}]`}},
		{name: "malformed-response", id: "target-id", wrap: &ServerUpdateRequest{Server: &Server{Name: "compute"}}, wire: &updateSafetyTransport{path: "/api/2.0/servers/target-id/", want: map[string]interface{}{"name": "compute"}, code: 200, body: "{"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &updateSafetyProvider{err: tc.prov}
			f := tc.wire
			if f == nil {
				f = &updateSafetyTransport{}
			}
			var ptr *Server
			var before *Server
			if tc.wrap != nil {
				ptr = tc.wrap.Server
				if ptr != nil {
					before = &Server{UUID: ptr.UUID, Name: ptr.Name, Meta: ptr.Meta}
					if ptr.Meta != nil {
						before.Meta = map[string]interface{}{}
						for k, v := range ptr.Meta {
							before.Meta[k] = v
						}
					}
				}
			}
			got, resp, err := updateSafetyClient(p, f).Servers.Update(context.Background(), tc.id, tc.wrap)
			if tc.name == "marshal-failure" {
				if err == nil || got != nil || resp != nil || p.calls.Load() != 0 || f.calls.Load() != 0 || ptr.UUID != "caller-id" {
					t.Fatal("marshal failure contract mismatch")
				}
				return
			}
			if tc.name == "http-failure" {
				var apiErr *ErrorResponse
				if !errors.As(err, &apiErr) || resp == nil || apiErr.Response != resp || resp.StatusCode != 400 || f.close.closed.Load() != 1 {
					t.Fatal("server HTTP failure contract mismatch")
				}
			} else if tc.name == "malformed-response" {
				if err == nil || resp != nil || f.close.closed.Load() != 1 {
					t.Fatal("server malformed response contract mismatch")
				}
			} else if !errors.Is(err, func() error {
				if tc.name == "empty-id-precedence" {
					return ErrEmptyArgument
				}
				if tc.name == "nil-wrapper" || tc.name == "nil-model" {
					return ErrEmptyPayloadNotAllowed
				}
				return sentinel
			}()) || got != nil || resp != nil {
				t.Fatal("server failure contract mismatch")
			}
			if tc.name == "empty-id-precedence" || tc.name == "nil-wrapper" || tc.name == "nil-model" {
				if p.calls.Load() != 0 || f.calls.Load() != 0 {
					t.Fatal("invalid server request dispatched")
				}
			} else if tc.name == "provider-failure" {
				if p.calls.Load() != 1 || f.calls.Load() != 0 {
					t.Fatal("server provider counts mismatch")
				}
			} else if p.calls.Load() != 1 || f.calls.Load() != 1 {
				t.Fatal("server dispatch counts mismatch")
			}
			if ptr != nil && (tc.wrap.Server != ptr || !reflect.DeepEqual(ptr, before)) {
				t.Fatal("server failure modified caller")
			}
		})
	}
}

func TestUpdateSafetySharedImmutableInput(t *testing.T) {
	const callers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, kind := range []string{"drive", "server"} {
		kind := kind
		var d *DriveUpdateRequest
		var s *ServerUpdateRequest
		if kind == "drive" {
			d = &DriveUpdateRequest{Drive: &Drive{UUID: "caller-id", Name: "shared"}}
		} else {
			s = &ServerUpdateRequest{Server: &Server{UUID: "caller-id", Name: "shared"}}
		}
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				f := &updateSafetyTransport{path: "/api/2.0/" + kind + "s/target-id/", want: map[string]interface{}{"name": "shared"}, code: 200, body: `{"uuid":"target-id"}`}
				p := &updateSafetyProvider{}
				c := updateSafetyClient(p, f)
				if kind == "drive" {
					_, _, err := c.Drives.Update(context.Background(), "target-id", d)
					if err != nil {
						t.Error("shared drive update failed")
					}
				} else {
					_, _, err := c.Servers.Update(context.Background(), "target-id", s)
					if err != nil {
						t.Error("shared server update failed")
					}
				}
				if f.calls.Load() != 1 || p.calls.Load() != 1 || f.close.closed.Load() != 1 {
					t.Error("shared update counts mismatch")
				}
			}()
		}
		close(start)
		wg.Wait()
		start = make(chan struct{})
	}
}
