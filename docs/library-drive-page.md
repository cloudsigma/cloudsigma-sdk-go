# Read one library-drive page

`LibraryDrives.ListRawPage` issues a bodyless `GET /libdrives/` through the
bounded reader. It does not change `List`, `Get`, `GetRaw`, `Clone`, or the
existing option and drive types. It does not follow redirects or fetch another
page. There is no SDK retry loop; caller-supplied transports can have their own
behavior.

```go
limit := 5
page, response, err := client.LibraryDrives.ListRawPage(ctx, &cloudsigma.LibraryDrivePageOptions{Limit: &limit})
if err != nil {
    return err
}
// Consume page.Bytes() privately. response.Meta contains the pagination values.
```

`Limit` and `Offset` are optional pointers. Nil omits the parameter and explicit
zero is sent literally. The server can interpret `limit=0` as all resources;
prefer a small positive limit. Negative values are rejected before looking up
credentials. There is no filter passthrough or automatic traversal. See the
[library listing](https://docs.cloudsigma.com/en/latest/libdrives.html#listing)
(request `pre:1`, response `pre:2`) for the `limit=5` example.

The reader requires HTTP 200, JSON with identity encoding, and a response body
no larger than 8 MiB. The top-level object must have `meta` and `objects`.
Metadata requires nonnegative JSON integers `limit`, `offset` and `total_count`
fitting the platform's `int`. The array may hold at most 4,096 non-null objects.
The reader rejects duplicate members, ambiguous capitalization of reserved
keys, invalid UTF-8, unpaired surrogates, excessive nesting and trailing data.
It does not infer a drive schema or enforce a relationship between row count
and metadata. A service may return extensions or nullable fields.

`LibraryDrivePage.Bytes()` returns an independent copy of the exact validated
JSON envelope, including unknown fields, numeric spelling and explicit nulls.
These bytes can include credentials or other sensitive provider data. Do not
log them or forward them as write requests. Ordinary formatting and JSON
marshaling of the wrapper are redacted, not a way to serialize the page. Nil
and zero-value wrappers return nil bytes. Only an explicit byte read exposes
the response. The offline guide fixture does not establish live coverage.
