# Opt-in bounded HTTP errors

Clients created with `WithSafeHTTPError()` receive a `*SafeHTTPError` for every non-2xx HTTP response from `Client.Do`. Its `StatusCode` and `errors.Is(err, ErrSafeHTTPStatus)` expose status classification; over-limit bodies additionally match `ErrSafeHTTPBodyTooLarge`. Its error text contains only the numeric HTTP status. The response still carries its request ID for deliberate caller inspection.

The mode reads at most `SafeHTTPErrorBodyLimit+1` bytes, detecting oversized bodies without draining arbitrary tails. JSON envelope shape does not affect classification. It does not retry, wait, or replay a request. Successful responses retain existing decoding behavior. Without the option, legacy behavior is unchanged; standalone `CheckResponse` also remains legacy behavior.

Raw error payloads are retained only when the call context is explicitly wrapped with `WithErrorDetails`. That capture is bounded and copied. `ErrorDetails.ReadError()` is non-nil for an incomplete read, including a detected oversized body, so a retained prefix is not represented as complete. Treat captured bytes as sensitive.

This boundary covers HTTP response status errors only. Transport, credential-provider and successful-response decode errors are not sanitized by this option. It does not establish a general safe-logging guarantee for caller data or other SDK errors.
