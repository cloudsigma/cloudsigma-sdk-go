package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

func (e *BackupSchedulerCreateError) Error() string {
	return "backup scheduler create acknowledgement: " + e.Reason
}

// Create creates exactly one scheduler from a documented bare JSON object.
// This request representation is offline-only pending an independently
// authorized provider trial; it never retries using an alternate envelope.
// A returned scheduler confirms HTTP 201 with exactly one object and a usable
// ID; acceptance does not indicate that scheduling is running or ready.
func (s *BackupSchedulersService) Create(ctx context.Context, input *BackupSchedulerCreateRequest) (BackupScheduler, *Response, error) {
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
	var raw json.RawMessage
	resp, err := s.client.doResourceAction(ctx, req, &raw, ErrBackupSchedulerCreateRedirect)
	if err != nil {
		return nil, resp, err
	}
	if resp == nil || resp.StatusCode != http.StatusCreated {
		return nil, resp, &BackupSchedulerCreateError{Reason: "expected HTTP 201 Created"}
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
		if field.value != nil && !json.Valid(*field.value) {
			return fmt.Errorf("backup scheduler %s must be valid JSON", field.name)
		}
	}
	for _, pair := range []struct {
		name  string
		value map[string]json.RawMessage
	}{{"retention_policy", v.RetentionPolicy}, {"incremental_backup", v.IncrementalBackup}} {
		for key, value := range pair.value {
			if key == "" || !json.Valid(value) {
				return fmt.Errorf("backup scheduler %s contains invalid JSON field", pair.name)
			}
		}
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
