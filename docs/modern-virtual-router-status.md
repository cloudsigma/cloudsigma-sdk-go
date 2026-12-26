# Modern virtual-router operational reads

`Client.ModernVirtualRouters()` exposes eight additive, raw JSON GET methods:
`ApplicationCatalogueRaw`, `BackupsRaw`, `DomainFilteringReportRaw`, `HARaw`,
`IPSecCapabilitiesRaw`, `IPSecStatusRaw`, `PolicyObjectsRaw`, and `RoutingStatusRaw`.
Each takes a context and router ID and returns a raw object, response metadata, and
an error. Use raw values where the provider may add fields or where this SDK does
not assert an exhaustive response schema.

These calls perform one read only. They do not poll, follow pagination or response
URLs, infer readiness/reachability/eligibility, or mutate configuration. In
particular, `HARaw` is status rather than HA reconciliation; stale or unavailable
observations are not evidence of health. IPsec IKE establishment is distinct from
ESP child-SA installation, and counters can reset on rekey. A 503 capability
response remains an API error.

```go
status, _, err := client.ModernVirtualRouters().RoutingStatusRaw(ctx, routerID)
if err != nil {
    return err
}
// Inspect fields such as status, observed_at, stale, and section truncation
// according to the API contract; do not infer traffic reachability from them.
_ = status
```

The method tests use synthetic responses only; they do not establish live account
eligibility or router health.
