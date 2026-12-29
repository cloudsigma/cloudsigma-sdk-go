package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	// DriveCreateObject requests a singleton object for one drive.
	DriveCreateObject DriveCreateShape = iota + 1
	// DriveCreateObjects requests an objects envelope containing drive rows.
	DriveCreateObjects
	// DriveCreateArray requests a bare array of drive rows.
	DriveCreateArray

	driveCreateMaxNameBytes    = 1024
	driveCreateMaxMediaBytes   = 128
	driveCreateMaxStorageBytes = 128
	driveCreateMaxTagIDs       = 256
)

// DriveCreateShape selects an explicit create request shape.
type DriveCreateShape uint8

// DriveCreateSpec is the deliberately small writable drive-create definition.
// TagIDs are explicit tag identifiers, not Tag objects.
type DriveCreateSpec struct {
	Media       string
	Name        string
	Size        int64
	StorageType string
	TagIDs      []string
}

var (
	// ErrDriveCreateInvalid identifies a locally invalid create request.
	ErrDriveCreateInvalid = errors.New("invalid drive create request")
	// ErrDriveCreateResponse identifies an invalid or unsafe create response.
	ErrDriveCreateResponse = errors.New("invalid drive create response")
)

type driveCreateWireSpec struct {
	Media       string    `json:"media"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	StorageType string    `json:"storage_type,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
}

type driveCreateWireEnvelope struct {
	Objects []driveCreateWireSpec `json:"objects"`
}

// CreateWithShape submits one opt-in POST to drives/ using exactly the selected
// payload shape. A successful response returns only validated drive UUIDs. The
// acknowledgement does not establish readiness or guarantee positional
// correspondence. Redirects are refused; after dispatch an error may leave the
// outcome unknown, so callers must not retry blindly.
func (s *DrivesService) CreateWithShape(ctx context.Context, shape DriveCreateShape, drives []DriveCreateSpec) ([]string, *Response, error) {
	if ctx == nil {
		return nil, nil, ErrDriveCreateInvalid
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || s.client == nil || (shape != DriveCreateObject && shape != DriveCreateObjects && shape != DriveCreateArray) || len(drives) < 1 || len(drives) > driveAvoidMaxEntries || (shape == DriveCreateObject && len(drives) != 1) {
		return nil, nil, ErrDriveCreateInvalid
	}

	// Validate and snapshot every caller-owned value before credential access.
	copySpecs := make([]driveCreateWireSpec, len(drives))
	for i := range drives {
		in := drives[i]
		if !driveCreateText(in.Name, driveCreateMaxNameBytes) || !driveCreateText(in.Media, driveCreateMaxMediaBytes) || in.Size <= 0 || !driveCreateOptionalText(in.StorageType, driveCreateMaxStorageBytes) {
			return nil, nil, ErrDriveCreateInvalid
		}
		if len(in.TagIDs) > driveCreateMaxTagIDs {
			return nil, nil, ErrDriveCreateInvalid
		}
		var tags *[]string
		if in.TagIDs != nil {
			copyTags := make([]string, len(in.TagIDs))
			tags = &copyTags
			seen := make(map[string]struct{}, len(in.TagIDs))
			for j, id := range in.TagIDs {
				if !driveCreateUUID(id) {
					return nil, nil, ErrDriveCreateInvalid
				}
				key := strings.ToLower(id)
				if _, ok := seen[key]; ok {
					return nil, nil, ErrDriveCreateInvalid
				}
				seen[key] = struct{}{}
				copyTags[j] = id
			}
		}
		copySpecs[i] = driveCreateWireSpec{Media: in.Media, Name: in.Name, Size: in.Size, StorageType: in.StorageType, Tags: tags}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	var body any
	switch shape {
	case DriveCreateObject:
		body = copySpecs[0]
	case DriveCreateObjects:
		body = driveCreateWireEnvelope{Objects: copySpecs}
	case DriveCreateArray:
		body = copySpecs
	}
	req, err := s.client.NewRequest(http.MethodPost, "drives/", body)
	if err != nil {
		return nil, nil, placementFailure(ctx, err, ErrDriveCreateInvalid)
	}
	req.GetBody = nil
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	resp, data, err := s.client.drivePlacementDo(ctx, req, http.StatusCreated, ErrDriveCreateRedirect)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if errors.Is(err, ErrDriveCreateRedirect) {
			return nil, nil, ErrDriveCreateRedirect
		}
		if errors.Is(err, ErrDrivePlacementResponse) {
			return nil, nil, ErrDriveCreateResponse
		}
		if resp != nil {
			return nil, resp, err // status-only error from drivePlacementDo
		}
		return nil, nil, placementFailure(ctx, err, ErrDriveCreateResponse)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	ids, err := decodeDriveCreateIDs(data, len(copySpecs))
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, ErrDriveCreateResponse
	}
	return ids, resp, nil
}

func driveCreateText(v string, max int) bool {
	if len(v) == 0 || len(v) > max || !utf8.ValidString(v) || strings.TrimSpace(v) == "" {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func driveCreateOptionalText(v string, max int) bool {
	return v == "" || driveCreateText(v, max)
}

func driveCreateUUID(v string) bool {
	if len(v) != 36 || v[8] != '-' || v[13] != '-' || v[18] != '-' || v[23] != '-' {
		return false
	}
	for i, c := range v {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func decodeDriveCreateIDs(data []byte, expected int) ([]string, error) {
	if len(data) == 0 || len(data) > driveAvoidMaxResponse || !utf8.Valid(data) || !driveSummaryPageValidJSONSurrogates(data) || placementJSONStrict(data) != nil {
		return nil, ErrDriveCreateResponse
	}
	if expected < 1 || expected > driveAvoidMaxEntries {
		return nil, ErrDriveCreateResponse
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil || len(root) != 1 {
		return nil, ErrDriveCreateResponse
	}
	rawObjects, ok := root["objects"]
	if !ok {
		return nil, ErrDriveCreateResponse
	}
	dec := json.NewDecoder(bytes.NewReader(rawObjects))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return nil, ErrDriveCreateResponse
	}
	ids := make([]string, 0, expected)
	seen := make(map[string]struct{}, expected)
	for dec.More() {
		if len(ids) >= expected {
			return nil, ErrDriveCreateResponse
		}
		var fields map[string]json.RawMessage
		if dec.Decode(&fields) != nil || len(fields) == 0 {
			return nil, ErrDriveCreateResponse
		}
		for k := range fields {
			if strings.EqualFold(k, "uuid") && k != "uuid" {
				return nil, ErrDriveCreateResponse
			}
		}
		rawID, ok := fields["uuid"]
		if !ok {
			return nil, ErrDriveCreateResponse
		}
		var id string
		if json.Unmarshal(rawID, &id) != nil || validateDrivePlacementID(id) != nil {
			return nil, ErrDriveCreateResponse
		}
		key := strings.ToLower(id)
		if _, ok := seen[key]; ok {
			return nil, ErrDriveCreateResponse
		}
		seen[key] = struct{}{}
		ids = append(ids, id)
	}
	if token, err := dec.Token(); err != nil || token != json.Delim(']') || len(ids) != expected {
		return nil, ErrDriveCreateResponse
	}
	return ids, nil
}
