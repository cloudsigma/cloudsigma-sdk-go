package cloudsigma

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// SafeHTTPErrorBodyLimit is the maximum error response body retained or read
// by the safe HTTP error mode. One additional byte is read to detect overflow.
const SafeHTTPErrorBodyLimit = 64 * 1024

var (
	// ErrSafeHTTPStatus identifies an HTTP status failure in safe mode.
	ErrSafeHTTPStatus = errors.New("cloudsigma-sdk-go: HTTP status failure")
	// ErrSafeHTTPBodyTooLarge identifies a safe-mode error body over the limit.
	ErrSafeHTTPBodyTooLarge = errors.New("cloudsigma-sdk-go: HTTP error body exceeds limit")
	// ErrSafeHTTPBodyRead identifies an incomplete error body capture.
	ErrSafeHTTPBodyRead = errors.New("cloudsigma-sdk-go: HTTP error body read failed")
)

// SafeHTTPError represents a non-2xx status without exposing response content.
// Details are available only when explicitly captured with WithErrorDetails.
type SafeHTTPError struct {
	statusCode int
	tooLarge   bool
}

// StatusCode returns the HTTP status code.
func (e *SafeHTTPError) StatusCode() int { return e.statusCode }

// Error returns a redacted status-only message.
func (e *SafeHTTPError) Error() string {
	return fmt.Sprintf("cloudsigma-sdk-go: HTTP status %d", e.statusCode)
}

// Is supports errors.Is(err, ErrSafeHTTPStatus), and errors.Is with
// ErrSafeHTTPBodyTooLarge when the bounded reader detected overflow.
func (e *SafeHTTPError) Is(target error) bool {
	return target == ErrSafeHTTPStatus || (e.tooLarge && target == ErrSafeHTTPBodyTooLarge)
}

func checkSafeHTTPResponse(ctx context.Context, resp *Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	body, readErr, tooLarge := readSafeErrorBodyContext(ctx, resp.Body)
	causes := readErr
	if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(causes, ctxErr) {
		causes = errors.Join(causes, ctxErr)
	}
	if tooLarge {
		causes = errors.Join(causes, ErrSafeHTTPBodyTooLarge)
	}
	// Capture is deliberately opt-in and explicitly marked incomplete on overflow
	// or read failure so callers cannot mistake a prefix for a complete body.
	if tooLarge {
		retainErrorDetailsContext(ctx, body, causes)
	} else if causes != nil {
		retainErrorDetailsContext(ctx, body, errors.Join(causes, ErrSafeHTTPBodyRead))
	} else {
		retainErrorDetailsContext(ctx, body, nil)
	}
	return &SafeHTTPError{statusCode: resp.StatusCode, tooLarge: tooLarge}
}

func readSafeErrorBody(r io.Reader) ([]byte, error, bool) {
	return readSafeErrorBodyContext(context.Background(), r)
}

// readSafeErrorBodyContext performs bounded synchronous reads. A reader blocked
// in Read must itself cooperate with request cancellation; no helper goroutine
// is used because it could outlive this call while retaining body ownership.
func readSafeErrorBodyContext(ctx context.Context, r io.Reader) ([]byte, error, bool) {
	body := make([]byte, 0, SafeHTTPErrorBodyLimit)
	buf := make([]byte, 32*1024)
	zeroReads := 0
	for len(body) <= SafeHTTPErrorBodyLimit {
		if err := ctx.Err(); err != nil {
			return append([]byte(nil), body...), err, false
		}
		want := len(buf)
		if remain := SafeHTTPErrorBodyLimit + 1 - len(body); want > remain {
			want = remain
		}
		n, err := r.Read(buf[:want])
		if n > 0 {
			body = append(body, buf[:n]...)
			zeroReads = 0
		}
		if len(body) > SafeHTTPErrorBodyLimit {
			return append([]byte(nil), body[:SafeHTTPErrorBodyLimit]...), err, true
		}
		if err == io.EOF && n > 0 {
			return append([]byte(nil), body...), nil, false
		}
		if err == io.EOF {
			return append([]byte(nil), body...), nil, false
		}
		if err != nil {
			return append([]byte(nil), body...), err, false
		}
		if n == 0 {
			zeroReads++
			if zeroReads >= 100 {
				return append([]byte(nil), body...), io.ErrNoProgress, false
			}
		}
	}
	return append([]byte(nil), body...), nil, false
}
