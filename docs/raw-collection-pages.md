# Raw collection pages

`ServersService.ListSummaryRawPage`, `ServersService.ListDetailRawPage`, and `DrivesService.ListDetailRawPage` preserve a validated JSON collection envelope without decoding each row into the SDK's typed models. They are additive read-only alternatives for callers who need fields the typed projections may omit (for example, extensions, flags, jobs, permissions, or distinctions involving JSON null). They do not change existing typed APIs.

Each method performs one GET against its fixed endpoint: `/servers/`, `/servers/detail/`, or `/drives/detail/`. `RawPageOptions` has independent `Limit` and `Offset` pointers: nil omits a query parameter, while a pointer to zero sends zero. Negative values are rejected locally. Parameters are encoded deterministically. A zero limit may ask the provider for every record; prefer a small positive limit.

## Bounds and behavior

A successful call requires HTTP 200 and a strictly valid JSON envelope with an object-valued `meta` containing non-negative integer `limit`, `offset`, and `total_count`, and an `objects` array containing at most 4096 non-null object rows. The complete response is limited to 8 MiB. These are SDK safety bounds and validation requirements, not promises about provider maximum page sizes or whether a provider honors a requested limit. No pagination links are followed; callers can request subsequent offsets explicitly and should use returned metadata rather than assume a page is complete.

The request is bodyless, asks for identity encoding, refuses redirects, and uses the bounded single-dispatch transport path without SDK retry. A trusted underlying transport may itself retry a stale GET. Status and request-ID details are available on the sanitized `*Response` when one is retained, not in the error text. `context.Canceled` and `context.DeadlineExceeded` remain their standard errors. Non-context transport timeouts instead return a fixed safe error implementing `Timeout() bool`; other transport failures use a fixed safe sentinel. These methods do not claim provider availability, write capability, or live-service verification.

`Bytes()` returns a fresh copy of the exact validated JSON envelope. Treat it as potentially sensitive: it may include identifiers, runtime details, credentials or other server/drive data. Do not log or persist it casually. Direct formatting and JSON marshaling redact the payload. Nested fallback formatting also does not reveal the payload, but exact output formatting is not guaranteed; this is not a substitute for protecting bytes explicitly obtained through `Bytes()`.

## Usage

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
limit := 25
page, resp, err := client.Servers.ListSummaryRawPage(ctx, &cloudsigma.RawPageOptions{Limit: &limit})
if err != nil {
    return err
}
_ = resp // inspect status or request ID if needed; do not print the raw payload
_ = page // call Bytes() only when you have a safe, explicit need for the sensitive JSON
```

## Migration and references

Use these methods when typed collection models lose fields or collapse wire-level distinctions. Continue using typed methods when their projections are sufficient. No IDs, filters, or query parameters beyond limit and offset are introduced. See the [servers listing guide](https://docs.cloudsigma.com/en/latest/servers.html#listing), [server detailed listing](https://docs.cloudsigma.com/en/latest/servers.html#detailed-listing), and [drives detailed listing](https://docs.cloudsigma.com/en/latest/drives.html#detailed-listing) for provider documentation; provider contracts may differ from SDK validation bounds.
