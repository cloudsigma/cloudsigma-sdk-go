package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type libraryGuideCredentials struct{ calls int }

func (p *libraryGuideCredentials) Retrieve() (Credentials, error) {
	p.calls++
	return Credentials{Source: TokenCredentialsName, Token: "synthetic-library-guide-token"}, nil
}

type libraryGuideBody struct {
	reader *strings.Reader
	closed int
}

func (b *libraryGuideBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *libraryGuideBody) Close() error               { b.closed++; return nil }

func TestLibraryDriveRawGuideExamples(t *testing.T) {
	// The docs' exact duplicate examples are at:
	// https://docs.cloudsigma.com/en/latest/libdrives.html#list-single-drive pre:4
	// https://docs.cloudsigma.com/en/latest/libdrives.html#recognizing-library-drives pre:8
	// There are 70 cited path references, but only 35 unique paths.
	const fixture = `{
  "affinities": [],
  "allow_multimount": true,
  "arch": "x86_64",
  "category": ["synthetic-category"],
  "description": "Synthetic library drive fixture.",
  "distribution": null,
  "favourite": false,
  "image_type": "disk",
  "install_notes": "Synthetic install notes.",
  "jobs": [],
  "licenses": [
    {"amount": 2, "license": {"burstable": true, "long_name": "Synthetic Standard", "name": "synthetic-standard", "resource_uri": "/api/2.0/licenses/standard/", "type": "volume", "user_metric": "storage"}, "user": null},
    {"amount": 1, "license": {"burstable": false, "long_name": "Synthetic Premium", "name": "synthetic-premium", "resource_uri": "/api/2.0/licenses/premium/", "type": "volume", "user_metric": "storage"}, "user": null}
  ],
  "media": "disk",
  "meta": {},
  "mounted_on": [],
  "name": "Synthetic Guide Image",
  "os": "Synthetic OS",
  "owner": null,
  "paid": false,
  "resource_uri": "/api/2.0/libdrives/8d4b8d3e-54b2-4a7c-9d2f-2e7a0c5f1b63/",
  "size": 1073741824,
  "status": "available",
  "storage_type": null,
  "tags": [],
  "url": "https://images.example.test/synthetic-guide.img",
  "uuid": "8d4b8d3e-54b2-4a7c-9d2f-2e7a0c5f1b63",
  "version": null
}`
	const expected = `{
  "affinities": [],
  "allow_multimount": true,
  "arch": "x86_64",
  "category": ["synthetic-category"],
  "description": "Synthetic library drive fixture.",
  "distribution": null,
  "favourite": false,
  "image_type": "disk",
  "install_notes": "Synthetic install notes.",
  "jobs": [],
  "licenses": [
    {"amount": 2, "license": {"burstable": true, "long_name": "Synthetic Standard", "name": "synthetic-standard", "resource_uri": "/api/2.0/licenses/standard/", "type": "volume", "user_metric": "storage"}, "user": null},
    {"amount": 1, "license": {"burstable": false, "long_name": "Synthetic Premium", "name": "synthetic-premium", "resource_uri": "/api/2.0/licenses/premium/", "type": "volume", "user_metric": "storage"}, "user": null}
  ],
  "media": "disk",
  "meta": {},
  "mounted_on": [],
  "name": "Synthetic Guide Image",
  "os": "Synthetic OS",
  "owner": null,
  "paid": false,
  "resource_uri": "/api/2.0/libdrives/8d4b8d3e-54b2-4a7c-9d2f-2e7a0c5f1b63/",
  "size": 1073741824,
  "status": "available",
  "storage_type": null,
  "tags": [],
  "url": "https://images.example.test/synthetic-guide.img",
  "uuid": "8d4b8d3e-54b2-4a7c-9d2f-2e7a0c5f1b63",
  "version": null
}`

	for _, section := range []string{"libdrives4", "libdrives8"} {
		t.Run(section, func(t *testing.T) {
			const id = "8d4b8d3e-54b2-4a7c-9d2f-2e7a0c5f1b63"
			provider := &libraryGuideCredentials{}
			body := &libraryGuideBody{reader: strings.NewReader(fixture)}
			dispatches := 0
			c := NewClient(provider, WithEndpoint("https://api.example.test/api/2.0/"), WithHTTPClient(&http.Client{Transport: availabilityWire(func(q *http.Request) (*http.Response, error) {
				dispatches++
				if q.Method != http.MethodGet || q.URL.RequestURI() != "/api/2.0/libdrives/"+id+"/" || q.URL.RawQuery != "" || (q.Body != nil && q.Body != http.NoBody) || q.ContentLength != 0 || q.Header.Get("Authorization") != "Bearer synthetic-library-guide-token" {
					t.Fatal("unexpected synthetic library-drive request")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: body, Request: q}, nil
			})}))

			got, response, err := c.LibraryDrives.GetRaw(context.Background(), id)
			if err != nil || response == nil || response.StatusCode != http.StatusOK || got == nil {
				t.Fatal("synthetic raw GET did not return HTTP 200")
			}
			var oracle map[string]json.RawMessage
			if err := json.Unmarshal([]byte(expected), &oracle); err != nil {
				t.Fatal("independent expected JSON is invalid")
			}
			if len(*got) != len(oracle) {
				t.Fatal("raw member count differs from expected")
			}
			for key, want := range oracle {
				value, ok := (*got)[key]
				if !ok {
					t.Fatal("expected raw member is absent")
				}
				var compactGot, compactWant bytes.Buffer
				if err := json.Compact(&compactGot, value); err != nil {
					t.Fatal("returned raw member is invalid JSON")
				}
				if err := json.Compact(&compactWant, want); err != nil {
					t.Fatal("expected raw member is invalid JSON")
				}
				if !bytes.Equal(compactGot.Bytes(), compactWant.Bytes()) {
					t.Fatal("raw member differs from expected value")
				}
			}
			if dispatches != 1 || provider.calls != 1 || body.closed != 1 {
				t.Fatal("unexpected dispatch, credential retrieval, or response close count")
			}
		})
	}
}
