# Refusing redirects for write requests

`WithNoWriteRedirects(ctx)` is an opt-in for `Client.Do`. It refuses HTTP
301, 302, 303, 307, and 308 responses for POST, PUT, PATCH, and DELETE,
regardless of the `Location` header. The returned error is
`cloudsigma.ErrWriteRedirect`; the initial request may already have taken
effect, so do not blindly retry it.

```go
ctx := cloudsigma.WithNoWriteRedirects(context.Background())
resp, err := client.Do(ctx, request, result)
```

The option is context-scoped and does not change the legacy behavior of other
calls. GET, HEAD, OPTIONS, and unspecified methods are not opted into this
policy. Method-override headers are not interpreted. Existing operation-specific
redirect guards retain their more specific errors. The SDK cannot prevent
independent retries performed inside a custom transport, proxy, or provider;
callers remain responsible for trusting their transport configuration.
