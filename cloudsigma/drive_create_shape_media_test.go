package cloudsigma_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type shapeMediaBody struct {
	io.Reader
	closes int
}

func (b *shapeMediaBody) Close() error { b.closes++; return nil }

type shapeMediaCredentials struct{}

func (shapeMediaCredentials) Retrieve() (sdk.Credentials, error) {
	return sdk.Credentials{Source: "TokenCredentials", Token: "synthetic"}, nil
}

func TestDriveCreateShapeResponseMedia(t *testing.T) {
	cases := []struct {
		name   string
		header http.Header
		valid  bool
	}{
		{"valid", http.Header{"Content-Type": []string{"application/json"}}, true},
		{"utf8", http.Header{"Content-Type": []string{"application/json; charset=utf-8"}}, true},
		{"missing", make(http.Header), false},
		{"plain", http.Header{"Content-Type": []string{"text/plain"}}, false},
		{"malformed", http.Header{"Content-Type": []string{"application/json; charset=\""}}, false},
		{"duplicate", http.Header{"Content-Type": []string{"application/json"}, "content-type": []string{"text/plain"}}, false},
		{"charset", http.Header{"Content-Type": []string{"application/json; charset=iso-8859-1"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each subtest gets its own immutable response header fixture.
			rt := &shapeMediaHeaderTransport{header: tc.header.Clone()}
			client := sdk.NewClient(shapeMediaCredentials{}, sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: rt}))
			ids, resp, err := client.Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "alpha", Size: 1}})
			if rt.calls != 1 || rt.body == nil || rt.body.closes != 1 {
				t.Fatal("synthetic response dispatch or close count mismatch")
			}
			if tc.valid {
				if err != nil || resp == nil || resp.StatusCode != http.StatusCreated || len(ids) != 1 || ids[0] != "new-drive" {
					t.Fatal("valid synthetic acknowledgement was rejected")
				}
			} else if !errors.Is(err, sdk.ErrDriveCreateResponse) || ids != nil || resp != nil {
				t.Fatal("invalid media acknowledgement was not rejected safely")
			}
		})
	}
}

type shapeMediaHeaderTransport struct {
	calls  int
	header http.Header
	body   *shapeMediaBody
}

func (w *shapeMediaHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w.calls++
	if req.Method != http.MethodPost || req.URL.String() != "https://example.invalid/custom/api/2.0/drives/" || req.URL.RawQuery != "" {
		return nil, errors.New("unexpected synthetic request")
	}
	if req.Header.Get("Authorization") != "Bearer synthetic" {
		return nil, errors.New("synthetic authorization missing")
	}
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	body := `{"objects":[{"uuid":"new-drive"}]}`
	w.body = &shapeMediaBody{Reader: strings.NewReader(body)}
	return &http.Response{StatusCode: http.StatusCreated, Header: w.header, ContentLength: int64(len(body)), Body: w.body, Request: req}, nil
}
