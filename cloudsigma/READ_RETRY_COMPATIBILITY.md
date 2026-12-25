# Opt-in retries for read operations

Existing calls still make a single SDK attempt. To enable a finite budget on one read, derive a context from the operation's own parent:

```go
ctx := cloudsigma.WithReadRetry(parent, cloudsigma.ReadRetryPolicy{
    Attempts: 3, MaxElapsed: 10 * time.Second,
    BaseDelay: 100 * time.Millisecond, MaxDelay: 2 * time.Second,
})
job, response, err := client.Jobs.Get(ctx, jobID)
```

`Attempts` includes the initial request (2–5). `MaxElapsed` must be positive and at most two minutes. Delays must be positive with `BaseDelay <= MaxDelay <= 30s`. An invalid policy shadows an earlier policy and `Client.Do` returns `ErrInvalidReadRetryPolicy` before its network dispatch. Operations with a separate transport or internal mutation guard do not consult this option. Do not wrap write operations to try to make them safe.

Only direct bodyless GET/HEAD requests to the selected API collection, object or summary/detail routes in `readRetryEligible` are considered. Unrecognized paths, actions, account authentication, file transfers, method overrides, redirects, requests with bodies, and writer destinations do not gain retries. Some valid reads (such as IP literals and nested resources) remain single-attempt by design. No changes to the caller's HTTP client, transport, cookies or redirect configuration are required. The SDK never adds a retry to a write. This does not override standard library transport behavior, existing redirect handling or arbitrary caller-supplied middleware.

Before response consumption, 429, 502, 503, 504, transport timeouts other than context expiry, and pre-response unexpected EOF can retry. Backoff doubles up to `MaxDelay`, with equal jitter. A valid `Retry-After` in seconds or HTTP-date is a lower bound; conflicting, invalid, excessive or unaffordable hints stop retries and leave the last response for normal handling. An earlier parent or HTTP deadline wins. Intermediate response bodies are closed without an unbounded drain. The last response retains normal error and request-ID handling. No response decoding failure, partial stream or application-level job failure is retried.

The SDK deadline covers the HTTP operation and final body processing, not request construction or credential retrieval. It is cooperative: custom transports and response bodies must respect the request context. The SDK cannot interrupt arbitrary CPU-bound decoding, callbacks or blocked custom reads. A retry is not a readiness poll; an accepted mutation may still need separate read-only status checks.
