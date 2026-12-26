package cloudsigma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ModernVirtualRouterTrafficSummaryOptions filters one summary read. Times use
// RFC 3339 with seconds and optional 1-9 fractional digits; offsets are preserved.
type ModernVirtualRouterTrafficSummaryOptions struct {
	Since string
	Until string
	Top   *int
}

// ModernVirtualRouterTrafficError reports a safe status or representation failure.
// It intentionally has no underlying provider/transport error chain.
type ModernVirtualRouterTrafficError struct {
	StatusCode int
	reason     string
}

func (e *ModernVirtualRouterTrafficError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("modern virtual-router traffic request failed (HTTP %d)", e.StatusCode)
	}
	return "modern virtual-router traffic response: " + e.reason
}

// TrafficSettingsRaw reads current traffic-reporting settings and revision. Values
// are returned as raw JSON so unknown fields and number precision are retained.
func (s *ModernVirtualRouterService) TrafficSettingsRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	if !validModernRouterID(id) {
		return nil, nil, errors.New("invalid modern virtual-router ID")
	}
	return s.trafficFetch(ctx, "virtual_routers/"+url.PathEscape(id)+"/traffic-reporting/")
}

// TrafficSummaryRaw reads a single traffic summary. Unset filters are omitted;
// top is accepted only from 1 through 50 (the provider default is not imposed here).
func (s *ModernVirtualRouterService) TrafficSummaryRaw(ctx context.Context, id string, opts *ModernVirtualRouterTrafficSummaryOptions) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	if !validModernRouterID(id) {
		return nil, nil, errors.New("invalid modern virtual-router ID")
	}
	q := url.Values{}
	var since, until time.Time
	var hasSince, hasUntil bool
	if opts != nil {
		for key, value := range map[string]string{"since": opts.Since, "until": opts.Until} {
			if value == "" {
				continue
			}
			t, err := parseTrafficTime(value)
			if err != nil {
				return nil, nil, errors.New("invalid modern virtual-router traffic time")
			}
			if key == "since" {
				since, hasSince = t, true
			} else {
				until, hasUntil = t, true
			}
			q.Set(key, value)
		}
		if opts.Top != nil {
			if *opts.Top < 1 || *opts.Top > 50 {
				return nil, nil, errors.New("invalid modern virtual-router traffic top")
			}
			q.Set("top", strconv.Itoa(*opts.Top))
		}
	}
	if hasSince && hasUntil && since.After(until) {
		return nil, nil, errors.New("invalid modern virtual-router traffic period")
	}
	path := "virtual_routers/" + url.PathEscape(id) + "/traffic-reporting/summary/"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return s.trafficFetch(ctx, path)
}

var trafficTimePattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$`)

func parseTrafficTime(value string) (time.Time, error) {
	if !trafficTimePattern.MatchString(value) {
		return time.Time{}, errors.New("invalid time")
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, errors.New("invalid time")
	}
	// time.Parse accepts normalized offset bounds; enforce ISO's real-world maximum.
	offset := value[len(value)-6:]
	if offset[0] == '+' || offset[0] == '-' {
		h, e1 := strconv.Atoi(offset[1:3])
		m, e2 := strconv.Atoi(offset[4:6])
		if e1 != nil || e2 != nil || h > 23 || m > 59 {
			return time.Time{}, errors.New("invalid offset")
		}
	}
	return t, nil
}

func (s *ModernVirtualRouterService) trafficFetch(ctx context.Context, path string) (map[string]json.RawMessage, *Response, error) {
	if err := modernContext(ctx); err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if ctxErr := modernContext(ctx); ctxErr != nil {
		return nil, nil, ctxErr
	}
	if err != nil {
		return nil, nil, errors.New("unable to prepare modern virtual-router traffic request")
	}
	hc := s.client.guardedHTTPClient()
	hc.Transport = modernGuardTransport{next: hc.Transport}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrModernVirtualRouterRedirect }
	body := new(modernBody)
	resp, err := s.client.do(ctx, req, body, hc)
	if ctxErr := modernContext(ctx); ctxErr != nil {
		return nil, resp, ctxErr
	}
	if errors.Is(err, ErrModernVirtualRouterRedirect) {
		return nil, nil, ErrModernVirtualRouterRedirect
	}
	if err != nil {
		if resp != nil && resp.Response != nil && (resp.StatusCode < 200 || resp.StatusCode > 299) {
			return nil, resp, &ModernVirtualRouterTrafficError{StatusCode: resp.StatusCode}
		}
		var size *ModernVirtualRouterResponseError
		if errors.As(err, &size) {
			return nil, resp, size
		}
		if errors.Is(err, context.Canceled) {
			return nil, resp, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, resp, context.DeadlineExceeded
		}
		if errors.Is(err, io.ErrNoProgress) {
			return nil, resp, io.ErrNoProgress
		}
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "response read failed"}
	}
	if resp == nil || resp.Response == nil {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "missing HTTP response"}
	}
	contentTypes := resp.Header.Values("Content-Type")
	if len(contentTypes) != 1 {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected content type"}
	}
	media, _, mediaErr := mime.ParseMediaType(contentTypes[0])
	if mediaErr != nil || !strings.EqualFold(media, "application/json") {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected content type"}
	}
	if err := validateStrictJSON(body.b); err != nil {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "malformed JSON"}
	}
	var out map[string]json.RawMessage
	if json.Unmarshal(body.b, &out) != nil || out == nil {
		return nil, resp, &ModernVirtualRouterTrafficError{reason: "unexpected response shape"}
	}
	if err := modernContext(ctx); err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}
