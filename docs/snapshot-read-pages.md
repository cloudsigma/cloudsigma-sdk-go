# Snapshot read pages (Go SDK)

The new `SnapshotsService` and `RemoteSnapshotsService` `ListSummaryPage` and `ListDetailPage` methods issue one GET and return one raw page. They do not follow `meta.next`, retry, or fetch subsequent pages. Existing snapshot methods and their response types are unchanged. `SnapshotCollectionRaw` preserves complete `objects`, `meta`, and unknown top-level values as `json.RawMessage`, including numeric precision.

## Separate resources and projections

Local summary/detail requests use `GET /snapshots/` and `GET /snapshots/detail/`. Remote summary/detail use `GET /remotesnapshots/` and `GET /remotesnapshots/detail/`; the remote methods never fall back to local snapshots. `Fields` is an optional comma-separated API projection, not a local response filter. Empty/nil options omit all controls. A non-nil `Limit` or `Offset` pointer sends its value, including explicit zero; negative values are rejected before dispatch. Thus `Limit: ptr(0)` asks the API for its documented all-items behavior, while options containing only fields or drive do not accidentally send `limit=0`. Caller options are not modified.

Detail requests accept optional `Drive`. The SDK uses the detail endpoint for explicit filtering. Documentation is inconsistent: remote snapshot prose declares drive on an item path, while its displayed GET example uses `detail/?limit=0&drive=…`; examples also show local paths in the remote guide. This SDK does not infer fallback or reinterpret those examples. The `items`/`detail` distinction and server support for projections beyond documented fields are not independently verified here; confirm with Go-specific NEXT before relying on them.

## Safety and response ownership

A successful response must be a single JSON envelope with one `objects` array of non-null JSON objects; optional `meta` must be an object or null. Duplicate top-level keys, malformed input, and trailing JSON documents are rejected. The receiver is unchanged on validation failure. The SDK refuses redirects with `ErrSnapshotPageRedirect` before parsing `Location`, including same-origin redirects to a local resource. A pre-canceled context makes no transport dispatch. These explicit single-page methods use a guarded one-call policy, not automatic SDK retries. A custom transport remains responsible for its own internal behavior. Returned raw messages are owned by the caller and do not alias request options or transport buffers.

The SDK reads at most **64 MiB** of page data and one overflow detection byte. Oversized successful pages fail with `ErrSnapshotPageTooLarge`; use server-side pagination or projection. Processing stops after 100 consecutive empty reads. HTTP error responses preserve normal SDK status handling. Each response body is closed once. Custom transports and blocking readers must cooperate with the request context. The input-byte limit is not a total heap allocation guarantee.
