# Modern virtual-router traffic reads

The modern service exposes two additive, read-only methods:

- `TrafficSettingsRaw(ctx, id)` → `GET virtual_routers/{id}/traffic-reporting/`
- `TrafficSummaryRaw(ctx, id, opts)` → `GET virtual_routers/{id}/traffic-reporting/summary/`

Both return a raw JSON object, `*Response`, and an error. Unknown fields, JSON nulls, and number spelling/precision remain available in `json.RawMessage`. The implementation uses modern virtual-router IDs and endpoints; it does not alias the legacy `/virtualrouters/` API.

Summary options accept optional `Since` and `Until`, plus `Top *int`. Times use a strict RFC 3339 subset: uppercase `T`/`Z`, seconds, optional 1–9 fractional digits, and either `Z` or a signed `HH:MM` offset (hours 00–23, minutes 00–59). Original strings and offset precision are URL-encoded and sent without normalization. Both bounds, when present, are compared by instant; reversed periods are rejected. `Top` is omitted when nil and accepts only 1–50, including explicit values without conflating absence with zero. The server's default top is not imposed by the SDK.

These are one-dispatch GETs only. Redirects are refused before net/http redirect processing; the existing modern response guard limits reads to 8 MiB plus one overflow byte and stops repeated empty reads. Successful representations must be `application/json` and a strict JSON object (including the shared recursive duplicate-key and nesting checks). Non-success status is reported safely without embedding URL, credentials, response body, headers, provider text, or arbitrary transport diagnostics in the printable error. The separate returned response, where available, remains caller-owned and may contain sensitive metadata. Cancellation and established safe sentinels are retained.

These choices describe SDK validation and privacy policy, not provider guarantees. This does not claim traffic-data completeness, entitlement, retention, readiness, or billing semantics. Event pages and CSV/NDJSON exports are intentionally unsupported here and require a separate review. No live API access or provider-account tests are part of verification.
