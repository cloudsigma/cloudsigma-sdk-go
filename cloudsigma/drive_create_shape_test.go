package cloudsigma_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type shapeBody struct {
	io.Reader
	closed   *int
	closeErr error
}

func (b *shapeBody) Close() error { *b.closed++; return b.closeErr }

type shapeTransport struct {
	calls              int
	requestURL, method string
	query              string
	getBody            bool
	body               []byte
	status             int
	header             http.Header
	response           string
	responseClosed     int
	responseCloseErr   error
	transportErr       error
	cancel             context.CancelFunc
	requestClosed      int
	requestReadErr     error
	requestCloseErr    error
	requestHeaders     http.Header
}

func (w *shapeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	w.requestURL, w.method, w.query = r.URL.String(), r.Method, r.URL.RawQuery
	w.getBody = r.GetBody != nil
	w.requestHeaders = r.Header.Clone()
	if r.Body != nil {
		w.body, w.requestReadErr = io.ReadAll(r.Body)
		w.requestCloseErr = r.Body.Close()
		w.requestClosed++
	}
	if w.cancel != nil {
		w.cancel()
	}
	if w.transportErr != nil {
		return nil, w.transportErr
	}
	h := w.header
	if h == nil {
		h = make(http.Header)
	}
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json")
	}
	return &http.Response{StatusCode: w.status, Header: h, Request: r, ContentLength: int64(len(w.response)),
		Body: &shapeBody{Reader: strings.NewReader(w.response), closed: &w.responseClosed, closeErr: w.responseCloseErr}}, nil
}

type shapeCredentials struct{ calls int }

