package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type schedulerGuideCredentials struct{ calls int }

func (p *schedulerGuideCredentials) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "scheduler-guide-token"}, nil
}

type schedulerGuideBody struct {
	*strings.Reader
	closed int
}

func (b *schedulerGuideBody) Close() error { b.closed++; return nil }

func TestBackupSchedulerGetGuide(t *testing.T) {
	// https://docs.cloudsigma.com/en/latest/backup_schedulers.html#list-single-backup-scheduler pre:10
	const fixture = `{
		"uuid":"sched-guide-84c2",
		"resource_uri":"/api/2.0/backupschedulers/sched-guide-84c2/",
		"name":"Synthetic nightly archive",
		"type":"daily",
		"is_default":false,
		"is_enabled":true,
		"owner":{"uuid":"owner-guide-28a1","resource_uri":"/api/2.0/users/owner-guide-28a1/"},
		"user_timezone":"Pacific/Auckland",
		"orchestrator_timezone":"Europe/Lisbon",
		"remote_location":"synthetic-vault-north",
		"manual_incremental_backup":"disabled",
		"enable_backup_policy_notifications":false,
		"enable_retention_policy_notifications":true,
		"initial_backup":{"day_of_week":["Wednesday"],"start_time":{"hour":6,"minute":0},"end_time":{"hour":7,"minute":15}},
		"incremental_backup":{"day_of_month":"17","day_of_week":["Saturday"],"hour":"22","minute":"05","month":"October","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}},
		"retention_policy":{"name":"Synthetic keep-small","rules":[{"period":"week","quantity":0}]},
		"grantees":[],
		"permissions":[],
		"tags":[],
		"meta":{}
	}`
	const expected = `{
		"uuid":"sched-guide-84c2",
		"resource_uri":"/api/2.0/backupschedulers/sched-guide-84c2/",
		"name":"Synthetic nightly archive",
		"type":"daily",
		"is_default":false,
		"is_enabled":true,
		"owner":{"uuid":"owner-guide-28a1","resource_uri":"/api/2.0/users/owner-guide-28a1/"},
		"user_timezone":"Pacific/Auckland",
		"orchestrator_timezone":"Europe/Lisbon",
		"remote_location":"synthetic-vault-north",
		"manual_incremental_backup":"disabled",
		"enable_backup_policy_notifications":false,
		"enable_retention_policy_notifications":true,
		"initial_backup":{"day_of_week":["Wednesday"],"start_time":{"hour":6,"minute":0},"end_time":{"hour":7,"minute":15}},
		"incremental_backup":{"day_of_month":"17","day_of_week":["Saturday"],"hour":"22","minute":"05","month":"October","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}},
		"retention_policy":{"name":"Synthetic keep-small","rules":[{"period":"week","quantity":0}]},
		"grantees":[],
		"permissions":[],
		"tags":[],
		"meta":{}
	}`

	const id = "sched-guide-84c2"
	body := &schedulerGuideBody{Reader: strings.NewReader(fixture)}
	calls := 0
	creds := &schedulerGuideCredentials{}
	client := NewClient(creds, WithHTTPClient(&http.Client{Transport: availabilityWire(func(q *http.Request) (*http.Response, error) {
		calls++
		if q.Method != http.MethodGet || q.URL.RequestURI() != "/api/2.0/backupschedulers/"+id+"/" || q.URL.RawQuery != "" || (q.Body != nil && q.Body != http.NoBody) || q.ContentLength != 0 {
			t.Fatal("unexpected scheduler request")
		}
		if q.Header.Get("Authorization") != "Bearer scheduler-guide-token" {
			t.Fatal("scheduler authorization header did not match synthetic credentials")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: body, Request: q}, nil
	})}))

	got, response, err := client.BackupSchedulers.Get(context.Background(), id)
	if err != nil || response == nil || response.StatusCode != http.StatusOK {
		t.Fatal("scheduler GET did not return the expected status")
	}
	if calls != 1 || creds.calls != 1 || body.closed != 1 {
		t.Fatal("scheduler GET dispatch, credential retrieval, or response close count differed")
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal("independent expected scheduler literal was invalid")
	}
	if len(got) != len(want) {
		t.Fatal("scheduler root member count differed from guide fixture")
	}
	for key, wantValue := range want {
		gotValue, ok := got[key]
		if !ok {
			t.Fatal("scheduler guide member was missing")
		}
		var compactGot, compactWant bytes.Buffer
		if json.Compact(&compactGot, gotValue) != nil || json.Compact(&compactWant, wantValue) != nil || !bytes.Equal(compactGot.Bytes(), compactWant.Bytes()) {
			t.Fatal("scheduler guide member value differed")
		}
	}
}
