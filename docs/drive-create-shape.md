# Opt-in drive creation with an explicit wire shape

`(*DrivesService).CreateWithShape(ctx, shape, drives)` is a separate, opt-in creation path. Existing `Create` and `DriveCreateRequest` behavior is unchanged. It makes exactly one `POST drives/`; there are no implicit defaults, tag lookups, ACL follow-ups, retries, or redirect following.

The public input is `DriveCreateSpec{Media, Name string; Size int64; StorageType string; TagIDs []string}`. The result is `([]string, *Response, error)`: only validated UUID strings are returned, never decoded through `Drive` (whose `Size` is platform-width `int`). Use one of:

- `DriveCreateObject`: exactly one drive, sent as one object.
- `DriveCreateObjects`: sent as `{"objects":[...]}`.
- `DriveCreateArray`: sent as a bare array.

For every request shape, the acknowledgement is required to have the exact `{"objects":[...]}` envelope; response shape is independent of request shape.

A wire drive contains only `media`, `name`, `size`, optional nonempty `storage_type`, and optional `tags`. `TagIDs == nil` omits `tags`; a non-nil empty slice sends `"tags":[]`. Tags must be canonical hyphenated UUID strings (hex digits may be either case), unique without case sensitivity. They are explicit tag identifiers; no `Tag` objects are accepted and no ACL change is made. Tags can grant/share access according to the account's tag configuration: verify their implications before use.

SDK input policy: 1–256 drives; name is 1–1024 UTF-8 bytes and media is 1–128 UTF-8 bytes; both must be non-whitespace and exclude C0 controls and DEL. Size must be positive `int64`. Storage type is omitted when empty; if supplied it is 1–128 UTF-8 bytes, non-whitespace, with the same control-character restriction. At most 256 tag IDs per drive. These are SDK validation limits, not provider guarantees. Inputs are validated and copied before credential retrieval; caller-owned data is not mutated.

A successful call requires HTTP 201 and a strict, bounded JSON acknowledgement in the required `objects` envelope with a row count matching the input count. Each row must contain an exact lowercase `uuid` key with a safe, unique identifier; other response fields are allowed but ignored. Output order is the response order and is not a provider ordering guarantee. The acknowledgement does not promise drive readiness, storage placement, or any other live state.

Redirects are refused and the SDK does not replay the POST. Once dispatched, a transport, cancellation, or malformed-response error can leave the create outcome unknown. Do not retry blindly; reconcile with your own application workflow. A custom transport should likewise avoid replaying request bodies or requests unless the caller deliberately accepts duplicate creation risk.
