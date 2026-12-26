# Historical usage

Import `github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma`. Given a configured `client` and a context `ctx`, request a single page:

```go
limit := 1500
page, resp, err := client.Usage().ListRaw(ctx, cloudsigma.UsageListOptions{
    PollTimeGT: "2024-04-01",
    PollTimeLT: "2024-04-02",
    Limit:      &limit,
})
```

Both date-only bounds are **exclusive**. Supply valid, increasing `YYYY-MM-DD` dates (years 0001–9999). Nil `Limit` leaves the size to the provider. An explicit zero requests all matching records, still subject to the 8 MiB response cap. The reader never follows pagination links or retries. It rejects duplicate keys, malformed records and JSON nested more than 128 levels deep.

On success, `(*page)["meta"]` and `(*page)["objects"]` are raw JSON. Decode `objects` with `json.Unmarshal` into `[]cloudsigma.UsageRecord` to retain exact amount strings, fractional timestamps, numeric tokens and unknown fields. The SDK does not infer billing units or totals. Treat usage data, HTTP errors and request IDs as sensitive.

On error, check `resp` for nil before inspecting its status. The shared legacy HTTP error decoder expects an array. An object-shaped error body can yield a JSON type mismatch alongside a status-bearing response instead of an `ErrorResponse`. For 301/302/303/307/308 the SDK refuses the redirect before parsing the target or applying cookies and returns only the status and request ID, not the body or target.

The public reference declares `GET /usage/`, but its example omits the trailing slash. This method uses only the declared route. Slash handling, provider filtering and pagination have not been verified live. No offset support is assumed. This reader is separate from current and burst usage.
