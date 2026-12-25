package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// SnapshotCloneOptions contains the documented optional drive-definition fields.
// Nil fields are omitted; pointers to empty strings or slices are sent explicitly.
// Avoid is an ordered, best-effort placement hint, not a placement guarantee.
// Caller-owned values must not be mutated concurrently.
type SnapshotCloneOptions struct {
	Name       *string   `json:"name,omitempty"`
	Media      *string   `json:"media,omitempty"`
	Affinities *[]string `json:"affinities,omitempty"`
	Avoid      []string  `json:"-"`
}

type snapshotCloneBody struct {
	Name       *string   `json:"name,omitempty"`
	Media      *string   `json:"media,omitempty"`
	Affinities *[]string `json:"affinities,omitempty"`
}

// CloneWithOptions requests a local snapshot clone. Nil options send {}; explicit
// empty values are preserved. The response is one raw drive object. HTTP 202 is
// acceptance only; no polling or follow-up occurs. A post-send error is uncertain
// and must not be blindly retried. CloneRaw remains the default-clone API.
func (s *SnapshotsService) CloneWithOptions(ctx context.Context, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error) {
	return s.cloneSnapshot(ctx, false, id, options)
}

// CloneRemoteWithOptions clones a remote snapshot using the remote-snapshot
// action route. It never falls back to the local snapshots endpoint. HTTP 202 is
// acceptance only; no polling, transfer, or follow-up occurs.
func (s *RemoteSnapshotsService) CloneWithOptions(ctx context.Context, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error) {
	return s.cloneSnapshot(ctx, true, id, options)
}

func (s *SnapshotsService) cloneSnapshot(ctx context.Context, remote bool, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error) {
	return s.client.cloneSnapshot(ctx, remote, id, options)
}
func (s *RemoteSnapshotsService) cloneSnapshot(ctx context.Context, remote bool, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error) {
	return s.client.cloneSnapshot(ctx, remote, id, options)
}

const snapshotCloneMaxAckBytes = 4 << 20

func (c *Client) cloneSnapshot(ctx context.Context, remote bool, id string, options *SnapshotCloneOptions) (map[string]json.RawMessage, *Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := validateServerDefinitionID(id); err != nil {
		return nil, nil, err
	}
	var avoid string
	if options != nil && len(options.Avoid) != 0 {
		var err error
		avoid, err = serverAvoidQuery(options.Avoid)
		if err != nil {
			return nil, nil, err
		}
	}
	path := "snapshots/" + id + "/action/?do=clone" + avoid
	if remote {
		path = "remotesnapshots/" + id + "/action/?do=clone" + avoid
	}
	var body interface{} = struct{}{}
	if options != nil {
		body = snapshotCloneBody{options.Name, options.Media, options.Affinities}
	}
	req, err := c.NewRequest(http.MethodPost, path, body)
	if err != nil {
		return nil, nil, err
	}
	var data snapshotAckWriter
	data.ctx = ctx
	response, err := c.doResourceAction(ctx, req, &data, ErrSnapshotCloneRedirect)
	if err != nil {
		if err == ErrSnapshotCloneRedirect {
			return nil, nil, ErrSnapshotCloneRedirect
		}
		var apiErr *ErrorResponse
		if errors.As(err, &apiErr) {
			return nil, response, err
		}
		return nil, response, &snapshotCloneUncertainty{cause: err}
	}
	if response.StatusCode != http.StatusAccepted {
		return nil, response, &snapshotCloneUncertainty{}
	}
	value, err := parseSnapshotDrive(data.buf)
	if err != nil {
		return nil, response, &snapshotCloneUncertainty{}
	}
	return value, response, nil
}