func (p *shapeCredentials) Retrieve() (sdk.Credentials, error) {
	p.calls++
	return sdk.Credentials{Source: "TokenCredentials", Token: "synthetic"}, nil
}
func (w *shapeTransport) clientWith(p sdk.CredentialsProvider) *sdk.Client {
	return sdk.NewClient(p, sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
}
func (w *shapeTransport) client() *sdk.Client {
	if w.status == 0 {
		w.status = http.StatusCreated
	}
	return w.clientWith(&shapeCredentials{})
}
func shapeSpec() []sdk.DriveCreateSpec {
	return []sdk.DriveCreateSpec{{Media: "disk", Name: "alpha", Size: 1024}}
}
func shapeDecode(t *testing.T, b []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		t.Fatal("request was not one JSON document")
	}
	return v
}
func shapeRequest(t *testing.T, shape sdk.DriveCreateShape, specs []sdk.DriveCreateSpec, want string, wantIDs ...string) {
	t.Helper()
	w := &shapeTransport{response: `{"objects":[{"uuid":"first-id"},{"uuid":"second-id"}]}`}
	if len(wantIDs) == 1 {
		w.response = `{"objects":[{"uuid":"first-id","size":3221225473,"tags":[{"uuid":"tag-a"}],"future":{"opaque":true}}]}`
	}
	if len(wantIDs) > 2 {
		t.Fatal("fixture supports at most two IDs")
	}
	before := append([]sdk.DriveCreateSpec(nil), specs...)
	for i := range specs {
		if specs[i].TagIDs != nil {
			before[i].TagIDs = append([]string{}, specs[i].TagIDs...)
		}
	}
	got, resp, err := w.client().Drives.CreateWithShape(context.Background(), shape, specs)
	if err != nil || resp == nil || resp.StatusCode != http.StatusCreated || len(got) != len(wantIDs) {
		t.Fatal("unexpected synthetic creation acknowledgement")
	}
	for i, id := range wantIDs {
		if got[i] != id {
			t.Fatal("acknowledgement order changed")
		}
	}
	if w.calls != 1 || w.responseClosed != 1 || w.method != http.MethodPost || w.requestURL != "https://example.invalid/custom/api/2.0/drives/" || w.query != "" || w.getBody || w.requestClosed != 1 || w.requestReadErr != nil || w.requestCloseErr != nil {
		t.Fatal("unexpected dispatch, framing, or body lifecycle")
	}
	if w.requestHeaders.Get("Authorization") != "Bearer synthetic" || w.requestHeaders.Get("Accept") != "application/json" || w.requestHeaders.Get("Content-Type") != "application/json" || w.requestHeaders.Get("Accept-Encoding") != "identity" {
		t.Fatal("request headers differ from pinned contract")
	}
	if !reflect.DeepEqual(specs, before) {
		t.Fatal("input specs were changed")
	}
	if !reflect.DeepEqual(shapeDecode(t, w.body), shapeDecode(t, []byte(want))) {
		t.Fatal("request shape, values, types, or order differ from pinned contract")
	}
}
func TestDriveCreateShapeEnvelopes(t *testing.T) {
	shapeRequest(t, sdk.DriveCreateObject, shapeSpec(), `{"media":"disk","name":"alpha","size":1024}`, "first-id")
	shapeRequest(t, sdk.DriveCreateObjects, shapeSpec(), `{"objects":[{"media":"disk","name":"alpha","size":1024}]}`, "first-id")
	shapeRequest(t, sdk.DriveCreateArray, shapeSpec(), `[{"media":"disk","name":"alpha","size":1024}]`, "first-id")
}
func TestDriveCreateShapeOptionsAndOrderedBatch(t *testing.T) {
	specs := []sdk.DriveCreateSpec{
		{Media: "disk", Name: "one", Size: 11, TagIDs: nil},
		{Media: "cdrom", Name: "two", Size: 22, StorageType: "ssd", TagIDs: []string{}},
		{Media: "disk", Name: "three", Size: 33, TagIDs: []string{"123e4567-e89b-12d3-a456-426614174000"}},
	}
	want := `{"objects":[{"media":"disk","name":"one","size":11},{"media":"cdrom","name":"two","size":22,"storage_type":"ssd","tags":[]},{"media":"disk","name":"three","size":33,"tags":["123e4567-e89b-12d3-a456-426614174000"]}]}`
	w := &shapeTransport{response: `{"objects":[{"uuid":"one-id"},{"uuid":"two-id"},{"uuid":"three-id"}]}`}
	got, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, specs)
	if err != nil || resp == nil || !reflect.DeepEqual(got, []string{"one-id", "two-id", "three-id"}) {
		t.Fatal("ordered batch acknowledgement mismatch")
	}
	if w.calls != 1 || w.responseClosed != 1 || w.getBody || w.query != "" || !reflect.DeepEqual(shapeDecode(t, w.body), shapeDecode(t, []byte(want))) {
		t.Fatal("ordered batch wire contract mismatch")
	}
}
func TestDriveCreateShapeMaximumFieldLengths(t *testing.T) {
	name := strings.Repeat("n", 1024)
	media := strings.Repeat("m", 128)
	w := &shapeTransport{response: `{"objects":[{"uuid":"max-id"}]}`}
	_, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: media, Name: name, Size: 1}})
	if err != nil || resp == nil || w.calls != 1 {
		t.Fatal("valid maximum field lengths were rejected")
	}
	want := `{"objects":[{"media":"` + media + `","name":"` + name + `","size":1}]}`
	if !reflect.DeepEqual(shapeDecode(t, w.body), shapeDecode(t, []byte(want))) {
		t.Fatal("maximum field values changed on the wire")
	}
}

