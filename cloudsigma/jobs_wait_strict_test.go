package cloudsigma

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type strictWaitWire struct {
	calls, closes int
	status        int
	loc           string
	body          string
	cancel        context.CancelFunc
	callback      int
	entered       chan struct{}
}

type strictWaitBody struct {
	r io.Reader
	w *strictWaitWire
}

func (b *strictWaitBody) Read(p []byte) (int, error) {
	n, e := b.r.Read(p)
	if b.w.cancel != nil {
		b.w.cancel()
	}
	return n, e
}
func (b *strictWaitBody) Close() error { b.w.closes++; return nil }
func (w *strictWaitWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if w.entered != nil {
		select {
		case w.entered <- struct{}{}:
		default:
		}
	}
	if r.Method != http.MethodGet || r.URL.Path != "/api/2.0/jobs/"+jobTestID+"/" || r.URL.RawQuery != "" {
		return nil, io.ErrUnexpectedEOF
	}
	if r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("User-Agent") != defaultUserAgent {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: w.status, Header: http.Header{"Location": []string{w.loc}}, Body: &strictWaitBody{r: strings.NewReader(w.body), w: w}, Request: r}, nil
}

func TestJobsWaitStrictRedirectIsSingleWireSend(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		for _, loc := range []string{"/api/2.0/jobs/other/", "https://elsewhere.invalid/jobs/"} {
			t.Run(http.StatusText(code)+loc, func(t *testing.T) {
				w := &strictWaitWire{status: code, loc: loc}
				c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w, CheckRedirect: func(*http.Request, []*http.Request) error { w.callback++; return nil }}))
				_, _, err := c.Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1})
				if err == nil || w.calls != 1 || w.closes != 1 || w.callback != 0 {
					t.Fatalf("err=%v calls=%d closes=%d callback=%d", err, w.calls, w.closes, w.callback)
				}
			})
		}
	}
}

func TestJobsWaitCancellationAfterSuccessfulReadWins(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &strictWaitWire{status: 200, body: successWait, cancel: cancel}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
	got, resp, err := c.Jobs.Wait(ctx, jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1})
	if err == nil || resp == nil || got == nil || w.calls != 1 || w.closes != 1 {
		t.Fatalf("got=%v resp=%v err=%v calls=%d closes=%d", got, resp, err, w.calls, w.closes)
	}
}

func TestJobsWaitCancellationBetweenPollsRetainsLastRecord(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &strictWaitWire{status: 200, body: pendingWait, entered: make(chan struct{}, 1)}
	c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
	done := make(chan error, 1)
	go func() {
		_, _, err := c.Jobs.Wait(ctx, jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: 30 * time.Millisecond, MaxPolls: 4})
		done <- err
	}()
	<-w.entered
	cancel()
	select {
	case err := <-done:
		if err == nil || w.calls != 1 || w.closes != 1 {
			t.Fatalf("err=%v calls=%d closes=%d", err, w.calls, w.closes)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not cancel")
	}
}

func TestJobsWaitBoundsTotalChildrenAndDepth(t *testing.T) {
	child := `{"state":"started","data":{"progress":1}}`
	many := strings.TrimSuffix(strings.Repeat(child+",", 257), ",")
	breadth := `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[` + many + `]}`
	if _, ok := boundedJSONArray(jsonRaw(breadth), jobsWaitMaxChildren); ok {
		t.Fatal("oversized breadth accepted")
	}
	deep := `{"state":"started","data":{"progress":1}}`
	for i := 0; i < jobsWaitMaxDepth+1; i++ {
		deep = `{"state":"started","data":{"progress":1},"children":[` + deep + `]}`
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"uuid":"`+jobTestID+`","state":"success","data":{"progress":100},"children":[`+deep+`]}`), &root); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectJob(root, jobTestID, true, 0, new(int)); err == nil {
		t.Fatal("over-depth tree accepted")
	}
}

func jsonRaw(s string) json.RawMessage { return json.RawMessage(s) }
