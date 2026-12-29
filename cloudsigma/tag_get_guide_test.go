package cloudsigma_test

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

// The guide mentions singular /tag/ in its declaration but shows plural /tags/ in its request example; this test intentionally asserts the existing SDK route only and makes no provider-route claim.
const tagGetGuideFixture = `{
  "meta": {},
  "name": "synthetic-tag-name",
  "owner": {"resource_uri": "/synthetic/tag-owner-uri/", "uuid": "synthetic-tag-owner-id"},
  "resource_uri": "/synthetic/tag-uri/",
  "resources": [
    {"owner": {"resource_uri": "/synthetic/vlan-owner-uri/", "uuid": "synthetic-vlan-owner-id"}, "res_type": "vlan", "resource_uri": "/synthetic/vlan-uri/", "uuid": "synthetic-vlan-id"},
    {"owner": {"resource_uri": "/synthetic/drive-owner-uri/", "uuid": "synthetic-drive-owner-id"}, "res_type": "drive", "resource_uri": "/synthetic/drive-uri/", "uuid": "synthetic-drive-id"},
    {"owner": {"resource_uri": "/synthetic/server-a-owner-uri/", "uuid": "synthetic-server-a-owner-id"}, "res_type": "server", "resource_uri": "/synthetic/server-a-uri/", "uuid": "synthetic-server-a-id"},
    {"owner": {"resource_uri": "/synthetic/server-b-owner-uri/", "uuid": "synthetic-server-b-owner-id"}, "res_type": "server", "resource_uri": "/synthetic/server-b-uri/", "uuid": "synthetic-server-b-id"},
    {"owner": {"resource_uri": "/synthetic/ip-owner-uri/", "uuid": "synthetic-ip-owner-id"}, "res_type": "ip", "resource_uri": "/synthetic/ip-uri/", "uuid": "synthetic-ip-id"}
  ],
  "uuid": "synthetic-tag-id"
}`

func TestTagGetGuideTypedProjection(t *testing.T) {
	wire := &tagGetGuideWire{t: t, body: tagGetGuideFixture}
	client := tagGetGuideClient(wire)
	got, response, err := client.Tags.Get(context.Background(), "synthetic-request-id")
	if err != nil || got == nil || response == nil || response.StatusCode != http.StatusOK || wire.calls != 1 || wire.closed != 1 {
		t.Fatal("synthetic tag read did not complete exactly once")
	}
	want := &sdk.Tag{
		Meta: map[string]interface{}{}, Name: "synthetic-tag-name",
		Owner:       &sdk.ResourceLink{ResourceURI: "/synthetic/tag-owner-uri/", UUID: "synthetic-tag-owner-id"},
		ResourceURI: "/synthetic/tag-uri/",
		Resources: []sdk.TagResource{
			{Owner: &sdk.ResourceLink{ResourceURI: "/synthetic/vlan-owner-uri/", UUID: "synthetic-vlan-owner-id"}, ResourceType: "vlan", ResourceURI: "/synthetic/vlan-uri/", UUID: "synthetic-vlan-id"},
			{Owner: &sdk.ResourceLink{ResourceURI: "/synthetic/drive-owner-uri/", UUID: "synthetic-drive-owner-id"}, ResourceType: "drive", ResourceURI: "/synthetic/drive-uri/", UUID: "synthetic-drive-id"},
			{Owner: &sdk.ResourceLink{ResourceURI: "/synthetic/server-a-owner-uri/", UUID: "synthetic-server-a-owner-id"}, ResourceType: "server", ResourceURI: "/synthetic/server-a-uri/", UUID: "synthetic-server-a-id"},
			{Owner: &sdk.ResourceLink{ResourceURI: "/synthetic/server-b-owner-uri/", UUID: "synthetic-server-b-owner-id"}, ResourceType: "server", ResourceURI: "/synthetic/server-b-uri/", UUID: "synthetic-server-b-id"},
			{Owner: &sdk.ResourceLink{ResourceURI: "/synthetic/ip-owner-uri/", UUID: "synthetic-ip-owner-id"}, ResourceType: "ip", ResourceURI: "/synthetic/ip-uri/", UUID: "synthetic-ip-id"},
		},
		UUID: "synthetic-tag-id",
	}
	if !reflect.DeepEqual(got, want) || got.Meta == nil || got.Resources == nil || len(got.Resources) != 5 {
		t.Fatal("typed Tag projection differs from explicit synthetic expectation")
	}
}

