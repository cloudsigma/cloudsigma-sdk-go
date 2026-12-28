package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestBackupSchedulerAdditiveGuidePages exercises only the additive page API
// against the four synthetic shapes corresponding to the public guide cases.
func TestBackupSchedulerAdditiveGuidePages(t *testing.T) {
	cases := []struct {
		name, route, query   string
		rows, want           []string
		limit, offset, total int
		detail               bool
	}{
		// https://docs.cloudsigma.com/en/latest/backup_schedulers.html#listing pre:2
		{name: "list2", route: "/api/2.0/backupschedulers/", limit: 10, total: 9,
			rows: []string{additiveListFixture("l2-a", "backup"), additiveListFixture("l2-b", "backup"), additiveListFixture("l2-c", "snapshot"), additiveListFixture("l2-d", "snapshot"), additiveListFixture("l2-e", "snapshot"), additiveListFixture("l2-f", "backup"), additiveListFixture("l2-g", "backup"), additiveListFixture("l2-h", "snapshot"), additiveListFixture("l2-i", "snapshot")},
			want: []string{additiveListWant("l2-a", "backup"), additiveListWant("l2-b", "backup"), additiveListWant("l2-c", "snapshot"), additiveListWant("l2-d", "snapshot"), additiveListWant("l2-e", "snapshot"), additiveListWant("l2-f", "backup"), additiveListWant("l2-g", "backup"), additiveListWant("l2-h", "snapshot"), additiveListWant("l2-i", "snapshot")}},
		// https://docs.cloudsigma.com/en/latest/backup_schedulers.html#listing-schedulers-by-type pre:4
		{name: "list4", route: "/api/2.0/backupschedulers/", query: "type=backup", limit: 4, total: 4,
			rows: []string{additiveListFixture("l4-a", "backup"), additiveListFixture("l4-b", "backup"), additiveListFixture("l4-c", "backup"), additiveListFixture("l4-d", "backup")},
			want: []string{additiveListWant("l4-a", "backup"), additiveListWant("l4-b", "backup"), additiveListWant("l4-c", "backup"), additiveListWant("l4-d", "backup")}},
		// https://docs.cloudsigma.com/en/latest/backup_schedulers.html#detailed-listing pre:6
		{name: "detail6", route: "/api/2.0/backupschedulers/detail/", limit: 9, total: 9, detail: true,
			rows: []string{additiveDetailFixture("d6-a", "backup", 1), additiveDetailFixture("d6-b", "backup", 2), additiveDetailFixture("d6-c", "snapshot", 3), additiveDetailFixture("d6-d", "snapshot", 4), additiveDetailFixture("d6-e", "snapshot", 5), additiveDetailFixture("d6-f", "backup", 5), additiveDetailFixture("d6-g", "backup", 6), additiveDetailFixture("d6-h", "snapshot", 7), additiveDetailFixture("d6-i", "snapshot", 6)},
			want: []string{additiveDetailWant("d6-a", "backup", 1), additiveDetailWant("d6-b", "backup", 2), additiveDetailWant("d6-c", "snapshot", 3), additiveDetailWant("d6-d", "snapshot", 4), additiveDetailWant("d6-e", "snapshot", 5), additiveDetailWant("d6-f", "backup", 5), additiveDetailWant("d6-g", "backup", 6), additiveDetailWant("d6-h", "snapshot", 7), additiveDetailWant("d6-i", "snapshot", 6)}},
		// https://docs.cloudsigma.com/en/latest/backup_schedulers.html#detailed-listing-schedulers-by-type pre:8
		{name: "detail8", route: "/api/2.0/backupschedulers/detail/", query: "type=snapshot", limit: 5, total: 5, detail: true,
			rows: []string{additiveDetailFixture("d8-a", "snapshot", 3), additiveDetailFixture("d8-b", "snapshot", 4), additiveDetailFixture("d8-c", "snapshot", 5), additiveDetailFixture("d8-d", "snapshot", 7), additiveDetailFixture("d8-e", "snapshot", 6)},
			want: []string{additiveDetailWant("d8-a", "snapshot", 3), additiveDetailWant("d8-b", "snapshot", 4), additiveDetailWant("d8-c", "snapshot", 5), additiveDetailWant("d8-d", "snapshot", 7), additiveDetailWant("d8-e", "snapshot", 6)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := fmt.Sprintf(`{"meta":{"limit":%d,"offset":%d,"total_count":%d},"objects":[%s]}`, tc.limit, tc.offset, tc.total, strings.Join(tc.rows, ","))
			body := &additiveSchedulerGuideBody{Reader: strings.NewReader(fixture)}
			calls := 0
			creds := &additiveSchedulerGuideCredentials{}
			client := NewClient(creds, WithEndpoint("https://example.invalid/api/2.0/"), WithHTTPClient(&http.Client{Transport: availabilityWire(func(q *http.Request) (*http.Response, error) {
				calls++
				if q.Method != http.MethodGet || q.URL.RequestURI() != tc.route+func() string {
					if tc.query != "" {
						return "?" + tc.query
					}
					return ""
				}() || (q.Body != nil && q.Body != http.NoBody) || q.ContentLength != 0 || q.GetBody != nil {
					t.Fatal("unexpected scheduler page request")
				}
				if q.URL.Scheme != "https" || q.URL.Host != "example.invalid" || q.Header.Get("Authorization") != "Bearer additive-scheduler-guide-token" || q.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("synthetic request boundary differed")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: q}, nil
			})}))
			var got []BackupScheduler
			var response *Response
			var err error
			if tc.detail {
				got, response, err = client.BackupSchedulers.ListDetailPage(context.Background(), additiveSchedulerPageOptions(tc.query))
			} else {
				got, response, err = client.BackupSchedulers.ListPage(context.Background(), additiveSchedulerPageOptions(tc.query))
			}
			if err != nil || response == nil || response.StatusCode != http.StatusOK {
				t.Fatal("scheduler page did not return HTTP 200")
			}
			if calls != 1 || creds.calls != 1 || body.closed != 1 {
				t.Fatal("dispatch, retrieval, or close count differed")
			}
			if response.Meta == nil || response.Meta.Limit != tc.limit || response.Meta.Offset != tc.offset || response.Meta.TotalCount != tc.total {
				t.Fatal("pagination metadata differed")
			}
			if len(got) != len(tc.want) {
				t.Fatal("scheduler row count or order differed")
			}
			for i, expected := range tc.want {
				compareAdditiveSchedulerMembers(t, got[i], expected)
			}
		})
	}
}

