package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// Wait polls only the identified job using Get. It returns the final raw record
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
		record, resp, err := s.Get(waitCtx, id)
		if err != nil {
			if waitCtx.Err() != nil {
				return last, lastResp, waitErr(waitCtx.Err())
			}
			return last, resp, err
		}
		last, lastResp = record, resp
		status, err := inspectJob(record, id, true, 0, new(int))
		if err != nil {
			return last, lastResp, err
		}
		if status == jobFailed {
			return last, lastResp, ErrJobsWaitFailed
		}
		if status == jobSucceeded {
			return last, lastResp, nil
		}
		if poll+1 == opts.MaxPolls {
			return last, lastResp, ErrJobsWaitExhausted
		}
		d := time.NewTimer(opts.PollInterval)
		select {
		case <-waitCtx.Done():
			if !d.Stop() {
				<-d.C
			}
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
		var children []json.RawMessage
		if json.Unmarshal(raw, &children) != nil || len(children) > jobsWaitMaxChildren {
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
