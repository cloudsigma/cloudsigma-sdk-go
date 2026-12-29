# Migrating code that uses `Server.Jobs`

In v0.15.1, `Server` has no `Jobs` field. The newer SDK adds it as a response-only `json.RawMessage`. Two patterns can break when you upgrade:

- **Positional literals.** Replace `Server` literals that list values in field order with keyed fields such as `sdk.Server{Name: name}`. Adding a field changes the number of values required.
- **Promoted selectors.** If you embed both `sdk.Server` and a local type with a `Jobs` field at the same depth, `w.Jobs` becomes ambiguous. Select `w.Local.Jobs` for the local value, or `w.Server.Jobs` for the SDK response on versions that provide it.

This example uses only fields available in both versions:

```go
package main

import sdk "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"

type Local struct{ Jobs string }

type Wrapper struct {
	sdk.Server
	Local
}

func main() {
	w := Wrapper{
		Server: sdk.Server{Name: "example"},
		Local:  Local{Jobs: "local"},
	}
	if w.Local.Jobs != "local" || w.Server.Name != "example" {
		panic("unexpected wrapper fields")
	}
}
```

## Reading job data

SDK service methods that use the server response decoder preserve the raw `jobs` value. An absent field leaves `Jobs` nil; JSON `null` and `[]` remain distinct. Neither presence nor an empty list establishes that a job is complete.

The field has the `json:"-"` tag. Ordinary `json.Marshal` of `sdk.Server` omits it. Direct `json.Unmarshal` into `sdk.Server` ignores it, so reusing a struct can leave an old `Jobs` value in place. These rules do not remove keys from arbitrary maps you supply yourself.

Copying a `Server` shares the underlying `Jobs` bytes. If you need to modify them independently, import `encoding/json` and copy with `append(json.RawMessage(nil), w.Server.Jobs...)`. Treat the raw data as sensitive and avoid logging it.
