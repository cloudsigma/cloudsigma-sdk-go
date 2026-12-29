package cloudsigma_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

func TestRawResourcePageGuideServerSummaryShape(t *testing.T) {
	want := map[string]any{"meta": map[string]any{"limit": json.Number("0"), "offset": json.Number("0"), "total_count": json.Number("5")}, "objects": make([]any, 5)}
	for i := range want["objects"].([]any) {
		id, owner := fmt.Sprintf("synthetic-server-%d", i), fmt.Sprintf("synthetic-owner-%d", i)
		want["objects"].([]any)[i] = map[string]any{"name": id, "owner": map[string]any{"resource_uri": "/api/2.0/user/" + owner + "/", "uuid": owner}, "resource_uri": "/api/2.0/servers/" + id + "/", "runtime": nil, "status": "stopped", "uuid": id}
	}
	assertRawPageGuide(t, "/api/2.0/servers/", want, func(c *sdk.Client) (*sdk.RawResourcePage, *sdk.Response, error) {
		return c.Servers.ListSummaryRawPage(context.Background(), &sdk.RawPageOptions{Limit: rawPageGuideInt(0)})
	})
}

func TestRawResourcePageGuideServerDetailShape(t *testing.T) {
	want := map[string]any{"meta": map[string]any{"limit": json.Number("0"), "offset": json.Number("0"), "total_count": json.Number("5")}, "objects": make([]any, 5)}
	for i := range want["objects"].([]any) {
		id, owner := fmt.Sprintf("synthetic-server-%d", i), fmt.Sprintf("synthetic-owner-%d", i)
		want["objects"].([]any)[i] = map[string]any{
			"context": true, "cpu": json.Number("1000"), "cpu_model": nil, "cpu_type": "amd", "cpus_instead_of_cores": false,
			"drives": []any{}, "enable_numa": false, "grantees": []any{}, "hv_relaxed": false, "hv_tsc": false, "hypervisor": "kvm",
			"jobs": []any{}, "mem": json.Number("536870912"), "meta": map[string]any{}, "name": id, "nics": []any{},
			"owner": map[string]any{"resource_uri": "/api/2.0/user/" + owner + "/", "uuid": owner}, "permissions": []any{}, "pubkeys": []any{},
			"requirements": []any{}, "resource_uri": "/api/2.0/servers/" + id + "/", "runtime": nil, "smp": json.Number("1"),
			"status": "stopped", "tags": []any{}, "uuid": id, "vnc_password": fmt.Sprintf("synthetic-vnc-%d", i),
		}
	}
	assertRawPageGuide(t, "/api/2.0/servers/detail/", want, func(c *sdk.Client) (*sdk.RawResourcePage, *sdk.Response, error) {
		return c.Servers.ListDetailRawPage(context.Background(), &sdk.RawPageOptions{Limit: rawPageGuideInt(0)})
	})
}

func TestRawResourcePageGuideDriveDetailShape(t *testing.T) {
	want := map[string]any{"meta": map[string]any{"limit": json.Number("0"), "offset": json.Number("0"), "total_count": json.Number("7")}, "objects": make([]any, 7)}
	for i := range want["objects"].([]any) {
		jobs := []any{}
		if i == 3 {
			jobs = make([]any, 119)
			for j := range jobs {
				jobs[j] = map[string]any{"resource_uri": fmt.Sprintf("/api/2.0/jobs/synthetic-job-%03d/", j), "uuid": fmt.Sprintf("synthetic-job-%03d", j)}
			}
		}
		meta := map[string]any{}
		if i == 0 || i == 3 {
			meta = map[string]any{"description": "synthetic description", "install_notes": "synthetic install notes"}
		}
		id, owner := fmt.Sprintf("synthetic-drive-%d", i), fmt.Sprintf("synthetic-owner-%d", i)
		want["objects"].([]any)[i] = map[string]any{
			"affinities": []any{}, "allow_multimount": false, "grantees": []any{}, "jobs": jobs, "licenses": []any{}, "media": "disk", "meta": meta,
			"mounted_on": []any{}, "name": id, "owner": map[string]any{"resource_uri": "/api/2.0/user/" + owner + "/", "uuid": owner}, "permissions": []any{},
			"resource_uri": "/api/2.0/drives/" + id + "/", "runtime": map[string]any{"is_downloadable": true, "is_snapshotable": true, "is_ephemeral": false, "snapshots_allocated_size": json.Number("9007199254740993"), "storage_type": "synthetic-storage"},
			"size": json.Number("9007199254740995"), "snapshots": []any{}, "status": "unmounted", "storage_type": "synthetic-storage", "tags": []any{}, "uuid": id,
		}
	}
	assertRawPageGuide(t, "/api/2.0/drives/detail/", want, func(c *sdk.Client) (*sdk.RawResourcePage, *sdk.Response, error) {
		return c.Drives.ListDetailRawPage(context.Background(), &sdk.RawPageOptions{Limit: rawPageGuideInt(0)})
	})
}

func assertRawPageGuide(t *testing.T, path string, want map[string]any, call func(*sdk.Client) (*sdk.RawResourcePage, *sdk.Response, error)) {
	t.Helper()
	fixture, err := json.Marshal(want)
	if err != nil {
		t.Fatal("synthetic fixture marshal failed")
	}
	wire := &rawPageGuideWire{t: t, path: path + "?limit=0", body: string(fixture)}
	client := sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: wire}))
	page, response, err := call(client)
	if err != nil || page == nil || response == nil || response.StatusCode != 200 || wire.calls != 1 || wire.closed != 1 {
		t.Fatal("synthetic guide request failed")
	}
	if !bytes.Equal(page.Bytes(), fixture) {
		t.Fatal("raw bytes differ from own synthetic fixture")
	}
	decoder := json.NewDecoder(bytes.NewReader(page.Bytes()))
	decoder.UseNumber()
	var got map[string]any
	if decoder.Decode(&got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("decoded key/type/value/number mismatch")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		t.Fatal("trailing JSON document")
	}
}

type rawPageGuideWire struct {
	t             *testing.T
	path, body    string
	calls, closed int
}

func (w *rawPageGuideWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.RequestURI() != w.path || r.URL.Scheme != "https" || r.URL.Host != "example.invalid" || r.Body != nil || r.GetBody != nil || r.ContentLength != 0 || r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Accept-Encoding") != "identity" {
		w.t.Fatal("guide request contract")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, ContentLength: int64(len(w.body)), Body: &rawPageGuideBody{Reader: strings.NewReader(w.body), wire: w}, Request: r}, nil
}

type rawPageGuideBody struct {
	io.Reader
	wire *rawPageGuideWire
}

func (b *rawPageGuideBody) Close() error { b.wire.closed++; return nil }
func rawPageGuideInt(v int) *int         { return &v }
