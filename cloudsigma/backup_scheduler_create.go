package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// BackupSchedulerType identifies the kind of scheduled recovery point.
type BackupSchedulerType string

const (
	// BackupSchedulerTypeSnapshot creates a local copy-on-write snapshot policy.
	BackupSchedulerTypeSnapshot BackupSchedulerType = "snapshot"
	// BackupSchedulerTypeBackup creates a remote backup policy.
	BackupSchedulerTypeBackup BackupSchedulerType = "backup"
)

// BackupSchedulerCreateRequest is one scheduler configuration, sent as a bare
// JSON object to POST /backupschedulers/. RetentionPolicy and IncrementalBackup
// contain extensible provider-defined objects; their RawMessage values preserve
// exact JSON values (including integers) without assuming undocumented variants.
type BackupSchedulerCreateRequest struct {
	Type                               BackupSchedulerType        `json:"type"`
	Name                               string                     `json:"name"`
	IsEnabled                          bool                       `json:"is_enabled"`
	IsDefault                          bool                       `json:"is_default"`
	EnableBackupPolicyNotifications    bool                       `json:"enable_backup_policy_notifications"`
	EnableRetentionPolicyNotifications bool                       `json:"enable_retention_policy_notifications"`
	ManualIncrementalBackup            string                     `json:"manual_incremental_backup"`
	RetentionPolicy                    map[string]json.RawMessage `json:"retention_policy"`
	IncrementalBackup                  map[string]json.RawMessage `json:"incremental_backup"`
	UserTimezone                       string                     `json:"user_timezone"`
	InitialBackup                      *json.RawMessage           `json:"initial_backup,omitempty"`
	RemoteLocation                     *json.RawMessage           `json:"remote_location,omitempty"`
	Tags                               *json.RawMessage           `json:"tags,omitempty"`
	Meta                               *json.RawMessage           `json:"meta,omitempty"`
}

// ErrBackupSchedulerCreateRedirect indicates that a create redirect was
// refused. The initial request outcome is unknown; callers must not retry blindly.
var ErrBackupSchedulerCreateRedirect = errors.New("backup scheduler create redirect refused; outcome unknown")

// BackupSchedulerCreateError reports a malformed acknowledgement. A request may
// have been accepted, so callers should reconcile with a read before retrying.
type BackupSchedulerCreateError struct{ Reason string }

const maxBackupSchedulerCreateAckBytes = 1 << 20

// Use a private writer instead of embedding bytes.Buffer: io.Copy may choose
// either the source's WriteTo or the destination's ReadFrom implementation.
// Neither path may store more than the configured acknowledgement budget.
type schedulerAckWriter struct {
	ctx     context.Context
	data    []byte
	invalid bool
}

func (w *schedulerAckWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > maxBackupSchedulerCreateAckBytes-len(w.data) {
		w.invalid = true
		return 0, &BackupSchedulerCreateError{Reason: "oversized acknowledgement; outcome unknown"}
	}
	w.data = append(w.data, p...)
	return len(p), nil
}

