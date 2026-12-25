package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type schedulerCreateRoundTripper func(*http.Request) (*http.Response, error)

func (f schedulerCreateRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func schedulerCreateInput() *BackupSchedulerCreateRequest {
	return &BackupSchedulerCreateRequest{Type: BackupSchedulerTypeSnapshot, Name: "nightly", IsEnabled: false, IsDefault: false, EnableBackupPolicyNotifications: false, EnableRetentionPolicyNotifications: false, ManualIncrementalBackup: "", UserTimezone: "UTC", RetentionPolicy: map[string]json.RawMessage{"name": json.RawMessage(`"Keep 2 days"`), "rules": json.RawMessage(`[{"period":"days","quantity":0}]`)}, IncrementalBackup: map[string]json.RawMessage{"day_of_week": json.RawMessage(`["sun"]`), "day_of_month": json.RawMessage(`"1"`), "month": json.RawMessage(`"*"`), "hour": json.RawMessage(`"23"`), "minute": json.RawMessage(`"00"`), "repeat": json.RawMessage(`{"hour":"","minute":"*/45"}`), "start_time": json.RawMessage(`{"hour":"20","minute":"00"}`), "end_time": json.RawMessage(`{"hour":"23","minute":"00"}`)}}
}
func schedulerCreateClient(rt schedulerCreateRoundTripper) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithEndpoint("https://example.test/api/2.0/"), WithHTTPClient(&http.Client{Transport: rt}))
}
func schedulerCreateResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestBackupSchedulerCreateContract(t *testing.T) {
	var calls atomic.Int32
	input := schedulerCreateInput()
	c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/api/2.0/backupschedulers/" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Content-Type") == "" {
			t.Errorf("missing content type")
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("bad JSON %s: %v", b, err)
		}
		for _, k := range []string{"type", "name", "is_enabled", "is_default", "enable_backup_policy_notifications", "enable_retention_policy_notifications", "manual_incremental_backup", "retention_policy", "incremental_backup", "user_timezone"} {
			if _, ok := got[k]; !ok {
				t.Errorf("missing required field %s", k)
			}
		}
		if string(got["is_enabled"]) != "false" || string(got["manual_incremental_backup"]) != `""` {
			t.Errorf("false/empty lost: %s", b)
		}
		if _, ok := got["initial_backup"]; ok {
			t.Errorf("optional field unexpectedly present")
		}
		return schedulerCreateResponse(201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e","type":"snapshot","owner":{"uuid":"owner"}}]}`), nil
	})
	out, resp, err := c.BackupSchedulers.Create(context.Background(), input)
	if err != nil || resp.StatusCode != 201 || string(out["uuid"]) != `"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"` {
		t.Fatalf("result=%v resp=%v err=%v", out, resp, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
	if input.Name != "nightly" || input.RetentionPolicy["rules"][0] != '[' {
		t.Fatal("caller input mutated")
	}
}

func TestBackupSchedulerCreateOptionalPresenceAndRawPrecision(t *testing.T) {
	var calls atomic.Int32
	input := schedulerCreateInput()
	initial := json.RawMessage(`{"enabled":false}`)
	remote := json.RawMessage(`"remote-1"`)
	tags := json.RawMessage(`[]`)
	meta := json.RawMessage(`{"count":9007199254740993}`)
	input.InitialBackup, input.RemoteLocation, input.Tags, input.Meta = &initial, &remote, &tags, &meta
	c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		var got map[string]json.RawMessage
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"initial_backup": `{"enabled":false}`, "remote_location": `"remote-1"`, "tags": `[]`, "meta": `{"count":9007199254740993}`} {
			if string(got[key]) != want {
				t.Errorf("%s=%s, want %s", key, got[key], want)
			}
		}
		return schedulerCreateResponse(201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`), nil
	})
	if _, _, err := c.BackupSchedulers.Create(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || string(meta) != `{"count":9007199254740993}` {
		t.Fatal("caller value changed or request count incorrect")
	}
}

func TestBackupSchedulerCreateRejectsInvalidWithoutDispatch(t *testing.T) {
	var calls atomic.Int32
	c := schedulerCreateClient(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return schedulerCreateResponse(201, `{}`), nil
	})
	for _, v := range []*BackupSchedulerCreateRequest{nil, {}, func() *BackupSchedulerCreateRequest { x := schedulerCreateInput(); x.Type = "other"; return x }(), func() *BackupSchedulerCreateRequest { x := schedulerCreateInput(); x.RetentionPolicy = nil; return x }(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.RetentionPolicy = map[string]json.RawMessage{}
		return x
	}(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.RetentionPolicy = map[string]json.RawMessage{"x": json.RawMessage(`null`)}
		return x
	}(), func() *BackupSchedulerCreateRequest { x := schedulerCreateInput(); x.IncrementalBackup = nil; return x }(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.IncrementalBackup = map[string]json.RawMessage{}
		return x
	}(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.IncrementalBackup = map[string]json.RawMessage{"x": json.RawMessage(`null`)}
		return x
	}(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.InitialBackup = ptrJSON(`false`)
		return x
	}(), func() *BackupSchedulerCreateRequest {
		x := schedulerCreateInput()
		x.RemoteLocation = ptrJSON(`{"name":"r"}`)
		return x
	}(), func() *BackupSchedulerCreateRequest { x := schedulerCreateInput(); x.Tags = ptrJSON(`{}`); return x }(), func() *BackupSchedulerCreateRequest { x := schedulerCreateInput(); x.Meta = ptrJSON(`[]`); return x }()} {
		if _, _, err := c.BackupSchedulers.Create(context.Background(), v); err == nil {
			t.Fatal("expected validation error")
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid requests dispatched %d times", calls.Load())
	}
}

func TestBackupSchedulerCreateAcknowledgementBoundary(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{{201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`, true}, {200, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`, false}, {201, `null`, false}, {201, `{}`, false}, {201, `{"objects":[]}`, false}, {201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"},{"uuid":"16a910a3-7a04-409a-827e-265b7af8116b"}]}`, false}, {201, `{"objects":[null]}`, false}, {201, `{"objects":[{"uuid":"bad/id"}]}`, false}, {201, `{"objects":[{"uuid":9007199254740993}]}`, false}, {201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]} trailing`, false}, {201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]} {}`, false}, {201, `{"objects":[],"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`, false}, {201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e","uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`, false}, {201, `{"objects":[{"UUID":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`, false}} {
		var calls atomic.Int32
		c := schedulerCreateClient(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			return schedulerCreateResponse(tc.status, tc.body), nil
		})
		_, _, err := c.BackupSchedulers.Create(context.Background(), schedulerCreateInput())
		var typed *BackupSchedulerCreateError
		if (err == nil) != tc.ok || (err != nil && !errors.As(err, &typed)) || calls.Load() != 1 {
			t.Errorf("status=%d body=%s calls=%d err=%v", tc.status, tc.body, calls.Load(), err)
		}
	}
}

func TestBackupSchedulerCreateOptionalShapesAndMalformedResponseContext(t *testing.T) {
	for _, tc := range []struct{ name, initial, remote, tags, meta string }{
		{"objects", `{"enabled":false}`, `"ZRH"`, `["monthly"]`, `{"count":0}`},
		{"empty collections", `{"rules":[]}`, `""`, `[]`, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := schedulerCreateInput()
			input.InitialBackup, input.RemoteLocation, input.Tags, input.Meta = ptrJSON(tc.initial), ptrJSON(tc.remote), ptrJSON(tc.tags), ptrJSON(tc.meta)
			c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Accept") == "" || r.Header.Get("Content-Type") == "" {
					t.Error("missing standard JSON headers")
				}
				return schedulerCreateResponse(201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`), nil
			})
			if _, _, err := c.BackupSchedulers.Create(context.Background(), input); err != nil {
				t.Fatal(err)
			}
		})
	}
	body := &schedulerCreateTrackedBody{Reader: strings.NewReader(`{"objects":[{"uuid":"not-real"}]}`)}
	c := schedulerCreateClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 201, Header: make(http.Header), Body: body}, nil
	})
	_, resp, err := c.BackupSchedulers.Create(context.Background(), schedulerCreateInput())
	var typed *BackupSchedulerCreateError
	if !errors.As(err, &typed) || resp == nil || resp.StatusCode != 201 || body.closes != 1 {
		t.Fatalf("resp=%v err=%v closes=%d", resp, err, body.closes)
	}
	if strings.Contains(err.Error(), "not-real") {
		t.Fatalf("error leaked response contents: %v", err)
	}
}

