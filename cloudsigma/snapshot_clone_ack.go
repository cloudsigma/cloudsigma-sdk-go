package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// snapshotCloneUncertainty keeps public text fixed while preserving safe
// errors.Is checks for transport and context causes.
type snapshotCloneUncertainty struct{ cause error }

func (e *snapshotCloneUncertainty) Error() string {
	return "snapshot clone outcome unknown; do not blindly retry"
}
func (e *snapshotCloneUncertainty) Unwrap() error { return e.cause }

// snapshotAckWriter intentionally implements only io.Writer: embedding a
// bytes.Buffer would expose ReaderFrom and let io.Copy bypass the size limit.
type snapshotAckWriter struct {
	ctx context.Context
	buf []byte
}

func (w *snapshotAckWriter) ReadFrom(r io.Reader) (int64, error) {
	data, err := readSnapshotAck(w.ctx, r)
	if err != nil {
		return 0, err
	}
	w.buf = append(w.buf, data...)
	return int64(len(data)), nil
}

func (w *snapshotAckWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > snapshotCloneMaxAckBytes+1-len(w.buf) {
		return 0, errSnapshotAckTooLarge
	}
	w.buf = append(w.buf, p...)
	if len(w.buf) > snapshotCloneMaxAckBytes {
		return 0, errSnapshotAckTooLarge
	}
	return len(p), nil
}

var errSnapshotAckTooLarge = errors.New("snapshot clone acknowledgement exceeds limit")

func readSnapshotAck(ctx context.Context, r io.Reader) ([]byte, error) {
	var out []byte
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := snapshotCloneMaxAckBytes + 1 - len(out)
		if remaining < len(buf) {
			buf = buf[:remaining]
		}
		n, err := r.Read(buf)
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if len(out) > snapshotCloneMaxAckBytes {
			return nil, errSnapshotAckTooLarge
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
}

func parseSnapshotDrive(data []byte) (map[string]json.RawMessage, error) {
	if err := rejectDuplicateIdentityKeys(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]json.RawMessage
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if len(v) == 0 {
		return nil, errors.New("expected nonempty drive object")
	}
	if err := dec.Decode(new(interface{})); err != io.EOF {
		return nil, errors.New("trailing response data")
	}
	uuidValue, hasUUID := v["uuid"]
	uriValue, hasURI := v["resource_uri"]
	if !hasUUID {
		return nil, errors.New("drive UUID is missing")
	}
	var uuid string
	if err := json.Unmarshal(uuidValue, &uuid); err != nil || !safeSnapshotDriveID(uuid) {
		return nil, errors.New("invalid drive UUID")
	}
	if hasURI {
		var uri string
		if err := json.Unmarshal(uriValue, &uri); err != nil || uri != "/api/2.0/drives/"+uuid+"/" {
			return nil, errors.New("invalid drive resource URI")
		}
	}
	return v, nil
}

func safeSnapshotDriveID(id string) bool {
	if id == "" {
		return false
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func rejectDuplicateIdentityKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	seen := map[string]bool{}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("invalid object key")
		}
		canonical := strings.ToLower(key)
		if (canonical == "uuid" || canonical == "resource_uri") && (key != canonical || seen[canonical]) {
			return errors.New("duplicate or aliased drive identity field")
		}
		seen[canonical] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
	}
	return nil
}
