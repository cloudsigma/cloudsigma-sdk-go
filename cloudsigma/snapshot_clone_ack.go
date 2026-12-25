package cloudsigma

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func readSnapshotAck(ctx context.Context, r io.Reader) ([]byte, error) {
	var out bytes.Buffer
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := snapshotCloneMaxAckBytes + 1 - out.Len()
		if remaining < len(buf) {
			buf = buf[:remaining]
		}
		n, err := r.Read(buf)
		if n > 0 {
			if out.Len()+n > snapshotCloneMaxAckBytes {
				return nil, fmt.Errorf("response exceeds %d bytes", snapshotCloneMaxAckBytes)
			}
			_, _ = out.Write(buf[:n])
		}
		if err == io.EOF {
			return out.Bytes(), nil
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
	if v == nil {
		return nil, fmt.Errorf("expected drive object")
	}
	if err := dec.Decode(new(interface{})); err != io.EOF {
		return nil, fmt.Errorf("trailing response data")
	}
	if len(v) == 0 {
		return nil, fmt.Errorf("empty drive object")
	}
	uuidValue, hasUUID := v["uuid"]
	uriValue, hasURI := v["resource_uri"]
	if !hasUUID && !hasURI {
		return nil, fmt.Errorf("drive identity is missing")
	}
	var uuid string
	if hasUUID {
		if err := json.Unmarshal(uuidValue, &uuid); err != nil || uuid == "" {
			return nil, fmt.Errorf("invalid drive identity")
		}
	}
	if hasURI {
		var uri string
		if err := json.Unmarshal(uriValue, &uri); err != nil || uri == "" || !strings.HasPrefix(uri, "/api/2.0/drives/") || !strings.HasSuffix(uri, "/") {
			return nil, fmt.Errorf("invalid drive resource URI")
		}
		if hasUUID && !strings.HasSuffix(uri, "/drives/"+uuid+"/") {
			return nil, fmt.Errorf("conflicting drive identity")
		}
	}
	return v, nil
}

func rejectDuplicateIdentityKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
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
			return fmt.Errorf("invalid object key")
		}
		if (key == "uuid" || key == "resource_uri") && seen[key] {
			return fmt.Errorf("duplicate drive identity field")
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
	}
	return nil
}