type additiveSchedulerGuideBody struct {
	*strings.Reader
	closed int
}

func (b *additiveSchedulerGuideBody) Close() error { b.closed++; return nil }

type additiveSchedulerGuideCredentials struct{ calls int }

func (p *additiveSchedulerGuideCredentials) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "additive-scheduler-guide-token"}, nil
}

func additiveSchedulerPageOptions(query string) *BackupSchedulerPageOptions {
	if query == "" {
		return nil
	}
	if query == "type=backup" {
		return &BackupSchedulerPageOptions{Type: "backup"}
	}
	return &BackupSchedulerPageOptions{Type: "snapshot"}
}

func additiveListFixture(id, kind string) string {
	return fmt.Sprintf(`{"uuid":%q,"resource_uri":%q,"name":%q,"type":%q,"is_default":false,"is_enabled":true,"owner":{"uuid":%q,"resource_uri":%q},"user_timezone":"Etc/UTC","orchestrator_timezone":"Etc/UTC","remote_location":"synthetic-store","meta":{}}`, id, "/api/2.0/backupschedulers/"+id+"/", "Synthetic "+id, kind, "owner-"+id, "/api/2.0/users/owner-"+id+"/")
}

func additiveListWant(id, kind string) string {
	members := map[string]string{
		"uuid": fmt.Sprintf("%q", id), "resource_uri": fmt.Sprintf("%q", "/api/2.0/backupschedulers/"+id+"/"),
		"name": fmt.Sprintf("%q", "Synthetic "+id), "type": fmt.Sprintf("%q", kind),
		"is_default": `false`, "is_enabled": `true`,
		"owner":         fmt.Sprintf(`{"uuid":%q,"resource_uri":%q}`, "owner-"+id, "/api/2.0/users/owner-"+id+"/"),
		"user_timezone": `"Etc/UTC"`, "orchestrator_timezone": `"Etc/UTC"`, "remote_location": `"synthetic-store"`, "meta": `{}`,
	}
	keys := []string{"uuid", "resource_uri", "name", "type", "is_default", "is_enabled", "owner", "user_timezone", "orchestrator_timezone", "remote_location", "meta"}
	var raw []string
	for _, key := range keys {
		raw = append(raw, fmt.Sprintf("%q:%s", key, members[key]))
	}
	return "{" + strings.Join(raw, ",") + "}"
}