func TestDriveCreateShapeWideSize(t *testing.T) {
	var size int64 = 3221225473
	w := &shapeTransport{response: `{"objects":[{"uuid":"wide-id"}]}`}
	_, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "wide", Size: size}})
	if err != nil || resp == nil || w.calls != 1 {
		t.Fatal("wide integer request failed")
	}
	want := `{"objects":[{"media":"disk","name":"wide","size":3221225473}]}`
	if !reflect.DeepEqual(shapeDecode(t, w.body), shapeDecode(t, []byte(want))) {
		t.Fatal("64-bit size was not preserved on the wire")
	}
	if strconv.IntSize == 32 { // Deliberately do not project this value through legacy Drive.Size (int).
		if strings.Contains(string(w.body), "2147483647") {
			t.Fatal("unexpected narrow integer")
		}
	}
}
func TestDriveCreateShapeInvalidBeforeCredentialsOrDispatch(t *testing.T) {
	valid := shapeSpec()
	badUTF8 := string([]byte{0xff})
	cases := []struct {
		name  string
		shape sdk.DriveCreateShape
		specs []sdk.DriveCreateSpec
	}{
		{"zero shape", 0, valid}, {"unknown shape", sdk.DriveCreateShape(255), valid},
		{"empty", sdk.DriveCreateObjects, nil}, {"too many", sdk.DriveCreateObjects, makeSpecs(257)},
		{"zero size", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x"}}},
		{"negative size", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x", Size: -1}}},
		{"blank name", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: " \t", Size: 1}}},
		{"bad utf8 name", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: badUTF8, Size: 1}}},
		{"control media", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "di\x7fsk", Name: "x", Size: 1}}},
		{"long name", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: strings.Repeat("m", 1), Name: strings.Repeat("n", 1025), Size: 1}}},
		{"long media", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: strings.Repeat("m", 129), Name: "x", Size: 1}}},
		{"too many tags", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x", Size: 1, TagIDs: repeatTagIDs(257)}}},
		{"blank storage", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x", Size: 1, StorageType: " \n"}}},
		{"bad tag", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x", Size: 1, TagIDs: []string{"not-uuid"}}}},
		{"duplicate tags", sdk.DriveCreateObjects, []sdk.DriveCreateSpec{{Media: "disk", Name: "x", Size: 1, TagIDs: []string{"123e4567-e89b-12d3-a456-426614174000", "123E4567-E89B-12D3-A456-426614174000"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &shapeTransport{}
			p := &shapeCredentials{}
			got, resp, err := w.clientWith(p).Drives.CreateWithShape(context.Background(), tc.shape, tc.specs)
			if !errors.Is(err, sdk.ErrDriveCreateInvalid) || got != nil || resp != nil || w.calls != 0 || p.calls != 0 {
				t.Fatal("invalid input was not rejected locally")
			}
		})
	}
	w := &shapeTransport{}
	p := &shapeCredentials{}
	var nilCtx context.Context
	_, _, err := w.clientWith(p).Drives.CreateWithShape(nilCtx, sdk.DriveCreateObjects, valid)
	if !errors.Is(err, sdk.ErrDriveCreateInvalid) || w.calls != 0 || p.calls != 0 {
		t.Fatal("nil context reached credentials or dispatch")
	}
	var nilService *sdk.DrivesService
	_, _, err = nilService.CreateWithShape(context.Background(), sdk.DriveCreateObjects, valid)
	if !errors.Is(err, sdk.ErrDriveCreateInvalid) {
		t.Fatal("nil service receiver was not rejected")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w = &shapeTransport{}
	p = &shapeCredentials{}
	_, _, err = w.clientWith(p).Drives.CreateWithShape(ctx, sdk.DriveCreateObjects, valid)
	if !errors.Is(err, context.Canceled) || w.calls != 0 || p.calls != 0 {
		t.Fatal("pre-canceled context reached credentials or dispatch")
	}
	ctx, deadlineCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer deadlineCancel()
	w = &shapeTransport{}
	p = &shapeCredentials{}
	_, _, err = w.clientWith(p).Drives.CreateWithShape(ctx, sdk.DriveCreateObjects, valid)
	if !errors.Is(err, context.DeadlineExceeded) || w.calls != 0 || p.calls != 0 {
		t.Fatal("expired context reached credentials or dispatch")
	}
}
func repeatTagIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1)
	}
	return ids
}

func makeSpecs(n int) []sdk.DriveCreateSpec {
	a := make([]sdk.DriveCreateSpec, n)
	for i := range a {
		a[i] = sdk.DriveCreateSpec{Media: "disk", Name: "x", Size: 1}
	}
	return a
}

func TestDriveCreateShapeSingletonCardinality(t *testing.T) {
	w := &shapeTransport{response: `{"objects":[{"uuid":"a"},{"uuid":"b"}]}`}
	ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObject, []sdk.DriveCreateSpec{{Media: "disk", Name: "one", Size: 1}, {Media: "disk", Name: "two", Size: 2}})
	if !errors.Is(err, sdk.ErrDriveCreateInvalid) || ids != nil || resp != nil || w.calls != 0 {
		t.Fatal("singleton accepted more than one input")
	}
}

