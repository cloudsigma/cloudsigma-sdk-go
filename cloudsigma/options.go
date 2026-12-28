package cloudsigma

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

const optionsMaxBody = 8 << 10

// Options asks the configured API endpoint for the supported methods on a
// resource path. The response body is parsed as comma-separated method tokens;
// the Allow header is not used to determine the result.
func (c *Client) Options(ctx context.Context, resourcePath string) (methods []string, response *Response, resultErr error) {
	if ctx == nil {
		return nil, nil, errors.New("invalid OPTIONS request")
	}
	retainErrorDetailsContext(ctx, nil, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if c == nil || !validOptionsPath(resourcePath) {
		return nil, nil, errors.New("invalid OPTIONS request")
	}
	req, err := c.NewRequest(http.MethodOptions, resourcePath, nil)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, ctxErr
	}
	if err != nil {
		return nil, nil, safeOptionsFailure(ctx, err)
	}
	if req.Body != nil && req.Body != http.NoBody {
		_ = req.Body.Close()
		return nil, nil, errors.New("invalid OPTIONS request")
	}
	req.Body = nil
	req.GetBody = nil
	req.ContentLength = 0
	req.Header.Del("Content-Type")
	req.Header.Set("Accept-Encoding", "identity")
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := c.validateDestination(req); err != nil {
		return nil, nil, errors.New("invalid OPTIONS request")
	}
	hc := c.guardedHTTPClient()
	hc.Jar = nil
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return errOptionsRedirect }
	hc.Transport = optionsTransport{next: hc.Transport}
	raw, err := hc.Do(req.WithContext(ctx))
	if err != nil {
		return nil, nil, safeOptionsFailure(ctx, err)
	}
	if raw == nil {
		return nil, nil, errors.New("invalid OPTIONS response")
	}
	if raw.Body != nil {
		defer func() {
			if closeErr := raw.Body.Close(); closeErr != nil && resultErr == nil {
				methods, response, resultErr = nil, nil, errors.New("invalid OPTIONS response")
			}
			if ctx.Err() != nil {
				methods, response, resultErr = nil, nil, ctx.Err()
			}
		}()
	}
	response = placementResponse(raw)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if raw.StatusCode != http.StatusOK {
		return nil, response, optionsStatusError(raw.StatusCode)
	}
	length, ok := optionsFraming(raw)
	if !ok || raw.Body == nil {
		return nil, nil, errors.New("invalid OPTIONS response")
	}
	body, err := readOptionsBody(ctx, raw.Body)
	if err != nil {
		return nil, nil, safeOptionsFailure(ctx, err)
	}
	if len(body) > optionsMaxBody || (length >= 0 && int64(len(body)) != length) {
		return nil, nil, errors.New("invalid OPTIONS response")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	methods, ok = parseOptionsMethods(string(body))
	if !ok {
		return nil, nil, errors.New("invalid OPTIONS response")
	}
	return methods, response, nil
}

var errOptionsRedirect = errors.New("OPTIONS redirect refused")

type optionsStatusError int

func (e optionsStatusError) Error() string {
	return "OPTIONS returned HTTP status " + strconv.Itoa(int(e))
}

type optionsTransport struct{ next http.RoundTripper }

func (t optionsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r, err := t.next.RoundTrip(req)
	if err != nil {
		if r != nil && r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, safeOptionsFailure(req.Context(), err)
	}
	if r != nil && r.StatusCode >= 300 && r.StatusCode < 400 {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errOptionsRedirect
	}
	return r, nil
}

func safeOptionsFailure(ctx context.Context, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return placementTimeout{}
	}
	return errors.New("OPTIONS request failed")
}

func validOptionsPath(p string) bool {
	if len(p) == 0 || len(p) > 512 || strings.HasPrefix(p, "/") || !strings.HasSuffix(p, "/") {
		return false
	}
	parts := strings.Split(p, "/")
	for _, part := range parts[:len(parts)-1] {
		if len(part) == 0 || len(part) > 128 || part == "." || part == ".." {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				return false
			}
		}
	}
	return true
}

func optionsFraming(r *http.Response) (int64, bool) {
	if r.Uncompressed || r.ContentLength < -1 || r.ContentLength > optionsMaxBody {
		return 0, false
	}
	if enc, present, ok := placementHeader(r.Header, "Content-Encoding"); !ok || (present && !strings.EqualFold(enc, "identity")) {
		return 0, false
	}
	if _, transferPresent, ok := placementHeader(r.Header, "Transfer-Encoding"); !ok || transferPresent {
		return 0, false
	}
	value, declared, ok := placementHeader(r.Header, "Content-Length")
	if !ok {
		return 0, false
	}
	if len(r.TransferEncoding) != 0 {
		return -1, len(r.TransferEncoding) == 1 && strings.EqualFold(r.TransferEncoding[0], "chunked") && r.ContentLength == -1 && !declared
	}
	if declared {
		n, err := strconv.ParseUint(value, 10, 63)
		if err != nil || n > optionsMaxBody || r.ContentLength >= 0 && int64(n) != r.ContentLength {
			return 0, false
		}
		return int64(n), true
	}
	if r.ContentLength == 0 {
		return -1, true
	}
	return r.ContentLength, true
}

func parseOptionsMethods(body string) ([]string, bool) {
	body = strings.Trim(body, " \t")
	if strings.HasSuffix(body, "\r\n") {
		body = strings.TrimSuffix(body, "\r\n")
	} else {
		body = strings.TrimSuffix(body, "\n")
	}
	body = strings.Trim(body, " \t")
	if len(body) == 0 || len(body) > optionsMaxBody {
		return nil, false
	}
	parts := strings.Split(body, ",")
	if len(parts) > 128 {
		return nil, false
	}
	seen := make(map[string]bool, len(parts))
	methods := make([]string, 0, len(parts))
	for _, part := range parts {
		m := strings.Trim(part, " \t")
		if len(m) == 0 || len(m) > 128 || seen[m] {
			return nil, false
		}
		for _, r := range m {
			if r > unicode.MaxASCII || !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
				return nil, false
			}
		}
		seen[m] = true
		methods = append(methods, m)
	}
	return methods, true
}

// readOptionsBody enforces the size bound while checking cancellation between reads.
// Repeated zero-progress reads are rejected instead of spinning indefinitely.
func readOptionsBody(ctx context.Context, body io.Reader) ([]byte, error) {
	buf := make([]byte, 0, optionsMaxBody+1)
	chunk := make([]byte, 1024)
	zeroReads := 0
	for len(buf) <= optionsMaxBody {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := optionsMaxBody + 1 - len(buf)
		readBuf := chunk
		if len(readBuf) > remaining {
			readBuf = readBuf[:remaining]
		}
		n, err := body.Read(readBuf)
		if n < 0 || n > len(readBuf) {
			return nil, errors.New("invalid OPTIONS response")
		}
		if n > 0 {
			buf = append(buf, readBuf[:n]...)
			zeroReads = 0
		}
		if cancelErr := ctx.Err(); cancelErr != nil {
			return nil, cancelErr
		}
		if err != nil {
			if err == io.EOF && len(buf) <= optionsMaxBody {
				return buf, nil
			}
			return nil, err
		}
		if n == 0 {
			zeroReads++
			if zeroReads >= 100 {
				return nil, io.ErrNoProgress
			}
		}
	}
	return buf, nil
}
