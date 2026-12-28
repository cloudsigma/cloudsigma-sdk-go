# Read a server without losing runtime fields

Use `client.Servers.GetRaw(ctx, id)` when the [server detail response](https://docs.cloudsigma.com/en/latest/servers.html#server-runtime-and-server-details) includes data outside the `Server` model, such as per-drive I/O counters. Existing `Servers.Get` and the public `Server` type do not change.

```go
// client is a configured *cloudsigma.Client. Use a context with a deadline.
func serverStatus(ctx context.Context, client *cloudsigma.Client, id string) (string, error) {
    raw, _, err := client.Servers.GetRaw(ctx, id)
    if err != nil {
        return "", err
    }
    var result struct {
        Status string `json:"status"`
    }
    if err := json.Unmarshal(raw.Bytes(), &result); err != nil {
        return "", errors.New("invalid server status")
    }
    return result.Status, nil
}
```

This example uses `context`, `encoding/json`, `errors` and `github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma`. `Bytes` returns a new copy of the exact accepted JSON on every call. For unknown fields, use `json.RawMessage` or `Decoder.UseNumber` to avoid rounding large numbers. Missing, null, false, zero and empty values remain distinct in the raw object.

**Keep response data private.** It may include a VNC password, identifiers or metadata. Ordinary formatting and JSON marshaling of the wrapper are redacted; explicitly extracted bytes are not. Do not log them, attach them to errors, or send a response back as a writable server definition. The bytes are held behind an indirect copy accessor, not in a slice or string reachable by `fmt`'s fallback reflection, so diagnostic formatting of copied or nested values does not enumerate the payload (including with unsupported or byte-oriented verbs). This prevents accidental formatting disclosure; it is not a security boundary against a caller with memory access or direct access to `Bytes`.

The SDK sends a bodyless GET to the configured endpoint and never follows a redirect or pagination link. It does not use a cookie jar, poll, or perform SDK retries. A caller-supplied transport is trusted; the underlying HTTP transport may retry a safe GET on a stale connection. Use a bounded context and a transport that respects it.

The reader uses a conservative single path segment (1–128 ASCII letters, digits, `_` or `-`), excluding `detail`, `availability_groups`, `schema`, `upload` and `action` without regard to case. This is SDK policy, not provider UUID grammar. It requires HTTP 200, identity encoding, JSON media type and consistent framing. The response is limited to 8 MiB and checked for strict UTF-8, paired surrogate escapes, unique JSON members and bounded nesting. It must be one object with an exact matching `uuid`, not an `objects` collection or `action` envelope. Unknown fields otherwise remain intact. This is not a full provider schema, a readiness check or proof of field writability.

On an unexpected non-redirect HTTP status, inspect the sanitized response's status and optional request ID. Redirects and malformed responses return no data. Errors do not expose the response body or populate opt-in error details. Use `errors.Is` for cancellation, deadlines and the request, redirect, response and transport error classes, or `errors.As` for timeouts.