func additiveDetailFixture(id, kind string, shape int) string {
	days, month, initial, rules := `["Tue"]`, `"June"`, `{}`, `[{"period":"week","quantity":2}]`
	switch shape {
	case 1:
		days, month = `["Mon"]`, `["Jan","Feb","Mar","Apr","May","Jun"]`
	case 2:
		days = `["Mon","Wed","Fri"]`
	case 3:
		days = `["Tue","Thu","Sat","Sun","Mon"]`
	case 4:
		initial = `{"day_of_week":["Wed"],"start_time":{"hour":4,"minute":5},"end_time":{"hour":6,"minute":7}}`
		rules = `[{"period":"day","quantity":0},{"period":"week","quantity":3},{"time_option":1},{"period":"month","quantity":8},{"time_option":2}]`
	case 5:
		days = `["Wed"]`
	case 6:
		initial = `{"day_of_week":["Fri"],"start_time":{"hour":8,"minute":9},"end_time":{"hour":10,"minute":11}}`
	case 7:
		days = `["Tue","Fri"]`
	default:
		panic("unknown synthetic scheduler detail archetype")
	}
	return fmt.Sprintf(`{"uuid":%q,"resource_uri":%q,"name":%q,"type":%q,"is_default":false,"is_enabled":true,"owner":{"uuid":%q,"resource_uri":%q},"user_timezone":"Etc/UTC","orchestrator_timezone":"Etc/UTC","remote_location":"synthetic-store","manual_incremental_backup":"off","enable_backup_policy_notifications":false,"enable_retention_policy_notifications":true,"initial_backup":%s,"incremental_backup":{"day_of_month":"17","day_of_week":%s,"hour":"22","minute":"05","month":%s,"repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}},"retention_policy":{"name":"Synthetic retention","rules":%s},"grantees":[],"permissions":[],"tags":[],"meta":{}}`, id, "/api/2.0/backupschedulers/"+id+"/", "Synthetic "+id, kind, "owner-"+id, "/api/2.0/users/owner-"+id+"/", initial, days, month, rules)
}

// additiveDetailWant is an independent raw-member oracle; it does not parse
// or derive expected values from additiveDetailFixture.
func additiveDetailWant(id, kind string, shape int) string {
	base := map[string]string{
		"uuid": fmt.Sprintf("%q", id), "resource_uri": fmt.Sprintf("%q", "/api/2.0/backupschedulers/"+id+"/"),
		"name": fmt.Sprintf("%q", "Synthetic "+id), "type": fmt.Sprintf("%q", kind),
		"is_default": `false`, "is_enabled": `true`,
		"owner":         fmt.Sprintf(`{"uuid":%q,"resource_uri":%q}`, "owner-"+id, "/api/2.0/users/owner-"+id+"/"),
		"user_timezone": `"Etc/UTC"`, "orchestrator_timezone": `"Etc/UTC"`, "remote_location": `"synthetic-store"`,
		"manual_incremental_backup": `"off"`, "enable_backup_policy_notifications": `false`, "enable_retention_policy_notifications": `true`,
		"incremental_backup": `{"day_of_month":"17","hour":"22","minute":"05","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`,
		"retention_policy":   `{"name":"Synthetic retention"}`, "grantees": `[]`, "permissions": `[]`, "tags": `[]`, "meta": `{}`,
	}
	archetypes := map[int]map[string]string{
		1: {"initial_backup": `{}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Mon"],"hour":"22","minute":"05","month":["Jan","Feb","Mar","Apr","May","Jun"],"repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
		2: {"initial_backup": `{}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Mon","Wed","Fri"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
		3: {"initial_backup": `{}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Tue","Thu","Sat","Sun","Mon"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
		4: {"initial_backup": `{"day_of_week":["Wed"],"start_time":{"hour":4,"minute":5},"end_time":{"hour":6,"minute":7}}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Tue"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"day","quantity":0},{"period":"week","quantity":3},{"time_option":1},{"period":"month","quantity":8},{"time_option":2}]}`},
		5: {"initial_backup": `{}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Wed"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
		6: {"initial_backup": `{"day_of_week":["Fri"],"start_time":{"hour":8,"minute":9},"end_time":{"hour":10,"minute":11}}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Tue"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
		7: {"initial_backup": `{}`, "incremental_backup": `{"day_of_month":"17","day_of_week":["Tue","Fri"],"hour":"22","minute":"05","month":"June","repeat":{"hour":"4","minute":"30"},"start_time":{"hour":21,"minute":10},"end_time":{"hour":23,"minute":40}}`, "retention_policy": `{"name":"Synthetic retention","rules":[{"period":"week","quantity":2}]}`},
	}
	for key, value := range archetypes[shape] {
		base[key] = value
	}
	keys := []string{"uuid", "resource_uri", "name", "type", "is_default", "is_enabled", "owner", "user_timezone", "orchestrator_timezone", "remote_location", "manual_incremental_backup", "enable_backup_policy_notifications", "enable_retention_policy_notifications", "initial_backup", "incremental_backup", "retention_policy", "grantees", "permissions", "tags", "meta"}
	var members []string
	for _, key := range keys {
		members = append(members, fmt.Sprintf("%q:%s", key, base[key]))
	}
	return "{" + strings.Join(members, ",") + "}"
}

func compareAdditiveSchedulerMembers(t *testing.T, got BackupScheduler, expected string) {
	t.Helper()
	var want map[string]json.RawMessage
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal("independent expected row literal invalid")
	}
	if len(got) != len(want) {
		t.Fatal("scheduler member count differed")
	}
	for key, w := range want {
		g, ok := got[key]
		if !ok {
			t.Fatal("scheduler member missing")
		}
		var a, b bytes.Buffer
		if json.Compact(&a, g) != nil || json.Compact(&b, w) != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
			t.Fatal("scheduler raw member differed")
		}
	}
}