func (w *schedulerAckWriter) ReadFrom(r io.Reader) (int64, error) {
	var buf [32 * 1024]byte
	var total int64
	empty := 0
	for {
		if err := w.ctx.Err(); err != nil {
			return total, err
		}
		// At the exact byte ceiling one more byte distinguishes EOF from
		// truncation. Do not drain an unlimited response after overflow.
		want := min(len(buf), maxBackupSchedulerCreateAckBytes+1-len(w.data))
		n, err := r.Read(buf[:want])
		if ctxErr := w.ctx.Err(); ctxErr != nil {
			return total, ctxErr
		}
		if n < 0 || n > want {
			w.invalid = true
			return total, &BackupSchedulerCreateError{Reason: "invalid reader result; outcome unknown"}
		}
		if n > 0 {
			empty = 0
			written, writeErr := w.Write(buf[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
		} else {
			empty++
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil || empty >= 100 {
			w.invalid = true
			return total, &BackupSchedulerCreateError{Reason: "incomplete acknowledgement; outcome unknown"}
		}
	}
}

func (e *BackupSchedulerCreateError) Error() string {
	return "backup scheduler create acknowledgement: " + e.Reason
}

// Create creates exactly one scheduler from a documented bare JSON object.
// This request representation is offline-only pending an independently
// authorized provider trial; it never retries using an alternate envelope.
// A returned scheduler confirms HTTP 201 with exactly one object and a usable
// ID; acceptance does not indicate that scheduling is running or ready.
func (s *BackupSchedulersService) Create(ctx context.Context, input *BackupSchedulerCreateRequest) (BackupScheduler, *Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := validateBackupSchedulerCreate(input); err != nil {
		return nil, nil, err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return nil, nil, fmt.Errorf("encode backup scheduler: %w", err)
	}
	req, err := s.client.NewRequest(http.MethodPost, "backupschedulers/", json.RawMessage(body))
	if err != nil {
		return nil, nil, err
	}
	capture := schedulerAckWriter{ctx: ctx}
	resp, err := s.client.doResourceAction(ctx, req, &capture, ErrBackupSchedulerCreateRedirect)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, resp, ctxErr
		}
		if capture.invalid || len(capture.data) > 0 {
			return nil, resp, &BackupSchedulerCreateError{Reason: "unreadable or oversized acknowledgement; outcome unknown"}
		}
		return nil, resp, err
	}
	if resp == nil || resp.StatusCode != http.StatusCreated {
		return nil, resp, &BackupSchedulerCreateError{Reason: "expected HTTP 201 Created"}
	}
	if capture.invalid {
		return nil, resp, &BackupSchedulerCreateError{Reason: "invalid acknowledgement; outcome unknown"}
	}
	raw := capture.data
	if err := strictSchedulerJSON(raw); err != nil {
		return nil, resp, &BackupSchedulerCreateError{Reason: "invalid JSON response"}
	}
	var root struct {
		Objects []json.RawMessage `json:"objects"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, resp, &BackupSchedulerCreateError{Reason: "invalid JSON response"}
	}
	if len(root.Objects) != 1 {
		return nil, resp, &BackupSchedulerCreateError{Reason: "expected exactly one object"}
	}
	obj := bytes.TrimSpace(root.Objects[0])
	if len(obj) == 0 || obj[0] != '{' {
		return nil, resp, &BackupSchedulerCreateError{Reason: "object is not a JSON object"}
	}
	var scheduler BackupScheduler
	if err := json.Unmarshal(obj, &scheduler); err != nil || scheduler == nil {
		return nil, resp, &BackupSchedulerCreateError{Reason: "invalid scheduler object"}
	}
	var id string
	if err := json.Unmarshal(scheduler["uuid"], &id); err != nil || !validBackupSchedulerID(id) {
		return nil, resp, &BackupSchedulerCreateError{Reason: "object has no valid uuid"}
	}
	return scheduler, resp, nil
}

func validateBackupSchedulerCreate(v *BackupSchedulerCreateRequest) error {
	if v == nil {
		return ErrEmptyPayloadNotAllowed
	}
	if v.Type != BackupSchedulerTypeSnapshot && v.Type != BackupSchedulerTypeBackup {
		return fmt.Errorf("invalid backup scheduler type")
	}
	if v.Name == "" {
		return fmt.Errorf("backup scheduler name is required")
	}
	if v.UserTimezone == "" {
		return fmt.Errorf("backup scheduler user_timezone is required")
	}
	if v.RetentionPolicy == nil {
		return fmt.Errorf("backup scheduler retention_policy is required")
	}
	if v.IncrementalBackup == nil {
		return fmt.Errorf("backup scheduler incremental_backup is required")
	}
	for _, field := range []struct {
		name  string
		value *json.RawMessage
	}{{"initial_backup", v.InitialBackup}, {"remote_location", v.RemoteLocation}, {"tags", v.Tags}, {"meta", v.Meta}} {
		if field.value != nil && !schedulerOptionalShape(field.name, *field.value) {
			return fmt.Errorf("backup scheduler %s must be valid JSON", field.name)
		}
	}
	for _, pair := range []struct {
		name  string
		value map[string]json.RawMessage
	}{{"retention_policy", v.RetentionPolicy}, {"incremental_backup", v.IncrementalBackup}} {
		if len(pair.value) == 0 {
			return fmt.Errorf("backup scheduler %s must not be empty", pair.name)
		}
		for key, value := range pair.value {
			if key == "" || !json.Valid(value) || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return fmt.Errorf("backup scheduler %s contains invalid JSON field", pair.name)
			}
		}
	}
	return nil
}

func schedulerOptionalShape(name string, raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if !json.Valid(trimmed) || len(trimmed) == 0 {
		return false
	}
	switch name {
	case "initial_backup", "meta":
		return trimmed[0] == '{'
	case "remote_location":
		return trimmed[0] == '"'
	case "tags":
		return trimmed[0] == '['
	}
	return false
}

// strictSchedulerJSON requires one complete acknowledgement envelope and
// rejects exact duplicate names at every depth. Schema keys are canonical and
// case-sensitive so encoding/json cannot silently accept case aliases.
func strictSchedulerJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("acknowledgement must be an object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := consumeSchedulerJSON(dec, "root"); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("extra JSON content")
	}
	return nil
}

func consumeSchedulerJSON(dec *json.Decoder, schema string) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("non-string key")
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("duplicate key")
			}
			seen[key] = struct{}{}
			if schema == "root" && key != "objects" {
				return fmt.Errorf("non-canonical envelope key")
			}
			if schema == "scheduler" && strings.EqualFold(key, "uuid") && key != "uuid" {
				return fmt.Errorf("non-canonical uuid key")
			}
			childSchema := "arbitrary"
			if schema == "root" && key == "objects" {
				childSchema = "objects-array"
			}
			if err := consumeSchedulerJSON(dec, childSchema); err != nil {
				return err
			}
		}
		if schema == "root" {
			if _, ok := seen["objects"]; !ok {
				return fmt.Errorf("missing objects envelope")
			}
		}
		if schema == "scheduler" {
			if _, ok := seen["uuid"]; !ok {
				return fmt.Errorf("missing uuid key")
			}
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim('}') {
			return fmt.Errorf("unterminated object")
		}
	case '[':
		for dec.More() {
			childSchema := "arbitrary"
			if schema == "objects-array" {
				childSchema = "scheduler"
			}
			if err := consumeSchedulerJSON(dec, childSchema); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim(']') {
			return fmt.Errorf("unterminated array")
		}
	default:
		return fmt.Errorf("unexpected delimiter")
	}
	return nil
}

func validBackupSchedulerID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}