type schedulerCreateTrackedBody struct {
	*strings.Reader
	closes int
}

func (b *schedulerCreateTrackedBody) Close() error { b.closes++; return nil }

func TestBackupSchedulerCreateRedirectRefusalAndSingleDispatch(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		var calls atomic.Int32
		c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			h := schedulerCreateResponse(code, "")
			h.Header.Set("Location", "https://example.test/elsewhere")
			h.Request = r
			return h, nil
		})
		_, _, err := c.BackupSchedulers.Create(context.Background(), schedulerCreateInput())
		if !errors.Is(err, ErrBackupSchedulerCreateRedirect) || calls.Load() != 1 {
			t.Errorf("status=%d calls=%d err=%v", code, calls.Load(), err)
		}
	}
}

func TestBackupSchedulerCreateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Context().Err() == nil {
			t.Error("canceled context not propagated")
		}
		return nil, r.Context().Err()
	})
	_, _, err := c.BackupSchedulers.Create(ctx, schedulerCreateInput())
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}
}

func ptrJSON(s string) *json.RawMessage { v := json.RawMessage(s); return &v }

func TestBackupSchedulerCreateCancellationAfterSendIsNotRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		cancel()
		return nil, r.Context().Err()
	})
	_, _, err := c.BackupSchedulers.Create(ctx, schedulerCreateInput())
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}
}

func TestBackupSchedulerCreateRemoteBackupWireExample(t *testing.T) {
	input := schedulerCreateInput()
	input.Type = BackupSchedulerTypeBackup
	input.RemoteLocation = ptrJSON(`"synthetic-remote"`)
	input.Tags = ptrJSON(`["monthly"]`)
	var calls atomic.Int32
	c := schedulerCreateClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/api/2.0/backupschedulers/" || r.Header.Get("Accept") == "" || r.Header.Get("Content-Type") == "" {
			t.Errorf("wire request: %s %s headers=%v", r.Method, r.URL, r.Header)
		}
		b, _ := io.ReadAll(r.Body)
		var got map[string]json.RawMessage
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if string(got["type"]) != `"backup"` || string(got["remote_location"]) != `"synthetic-remote"` || string(got["is_default"]) != "false" || string(got["enable_backup_policy_notifications"]) != "false" {
			t.Errorf("unexpected body %s", b)
		}
		for _, forbidden := range []string{"owner", "grantees", "permissions", "uuid"} {
			if _, ok := got[forbidden]; ok {
				t.Errorf("unexpected field %s", forbidden)
			}
		}
		return schedulerCreateResponse(201, `{"objects":[{"uuid":"14a89b65-c1a4-40e2-b7b2-193214ca1f0e"}]}`), nil
	})
	if _, _, err := c.BackupSchedulers.Create(context.Background(), input); err != nil || calls.Load() != 1 {
		t.Fatalf("calls=%d err=%v", calls.Load(), err)
	}
}
