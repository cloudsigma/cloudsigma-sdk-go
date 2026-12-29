package cloudsigma_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

// Capture the request submitted by the public service, not a re-encoding of its input.
type driveGuideTransport struct {
	t             *testing.T
	calls, closed int
	body          []byte
	ack           string
	failure       error
}

type driveGuideBody struct {
	io.Reader
	wire *driveGuideTransport
}

func (b driveGuideBody) Close() error {
	b.wire.closed++
	return nil
}

func (w *driveGuideTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if w.calls != 1 || r.Method != http.MethodPost || r.URL.String() != "https://example.invalid/custom/api/2.0/drives/" {
		w.t.Error("unexpected drive create dispatch")
	}
	if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
		w.t.Error("unexpected drive create headers")
	}
	if r.Body == nil || r.Body == http.NoBody {
		return nil, errors.New("missing drive create request body")
	}
	body, err := io.ReadAll(r.Body)
	closeErr := r.Body.Close()
	if err != nil || closeErr != nil {
		return nil, errors.New("could not consume drive create request")
	}
	w.body = body
	if w.failure != nil {
		return nil, w.failure
	}
	return &http.Response{
		StatusCode: http.StatusCreated, Request: r, Header: make(http.Header),
		Body: driveGuideBody{Reader: strings.NewReader(w.ack), wire: w},
	}, nil
}

func (w *driveGuideTransport) client() *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("synthetic"),
		sdk.WithEndpoint("https://example.invalid/custom/api/2.0/"),
		sdk.WithHTTPClient(&http.Client{Transport: w}))
}

func driveGuideJSON(t *testing.T, data []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value any
	if d.Decode(&value) != nil || d.Decode(new(any)) != io.EOF {
		t.Fatal("expected a single JSON document")
	}
	return value
}

func checkDriveGuideCreate(t *testing.T, drives []sdk.Drive, want, ack string, ids ...string) {
	t.Helper()
	// The only reference field populated by these cases is an empty, non-nil tag slice.
	before := append([]sdk.Drive(nil), drives...)
	for i := range before {
		if drives[i].Tags != nil {
			before[i].Tags = append([]sdk.Tag{}, drives[i].Tags...)
		}
	}
	input := &sdk.DriveCreateRequest{Drives: drives}
	wire := &driveGuideTransport{t: t, ack: ack}
	got, resp, err := wire.client().Drives.Create(context.Background(), input)
	if err != nil || resp == nil || resp.StatusCode != http.StatusCreated || len(got) != len(ids) || len(got) != len(before) {
		t.Fatal("unexpected create acknowledgement")
	}
	for i, id := range ids {
		if got[i].UUID != id {
			t.Fatalf("unexpected acknowledgement at index %d", i)
		}
	}
	if wire.calls != 1 || wire.closed != 1 {
		t.Fatal("expected one POST and one response close")
	}
	if !reflect.DeepEqual(input.Drives, before) || !reflect.DeepEqual(drives, before) {
		t.Fatal("create changed the caller's drives")
	}
	if !reflect.DeepEqual(driveGuideJSON(t, wire.body), driveGuideJSON(t, []byte(want))) {
		t.Fatal("drive create envelope, field type, value or order changed")
	}
}

// The documented objects envelope is distinct from a bare array or singleton.
// These synthetic acknowledgements say nothing about resource readiness.
func TestDriveCreateGuideEnvelope(t *testing.T) {
	t.Run("ordered batch", func(t *testing.T) {
		checkDriveGuideCreate(t, []sdk.Drive{
			{Media: "disk", Name: "alpha", Size: 1024},
			{Media: "cdrom", Name: "beta", Size: 2048},
			{Media: "disk", Name: "gamma", Size: 3072},
			{Media: "disk", Name: "delta", Size: 4096},
			{Media: "disk", Name: "epsilon", Size: 5120},
		}, `{"objects":[
			{"media":"disk","name":"alpha","size":1024},
			{"media":"cdrom","name":"beta","size":2048},
			{"media":"disk","name":"gamma","size":3072},
			{"media":"disk","name":"delta","size":4096},
			{"media":"disk","name":"epsilon","size":5120}
		]}`, `{"objects":[{"uuid":"a"},{"uuid":"b"},{"uuid":"c"},{"uuid":"d"},{"uuid":"e"}]}`, "a", "b", "c", "d", "e")
	})
	t.Run("storage type", func(t *testing.T) {
		checkDriveGuideCreate(t, []sdk.Drive{{Media: "disk", Name: "typed", Size: 8192, StorageType: "ssd"}},
			`{"objects":[{"media":"disk","name":"typed","size":8192,"storage_type":"ssd"}]}`,
			`{"objects":[{"uuid":"typed-id"}]}`, "typed-id")
	})
	t.Run("legacy omissions", func(t *testing.T) {
		// This documents omitempty, not a promise that an incomplete drive is writable.
		checkDriveGuideCreate(t, []sdk.Drive{{Name: "omitted", Size: 0, AllowMultimount: false, Tags: []sdk.Tag{}}},
			`{"objects":[{"name":"omitted"}]}`, `{"objects":[{"uuid":"omitted-id"}]}`, "omitted-id")
	})
	if strconv.IntSize == 64 {
		t.Run("integer beyond float precision", func(t *testing.T) {
			var size int64 = 9007199254740993
			checkDriveGuideCreate(t, []sdk.Drive{{Name: "wide", Media: "disk", Size: int(size)}},
				`{"objects":[{"name":"wide","media":"disk","size":9007199254740993}]}`,
				`{"objects":[{"uuid":"wide-id"}]}`, "wide-id")
		})
	}
}

func TestDriveCreateGuideNoReplay(t *testing.T) {
	failure := errors.New("synthetic failure after reading request")
	wire := &driveGuideTransport{t: t, failure: failure}
	client := wire.client()
	ctx := context.Background()
	got, resp, err := client.Drives.Create(ctx, nil)
	if !errors.Is(err, sdk.ErrEmptyPayloadNotAllowed) || got != nil || resp != nil || wire.calls != 0 {
		t.Fatal("nil payload must fail locally")
	}
	request := &sdk.DriveCreateRequest{Drives: []sdk.Drive{{Name: "uncertain"}}}
	got, resp, err = client.Drives.Create(ctx, request)
	if !errors.Is(err, failure) || got != nil || resp != nil || wire.calls != 1 || len(wire.body) == 0 {
		t.Fatal("an uncertain create must return the failure without another dispatch")
	}
}
