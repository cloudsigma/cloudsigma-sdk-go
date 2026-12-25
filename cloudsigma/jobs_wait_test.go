package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type waitWire struct {
	t             *testing.T
	bodies        []string
	calls, closed int
	entered       chan struct{}
}

func (w *waitWire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.calls++
	if r.Method != http.MethodGet || r.URL.Path != "/api/2.0/jobs/"+jobTestID+"/" || r.URL.RawQuery != "" {
		w.t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
	}
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		if len(b) != 0 {
			w.t.Fatal("unexpected request body")
		}
	}
	if w.entered != nil {
		select {
		case w.entered <- struct{}{}:
		default:
		}
	}
	if e := r.Context().Err(); e != nil {
		return nil, e
	}
	if len(w.bodies) == 0 {
		w.t.Fatal("unexpected extra request")
	}
	body := w.bodies[0]
	w.bodies = w.bodies[1:]
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: &waitBody{Reader: strings.NewReader(body), owner: w}, Request: r}, nil
}

type waitBody struct {
	*strings.Reader
	owner *waitWire
}

func (b *waitBody) Close() error { b.owner.closed++; return nil }
func waitClientWith(w *waitWire) *Client {
	return NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: w}))
}

const pendingWait = `{"uuid":"` + jobTestID + `","state":"started","data":{"progress":20},"children":[]}`
const successWait = `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[]}`

func TestJobsWaitPollsAndReturnsRawRecord(t *testing.T) {
	w := &waitWire{t: t, bodies: []string{pendingWait, successWait}}
	got, resp, err := waitClientWith(w).Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 2})
	if err != nil || resp == nil || string(got["state"]) != `"success"` || w.calls != 2 || w.closed != 2 {
		t.Fatalf("got=%v resp=%v err=%v calls=%d closed=%d", got, resp, err, w.calls, w.closed)
	}
}

func TestJobsWaitValidationAndTerminalEvidence(t *testing.T) {
	cases := []struct {
		name, body string
		want       error
	}{
		{"wrong id", `{"uuid":"other","state":"success","data":{"progress":100}}`, ErrJobsWaitInvalid},
		{"missing progress", `{"uuid":"` + jobTestID + `","state":"success","data":{}}`, ErrJobsWaitInvalid},
		{"null progress", `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":null}}`, ErrJobsWaitInvalid},
		{"oversize progress", `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":101}}`, ErrJobsWaitInvalid},
		{"100 not success", `{"uuid":"` + jobTestID + `","state":"started","data":{"progress":100}}`, ErrJobsWaitExhausted},
		{"failure", `{"uuid":"` + jobTestID + `","state":"failed","data":{"progress":100}}`, ErrJobsWaitFailed},
		{"child pending", `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[{"state":"started","data":{"progress":10}}]}`, ErrJobsWaitExhausted},
		{"child failure", `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[{"state":"failed","data":{"progress":100}}]}`, ErrJobsWaitFailed},
		{"bad child", `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[7]}`, ErrJobsWaitInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &waitWire{t: t, bodies: []string{tc.body}}
			_, _, err := waitClientWith(w).Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1})
			if !errors.Is(err, tc.want) || w.calls != 1 || w.closed != 1 {
				t.Fatalf("err=%v calls=%d closed=%d", err, w.calls, w.closed)
			}
		})
	}
}

func TestJobsWaitInvalidInputDispatchesNothing(t *testing.T) {
	w := &waitWire{t: t}
	for _, opts := range []JobsWaitOptions{{}, {Timeout: time.Second, PollInterval: time.Second, MaxPolls: 0}, {Timeout: time.Second, PollInterval: time.Second, MaxPolls: 1001}} {
		_, _, err := waitClientWith(w).Jobs.Wait(context.Background(), jobTestID, opts)
		if !errors.Is(err, ErrJobsWaitInvalid) || w.calls != 0 {
			t.Fatal(err, w.calls)
		}
	}
	_, _, err := waitClientWith(w).Jobs.Wait(context.Background(), "../bad", JobsWaitOptions{Timeout: time.Second, PollInterval: time.Second, MaxPolls: 1})
	if !errors.Is(err, ErrJobsWaitInvalid) || w.calls != 0 {
		t.Fatal(err, w.calls)
	}
}

func TestJobsWaitCancellationAndTimeout(t *testing.T) {
	t.Run("before dispatch", func(t *testing.T) {
		w := &waitWire{t: t}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err := waitClientWith(w).Jobs.Wait(ctx, jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Second, MaxPolls: 2})
		if !errors.Is(err, context.Canceled) || w.calls != 0 {
			t.Fatal(err, w.calls)
		}
	})
	t.Run("deadline in flight", func(t *testing.T) {
		w := &waitWire{t: t, entered: make(chan struct{}, 1)}
		w.bodies = []string{successWait}
		c := NewClient(NewTokenCredentialsProvider("synthetic"), WithHTTPClient(&http.Client{Transport: roundTripWaitBlock{wire: w}}))
		done := make(chan error, 1)
		go func() {
			_, _, err := c.Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: 30 * time.Millisecond, PollInterval: time.Millisecond, MaxPolls: 2})
			done <- err
		}()
		<-w.entered
		if err := <-done; !errors.Is(err, ErrJobsWaitTimeout) {
			t.Fatal(err)
		}
		if w.calls != 1 {
			t.Fatal(w.calls)
		}
	})
}

type roundTripWaitBlock struct{ wire *waitWire }

func (b roundTripWaitBlock) RoundTrip(r *http.Request) (*http.Response, error) {
	b.wire.calls++
	select {
	case b.wire.entered <- struct{}{}:
	default:
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestJobsWaitChildrenSuccessAndPollExhaustion(t *testing.T) {
	child := `{"state":"success","data":{"progress":100},"resource_uri":"https://ignored.invalid/"}`
	body := `{"uuid":"` + jobTestID + `","state":"success","data":{"progress":100},"children":[` + child + `]}`
	w := &waitWire{t: t, bodies: []string{body}}
	_, _, err := waitClientWith(w).Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 1})
	if err != nil || w.calls != 1 || w.closed != 1 {
		t.Fatal(err, w.calls, w.closed)
	}
	w = &waitWire{t: t, bodies: []string{pendingWait, pendingWait}}
	_, _, err = waitClientWith(w).Jobs.Wait(context.Background(), jobTestID, JobsWaitOptions{Timeout: time.Second, PollInterval: time.Millisecond, MaxPolls: 2})
	if !errors.Is(err, ErrJobsWaitExhausted) || w.calls != 2 || w.closed != 2 {
		t.Fatal(err, w.calls, w.closed)
	}
}