func TestTagGetGuidePresence(t *testing.T) {
	cases := []struct {
		name, body            string
		metaNil, resourcesNil bool
	}{
		{"missing", `{"name":"synthetic-presence"}`, true, true},
		{"null", `{"meta":null,"resources":null}`, true, true},
		{"empty", `{"meta":{},"resources":[]}`, false, false},
	}
	for _, tc := range cases {
		wire := &tagGetGuideWire{t: t, body: tc.body}
		got, response, err := tagGetGuideClient(wire).Tags.Get(context.Background(), "synthetic-request-id")
		if err != nil || got == nil || response == nil || response.StatusCode != http.StatusOK || wire.calls != 1 || wire.closed != 1 {
			t.Fatalf("%s presence response failed", tc.name)
		}
		if (got.Meta == nil) != tc.metaNil || (got.Resources == nil) != tc.resourcesNil {
			t.Fatalf("%s map/slice presence mismatch", tc.name)
		}
		if tc.name == "empty" && (len(got.Meta) != 0 || len(got.Resources) != 0) {
			t.Fatal("explicit empty map/slice did not remain empty")
		}
	}
	wire := &tagGetGuideWire{t: t, body: `{"meta":{"label":"synthetic-value","enabled":true},"name":"synthetic-meta","unknown_extension":"intentionally-dropped"}`}
	got, response, err := tagGetGuideClient(wire).Tags.Get(context.Background(), "synthetic-request-id")
	want := &sdk.Tag{Name: "synthetic-meta", Meta: map[string]interface{}{"label": "synthetic-value", "enabled": true}}
	if err != nil || got == nil || response == nil || response.StatusCode != http.StatusOK || wire.calls != 1 || wire.closed != 1 || !reflect.DeepEqual(got, want) {
		t.Fatal("metadata projection mismatch")
	}
	// unknown_extension is intentionally omitted by typed Tag projection; this is not a raw-preservation claim.
}

func TestTagGetGuideErrors(t *testing.T) {
	wire := &tagGetGuideWire{t: t, body: `{}`}
	got, response, err := tagGetGuideClient(wire).Tags.Get(context.Background(), "")
	if err != sdk.ErrEmptyArgument || got != nil || response != nil || wire.calls != 0 {
		t.Fatal("empty identifier should fail before dispatch")
	}
	wire = &tagGetGuideWire{t: t, body: `{"name":`}
	got, response, err = tagGetGuideClient(wire).Tags.Get(context.Background(), "synthetic-request-id")
	if err == nil || got != nil || response != nil || wire.calls != 1 || wire.closed != 1 {
		t.Fatal("malformed JSON should fail and close the response")
	}
	wire = &tagGetGuideWire{t: t, status: http.StatusForbidden, body: `{"error":"synthetic-safe-error"}`}
	got, response, err = tagGetGuideClient(wire).Tags.Get(context.Background(), "synthetic-request-id")
	if err == nil || got != nil || response == nil || response.StatusCode != http.StatusForbidden || wire.calls != 1 || wire.closed != 1 {
		t.Fatal("error status should return no Tag and close the response")
	}
}

type tagGetGuideWire struct {
	t                     *testing.T
	body                  string
	status, calls, closed int
}

func tagGetGuideClient(wire *tagGetGuideWire) *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: wire}))
}

func (w *tagGetGuideWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "example.invalid" || r.URL.RequestURI() != "/api/2.0/tags/synthetic-request-id/" || (r.Body != nil && r.Body != http.NoBody) || r.ContentLength != 0 || r.Header.Get("Authorization") != "Bearer synthetic" {
		w.t.Fatal("unexpected synthetic Tag.Get request contract")
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: &tagGetGuideBody{Reader: strings.NewReader(w.body), wire: w}, Request: r}, nil
}

type tagGetGuideBody struct {
	io.Reader
	wire *tagGetGuideWire
}

func (b *tagGetGuideBody) Close() error { b.wire.closed++; return nil }