func TestDriveCreateShapeMalformedAcknowledgements(t *testing.T) {
	bodies := []struct{ name, body string }{
		{"invalid JSON", `{`}, {"wrong root", `[]`}, {"flat singleton response", `{"uuid":"a"}`}, {"bare list response", `[{"uuid":"a"}]`}, {"extra root", `{"objects":[{"uuid":"a"}],"extra":true}`},
		{"wrong count", `{"objects":[]}`}, {"missing id", `{"objects":[{}]}`}, {"unsafe id", `{"objects":[{"uuid":"../x"}]}`},
		{"duplicate id", `{"objects":[{"uuid":"123e4567-e89b-12d3-a456-426614174000"},{"uuid":"123E4567-E89B-12D3-A456-426614174000"}]}`},
		{"case alias", `{"objects":[{"uuid":"a","UUID":"b"}]}`},
		{"duplicate key", `{"objects":[{"uuid":"a","uuid":"b"}]}`},
		{"trailing data", `{"objects":[{"uuid":"a"}]} {}`},
		{"invalid UTF-8", string([]byte{'{', '"', 'o', 'b', 'j', 'e', 'c', 't', 's', '"', ':', '[', '{', '"', 'u', 'u', 'i', 'd', '"', ':', '"', 0xff, '"', '}', ']', '}'})},
		{"surrogate", `{"objects":[{"uuid":"\ud800"}]}`},
	}
	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			w := &shapeTransport{response: tc.body}
			specs := shapeSpec()
			if tc.name == "duplicate id" {
				specs = append(specs, sdk.DriveCreateSpec{Media: "disk", Name: "beta", Size: 2})
			}
			ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, specs)
			if !errors.Is(err, sdk.ErrDriveCreateResponse) || ids != nil || resp != nil || w.calls != 1 || w.responseClosed != 1 {
				t.Fatal("malformed acknowledgement was not rejected safely")
			}
		})
	}
}
func TestDriveCreateShapeStatusRedirectAndTransportFailure(t *testing.T) {
	t.Run("status", func(t *testing.T) {
		w := &shapeTransport{status: http.StatusBadRequest, response: "synthetic secret body"}
		ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, shapeSpec())
		if err == nil || ids != nil || resp == nil || resp.StatusCode != http.StatusBadRequest || w.calls != 1 || w.responseClosed != 1 || strings.Contains(err.Error(), "secret") {
			t.Fatal("non-success status was not safely reported")
		}
	})
	t.Run("redirect", func(t *testing.T) {
		w := &shapeTransport{status: http.StatusTemporaryRedirect, response: "ignored"}
		ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, shapeSpec())
		if !errors.Is(err, sdk.ErrDriveCreateRedirect) || ids != nil || resp != nil || w.calls != 1 || w.responseClosed != 1 {
			t.Fatal("redirect was followed or retained")
		}
	})
	t.Run("ambiguous transport", func(t *testing.T) {
		w := &shapeTransport{transportErr: errors.New("synthetic credential-like secret")}
		ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, shapeSpec())
		if err == nil || ids != nil || resp != nil || w.calls != 1 || strings.Contains(err.Error(), "secret") {
			t.Fatal("ambiguous result was replayed or leaked")
		}
	})
	t.Run("response close failure", func(t *testing.T) {
		w := &shapeTransport{response: `{"objects":[{"uuid":"a"}]}`, responseCloseErr: errors.New("synthetic close failure")}
		ids, resp, err := w.client().Drives.CreateWithShape(context.Background(), sdk.DriveCreateObjects, shapeSpec())
		if err == nil || ids != nil || resp != nil || w.calls != 1 || w.responseClosed != 1 {
			t.Fatal("close failure retained a success acknowledgement")
		}
	})
	t.Run("canceled after dispatch", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		w := &shapeTransport{response: `{"objects":[{"uuid":"a"}]}`, cancel: cancel}
		ids, resp, err := w.client().Drives.CreateWithShape(ctx, sdk.DriveCreateObjects, shapeSpec())
		if !errors.Is(err, context.Canceled) || ids != nil || resp != nil || w.calls != 1 || w.responseClosed != 1 {
			t.Fatal("cancellation retained an acknowledgement")
		}
	})
}
