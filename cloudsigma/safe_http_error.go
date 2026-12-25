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
	body, readErr, tooLarge := readSafeErrorBody(resp.Body)
	if ctx.Err() != nil && readErr == nil {
		readErr = ctx.Err()
	}
	if tooLarge {
		readErr = ErrSafeHTTPBodyTooLarge
	}
	// Capture is deliberately opt-in and explicitly marked incomplete on overflow
	// or read failure so callers cannot mistake a prefix for a complete body.
	if tooLarge {
		retainErrorDetailsContext(ctx, body, errors.Join(readErr, ErrSafeHTTPBodyTooLarge))
	} else if readErr != nil {
		retainErrorDetailsContext(ctx, body, errors.Join(readErr, ErrSafeHTTPBodyRead))
	} else {
		retainErrorDetailsContext(ctx, body, nil)
	}
	return &SafeHTTPError{statusCode: resp.StatusCode, tooLarge: tooLarge}
}

func readSafeErrorBody(r io.Reader) ([]byte, error, bool) {
	body, err := io.ReadAll(io.LimitReader(r, SafeHTTPErrorBodyLimit+1))
	if len(body) > SafeHTTPErrorBodyLimit {
		return append([]byte(nil), body[:SafeHTTPErrorBodyLimit]...), err, true
	}
	return append([]byte(nil), body...), err, false
}
