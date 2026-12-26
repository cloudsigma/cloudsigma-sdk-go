package cloudsigma_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

type cloneProbeBody struct {
	r     io.Reader
	close func()
}

func (b *cloneProbeBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *cloneProbeBody) Close() error               { b.close(); return nil }

type cloneProbeTransport struct {
	status        int
	body          string
	calls, closes int
	mu            sync.Mutex
}

func (w *cloneProbeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	return &http.Response{StatusCode: w.status, Header: make(http.Header), Body: &cloneProbeBody{r: strings.NewReader(w.body), close: func() { w.mu.Lock(); w.closes++; w.mu.Unlock() }}, Request: r}, nil
}
func cloneProbeClient(w http.RoundTripper) *sdk.Client {
	return sdk.NewClient(sdk.NewTokenCredentialsProvider("private"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: w}))
}

const cloneAck = `{"uuid":"drive-1","resource_uri":"/api/2.0/drives/drive-1/"}`

func TestSnapshotCloneStatusesAndRedirects(t *testing.T) {
	for _, code := range []int{200, 201, 202, 400, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			body := cloneAck
			if code >= 400 {
				body = `[{"error_message":"rejected","error_point":"","error_type":"request"}]`
			}
			w := &cloneProbeTransport{status: code, body: body}
			v, resp, err := cloneProbeClient(w).Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
			if code == 202 {
				if err != nil || v == nil || resp.StatusCode != 202 {
					t.Fatalf("success: %v", err)
				}
			} else if code >= 400 {
				var apiErr *sdk.ErrorResponse
				if !errors.As(err, &apiErr) || resp == nil || resp.StatusCode != code || v != nil {
					t.Fatalf("compat error %T %v", err, err)
				}
			} else if err == nil || v != nil || resp == nil {
				t.Fatalf("unexpected accepted status: %v", err)
			}
			if w.calls != 1 || w.closes != 1 {
				t.Fatalf("ownership calls=%d closes=%d", w.calls, w.closes)
			}
		})
	}
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			w := &cloneProbeTransport{status: code, body: "redirect"}
			_, _, err := cloneProbeClient(w).Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
			if !errors.Is(err, sdk.ErrSnapshotCloneRedirect) || w.calls != 1 || w.closes != 1 {
				t.Fatalf("redirect err=%v calls=%d closes=%d", err, w.calls, w.closes)
			}
		})
	}
}
func TestSnapshotCloneIdentityAndSanitizedErrors(t *testing.T) {
	for _, body := range []string{
		`{"resource_uri":"/api/2.0/drives/drive-1/"}`,
		`{"uuid":"../other"}`, `{"uuid":"drive-1","resource_uri":"/api/2.0/drives/other/drives/drive-1/"}`,
		`{"uuid":"x","resource_uri":"/api/2.0/drives/xx/"}`, `{"uuid":"drive-1","UUID":"drive-2"}`,
		`{"uuid":"drive-1","Resource_uri":"/api/2.0/drives/drive-1/"}`, `{"uuid":"drive-1","resource_uri":"/api/2.0/drives/drive-1//"}`,
		`{"uuid":"drive-1"} {}`, strings.Repeat(" ", 4<<20) + "{}",
	} {
		w := &cloneProbeTransport{status: 202, body: body}
		v, _, err := cloneProbeClient(w).RemoteSnapshots.CloneWithOptions(context.Background(), "snap-1", nil)
		if err == nil || v != nil || w.calls != 1 || w.closes != 1 {
			t.Fatalf("body %q err=%v calls=%d closes=%d", body[:min(len(body), 64)], err, w.calls, w.closes)
		}
	}
	sentinel := errors.New("private URL and token in transport error")
	w := &cloneProbeTransport{status: 0}
	// A transport failure is represented by a separate RoundTripper below.
	_, _, err := cloneProbeClient(&cloneErrorTransport{err: sentinel}).Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
	if !errors.Is(err, sentinel) || strings.Contains(err.Error(), sentinel.Error()) || strings.Contains(err.Error(), "snap-1") {
		t.Fatalf("unsafe error: %v", err)
	}
	_ = w
}

type cloneErrorTransport struct{ err error }

func (w *cloneErrorTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, w.err }

type cloneFailReader struct{ err error }

func (r cloneFailReader) Read([]byte) (int, error) { return 0, r.err }

type cloneBodyTransport struct {
	probe  *cloneProbeTransport
	reader io.Reader
}

func (w *cloneBodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w.probe.mu.Lock()
	w.probe.calls++
	w.probe.mu.Unlock()
	return &http.Response{StatusCode: 202, Header: make(http.Header), Body: &cloneProbeBody{r: w.reader, close: func() { w.probe.mu.Lock(); w.probe.closes++; w.probe.mu.Unlock() }}, Request: r}, nil
}
func TestSnapshotCloneReaderFailureAndNoProgress(t *testing.T) {
	for _, reader := range []io.Reader{cloneFailReader{errors.New("private reader detail")}, cloneFailReader{nil}} {
		w := &cloneProbeTransport{status: 202}
		client := sdk.NewClient(sdk.NewTokenCredentialsProvider("private"), sdk.WithEndpoint("https://example.invalid/api/2.0/"), sdk.WithHTTPClient(&http.Client{Transport: &cloneBodyTransport{probe: w, reader: reader}}))
		_, _, err := client.Snapshots.CloneWithOptions(context.Background(), "snap-1", nil)
		if err == nil || strings.Contains(err.Error(), "private reader detail") || w.calls != 1 || w.closes != 1 {
			t.Fatalf("reader err=%v calls=%d closes=%d", err, w.calls, w.closes)
		}
	}
}

func TestSnapshotCloneCallerOptionsImmutableAndConcurrent(t *testing.T) {
	name := "disk"
	affinity := []string{"a"}
	opts := &sdk.SnapshotCloneOptions{Name: &name, Affinities: &affinity, Avoid: []string{"host-a"}}
	w := &cloneProbeTransport{status: 202, body: cloneAck}
	c := cloneProbeClient(w)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := c.Snapshots.CloneWithOptions(context.Background(), "snap-1", opts)
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if name != "disk" || len(affinity) != 1 || affinity[0] != "a" || len(opts.Avoid) != 1 || w.calls != 8 || w.closes != 8 {
		t.Fatalf("mutated or ownership: %#v calls=%d closes=%d", opts, w.calls, w.closes)
	}
}
