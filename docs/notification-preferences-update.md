# Updating notification preferences safely

`client.NotificationPreferences.UpdateRaw` sends one `PUT /notification_preferences/`.
Use `cloudsigma.SingleNotificationPreference` with a JSON object or
`cloudsigma.MultipleNotificationPreferences` with a nonempty JSON array of
objects. Neither constructor adds an `objects` wrapper. Both copy the input.

```go
// Construct the request only. Use a contact URI from your own account.
request, err := cloudsigma.SingleNotificationPreference(json.RawMessage(`{
  "contact": "/api/2.0/notification_contacts/example/",
  "medium": "email", "type": "trial_expire", "value": false
}`))
```

Import `encoding/json` and `github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma`.
Check the constructor error before calling the update with a bounded context.
The JSON encoder may compact whitespace and escape strings. Explicit `false`,
`null`, unknown members, array order and numeric lexemes are preserved. This
is structural validation, not confirmation of contact ownership or eligibility.
Duplicate keys, invalid UTF-8 and nesting above 128 levels are refused.

The [API reference](https://docs.cloudsigma.com/en/latest/notification_preferences.html#updating)
lists `200 OK`; its examples show `202 Accepted`. Both are acknowledgements,
not proof of a completed change or notification delivery. The SDK applies its
usual 2xx policy but requires a single JSON response object. If present,
`objects` must be an array of objects. An opaque `{}` is not proof of a match.

The SDK does not retry, follow redirects, poll or traverse pagination. It
reads at most 8 MiB plus one overflow detection byte and stops on 100 empty
reads. A custom transport must honor cancellation and must not replay writes.
On transport failure, cancellation, redirect or an invalid acknowledgement,
the service may have applied the change. **Reconcile before retrying.**
Check for a nil response on error. Ordinary HTTP failures use the shared
error policy. Treat contact data, raw responses and legacy errors as sensitive.
