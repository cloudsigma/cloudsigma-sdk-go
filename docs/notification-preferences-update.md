# Updating notification preferences safely

`NotificationPreferences.UpdateRaw` sends one `PUT /notification_preferences/` using either a raw single object or an explicit raw array of objects. It preserves member bytes (including `false`, `null`, unknown fields, and large numeric lexemes); it does not infer merge, ownership, delivery, or completion semantics. A successful response is returned as a raw envelope, including opaque `{}` acknowledgements. If `objects` is present, it must be an array of objects.

The API prose says `200 OK`, while examples show `202 Accepted`; both are accepted as acknowledgements. A 202 is not evidence that downstream processing is complete. The operation sends once, refuses all redirects before Location parsing or cookie application, and caps response reads at 8 MiB with bounded overflow detection. A malformed or oversized successful response may mean the server applied the write but the acknowledgement could not be safely parsed. Do not blindly retry: the outcome can be unknown. New policy errors are deliberately sanitized and omit request URLs and response bodies; ordinary HTTP failures retain the SDK's standard typed error and request-ID handling.

No polling, retry, or provider-side behavior is assumed. Use synthetic data in tests; this method does not itself perform a live preference change unless called by an application.
