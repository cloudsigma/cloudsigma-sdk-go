package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// JobsWaitOptions bounds a read-only JobsService.Wait observation.
type JobsWaitOptions struct {
	Timeout      time.Duration
	PollInterval time.Duration
	MaxPolls     int
}

// Wait result sentinels. Errors returned by Wait match one of these values.
var (
	ErrJobsWaitInvalid   = errors.New("invalid job wait input or response")
	ErrJobsWaitExhausted = errors.New("job wait poll limit exhausted")
	ErrJobsWaitTimeout   = errors.New("job wait timed out")
	ErrJobsWaitFailed    = errors.New("job reported failure")
)

const (
	jobsWaitMaxPolls    = 1000
	jobsWaitMaxChildren = 256
	jobsWaitMaxDepth    = 16
)

// getForWait preserves the wait-only request construction, credentials and
// destination validation. Redirects/retries are suppressed by the wait client.
func (s *JobsService) getForWait(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	if err := validateServerDefinitionID(id); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, "jobs/"+id+"/", nil)
	if err != nil {
		return nil, nil, err
	}
	var body bytes.Buffer
	resp, err := s.client.doResourceAction(ctx, req, &body, ErrJobsWaitInvalid)
	if errors.Is(err, ErrJobsWaitInvalid) {
		return nil, nil, ErrJobsWaitInvalid
	}
	if err != nil {
		return nil, resp, err
	}
	dec := json.NewDecoder(bytes.NewReader(body.Bytes()))
	var out map[string]json.RawMessage
	if dec.Decode(&out) != nil || out == nil {
		return nil, resp, ErrJobsWaitInvalid
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, resp, ErrJobsWaitInvalid
	}
	return out, resp, nil
}

// Wait polls only the identified job using a wait-specific GET. It returns the final raw record
// and response. Completion requires progress 100 and state success for the root
// and every populated child observation. It does not imply resource readiness.
func (s *JobsService) Wait(ctx context.Context, id string, opts JobsWaitOptions) (map[string]json.RawMessage, *Response, error) {
	if ctx == nil || validateServerDefinitionID(id) != nil || opts.Timeout <= 0 || opts.PollInterval <= 0 || opts.MaxPolls < 1 || opts.MaxPolls > jobsWaitMaxPolls {
		return nil, nil, ErrJobsWaitInvalid
	}
	deadline := time.Now().Add(opts.Timeout)
	waitCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var last map[string]json.RawMessage
	var lastResp *Response
	for poll := 0; poll < opts.MaxPolls; poll++ {
		if err := waitCtx.Err(); err != nil {
			return last, lastResp, waitErr(err)
		}
		record, resp, err := s.getForWait(waitCtx, id)
		if err != nil {
			if waitCtx.Err() != nil {
				return last, lastResp, waitErr(waitCtx.Err())
			}
			return last, resp, err
		}
		last, lastResp = record, resp
		// A response that completed concurrently with cancellation is not a
		// successful observation. Keep the just-read record for diagnosis.
		if err := waitCtx.Err(); err != nil {
			return last, lastResp, waitErr(err)
		}
		status, err := inspectJob(record, id, true, 0, new(int))
		if err != nil {
			return last, lastResp, err
		}
		if status == jobFailed {
			return last, lastResp, ErrJobsWaitFailed
		}
		if status == jobSucceeded {
			if err := waitCtx.Err(); err != nil {
				return last, lastResp, waitErr(err)
			}
			return last, lastResp, nil
		}
		if poll+1 == opts.MaxPolls {
			return last, lastResp, ErrJobsWaitExhausted
		}
		d := time.NewTimer(opts.PollInterval)
		select {
		case <-waitCtx.Done():
			d.Stop()
			return last, lastResp, waitErr(waitCtx.Err())
		case <-d.C:
		}
	}
	return last, lastResp, ErrJobsWaitExhausted
}

type jobWaitStatus uint8

const (
	jobPending jobWaitStatus = iota
	jobSucceeded
	jobFailed
)

// boundedJSONArray enforces breadth before retaining a RawMessage per member.
func boundedJSONArray(raw json.RawMessage, limit int) ([]json.RawMessage, bool) {
	if limit < 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return nil, false
	}
	values := make([]json.RawMessage, 0, min(limit, 16))
	for dec.More() {
		if len(values) >= limit {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		values = append(values, value)
	}
	if _, err := dec.Token(); err != nil {
		return nil, false
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return values, true
}

func waitErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrJobsWaitTimeout, err)
	}
	return err
}

func inspectJob(obj map[string]json.RawMessage, expectedID string, root bool, depth int, count *int) (jobWaitStatus, error) {
	if depth > jobsWaitMaxDepth {
		return jobPending, ErrJobsWaitInvalid
	}
	*count++
	if *count > jobsWaitMaxChildren+1 || obj == nil {
		return jobPending, ErrJobsWaitInvalid
	}
	if root {
		var got string
		if raw, ok := obj["uuid"]; !ok || json.Unmarshal(raw, &got) != nil || got != expectedID {
			return jobPending, ErrJobsWaitInvalid
		}
	}
	stateRaw, stateOK := obj["state"]
	var state string
	if !stateOK || json.Unmarshal(stateRaw, &state) != nil || state == "" {
		return jobPending, ErrJobsWaitInvalid
	}
	dataRaw, dataOK := obj["data"]
	if !dataOK || len(dataRaw) == 0 || string(dataRaw) == "null" {
		return jobPending, ErrJobsWaitInvalid
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(dataRaw, &data) != nil || data == nil {
		return jobPending, ErrJobsWaitInvalid
	}
	progressRaw, ok := data["progress"]
	if !ok || string(progressRaw) == "null" {
		return jobPending, ErrJobsWaitInvalid
	}
	var progress int
	if json.Unmarshal(progressRaw, &progress) != nil || progress < 0 || progress > 100 {
		return jobPending, ErrJobsWaitInvalid
	}
	childrenStatus := jobSucceeded
	if raw, ok := obj["children"]; ok && string(raw) != "null" {
		children, valid := boundedJSONArray(raw, jobsWaitMaxChildren+1-*count)
		if !valid {
			return jobPending, ErrJobsWaitInvalid
		}
		for _, childRaw := range children {
			var child map[string]json.RawMessage
			if json.Unmarshal(childRaw, &child) != nil || child == nil {
				return jobPending, ErrJobsWaitInvalid
			}
			st, err := inspectJob(child, "", false, depth+1, count)
			if err != nil {
				return jobPending, err
			}
			if st == jobFailed {
				return jobFailed, nil
			}
			if st != jobSucceeded {
				childrenStatus = jobPending
			}
		}
	} else if raw, exists := obj["children"]; exists && string(raw) == "null" {
		return jobPending, ErrJobsWaitInvalid
	}
	if state == "failed" {
		return jobFailed, nil
	}
	if state == "success" && progress == 100 && childrenStatus == jobSucceeded {
		return jobSucceeded, nil
	}
	return jobPending, nil
}
