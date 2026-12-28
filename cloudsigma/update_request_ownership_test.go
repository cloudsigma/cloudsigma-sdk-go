package cloudsigma

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type legacyUpdateTransport struct {
	calls int
}

func (f *legacyUpdateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	if r.Method != http.MethodPut || r.URL.RawQuery != "" {
		return nil, io.ErrUnexpectedEOF
	}
	if r.URL.Path == "/api/2.0/drives/target-id/" {
		var got map[string]json.RawMessage
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return nil, err
		}
		if _, ok := got["uuid"]; ok {
			return nil, io.ErrUnexpectedEOF
		}
	} else if r.URL.Path == "/api/2.0/servers/target-id/" {
		var got map[string]json.RawMessage
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return nil, err
		}
		if _, ok := got["uuid"]; ok {
			return nil, io.ErrUnexpectedEOF
		}
	} else {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"uuid":"target-id"}`))}, nil
}

func legacyUpdateClient(f *legacyUpdateTransport) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: f}))
}

func TestLegacyUpdateOwnership(t *testing.T) {
	t.Run("drive caller UUID", func(t *testing.T) {
		f := new(legacyUpdateTransport)
		model := &Drive{UUID: "caller-id", Name: "synthetic"}
		input := &DriveUpdateRequest{Drive: model}
		_, _, err := legacyUpdateClient(f).Drives.Update(context.Background(), "target-id", input)
		if err != nil {
			t.Fatal("update failed")
		}
		if input.Drive != model || model.UUID != "caller-id" {
			t.Fatal("drive request mutated caller-owned model")
		}
		if f.calls != 1 {
			t.Fatal("drive dispatch count", f.calls)
		}
	})
	t.Run("server caller UUID", func(t *testing.T) {
		f := new(legacyUpdateTransport)
		model := &Server{UUID: "caller-id", Name: "synthetic"}
		input := &ServerUpdateRequest{Server: model}
		_, _, err := legacyUpdateClient(f).Servers.Update(context.Background(), "target-id", input)
		if err != nil {
			t.Fatal("update failed")
		}
		if input.Server != model || model.UUID != "caller-id" {
			t.Fatal("server request mutated caller-owned model")
		}
		if f.calls != 1 {
			t.Fatal("server dispatch count", f.calls)
		}
	})
}

func TestLegacyUpdateInvalid(t *testing.T) {
	f := new(legacyUpdateTransport)
	c := legacyUpdateClient(f)
	t.Run("nil drive wrapper", func(t *testing.T) {
		if _, _, err := c.Drives.Update(context.Background(), "target-id", nil); err != ErrEmptyPayloadNotAllowed {
			t.Fatal("unexpected drive wrapper error")
		}
	})
	t.Run("nil drive model", func(t *testing.T) {
		defer func() {
			if recover() != nil {
				t.Fatal("nil embedded drive caused panic")
			}
		}()
		if _, _, err := c.Drives.Update(context.Background(), "target-id", &DriveUpdateRequest{}); err != ErrEmptyPayloadNotAllowed {
			t.Fatal("unexpected nil drive model error")
		}
	})
	t.Run("nil server wrapper", func(t *testing.T) {
		if _, _, err := c.Servers.Update(context.Background(), "target-id", nil); err != ErrEmptyPayloadNotAllowed {
			t.Fatal("unexpected server wrapper error")
		}
	})
	t.Run("nil server model", func(t *testing.T) {
		defer func() {
			if recover() != nil {
				t.Fatal("nil embedded server caused panic")
			}
		}()
		if _, _, err := c.Servers.Update(context.Background(), "target-id", &ServerUpdateRequest{}); err != ErrEmptyPayloadNotAllowed {
			t.Fatal("unexpected nil server model error")
		}
	})
	if f.calls != 0 {
		t.Fatal("invalid request dispatched")
	}
}
