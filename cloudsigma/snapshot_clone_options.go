package cloudsigma

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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
		if _, err := serverAvoidQuery(options.Avoid); err != nil {
			return nil, nil, err
		}
		for _, v := range options.Avoid {
			if v == "" {
				return nil, nil, ErrEmptyArgument
			}
		}
		avoid = "&avoid=" + url.QueryEscape(strings.Join(options.Avoid, ","))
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
	hc := c.guardedHTTPClient()
	hc.Transport = resourceActionTransport{next: hc.Transport, refusal: ErrSnapshotCloneRedirect}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrSnapshotCloneRedirect }
	resp, err := hc.Do(req.WithContext(ctx))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err == ErrSnapshotCloneRedirect {
			return nil, nil, ErrSnapshotCloneRedirect
		}
		return nil, nil, fmt.Errorf("snapshot clone outcome unknown: %w", err)
	}
	defer resp.Body.Close()
	response := newResponse(resp)
	if err := checkResponseContext(ctx, response); err != nil {
		return nil, response, err
	}
	data, err := readSnapshotAck(ctx, resp.Body)
	if err != nil {
		return nil, response, fmt.Errorf("snapshot clone acknowledgement uncertain: %w", err)
	}
	value, err := parseSnapshotDrive(data)
	if err != nil {
		return nil, response, fmt.Errorf("snapshot clone acknowledgement uncertain: %w", err)
	}
	return value, response, nil
}
