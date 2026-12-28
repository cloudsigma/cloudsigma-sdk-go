package cloudsigma

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

type noWriteRedirectsKey struct{}

// ErrWriteRedirect indicates that a write request received a redirect. The
// initial request may already have taken effect; callers must not blindly retry.
var ErrWriteRedirect = errors.New("write redirect refused; outcome unknown")

// WithNoWriteRedirects opts a single Client.Do call into refusing redirects
// for POST, PUT, PATCH, and DELETE requests. It does not cover retries inside
// custom transports or proxies.
func WithNoWriteRedirects(ctx context.Context) context.Context {
	return context.WithValue(ctx, noWriteRedirectsKey{}, true)
}

func (c *Client) doWithWritePolicy(ctx context.Context, req *http.Request, v interface{}, client *http.Client) (*Response, error) {
	if ctx.Value(noWriteRedirectsKey{}) != true || req == nil {
		return c.do(ctx, req, v, client)
	}
	switch strings.ToUpper(req.Method) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		protected := req.Clone(ctx)
		protected.GetBody = nil
		return c.doResourceAction(ctx, protected, v, ErrWriteRedirect)
	default:
		return c.do(ctx, req, v, client)
	}
}
