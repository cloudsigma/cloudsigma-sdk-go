# Modern virtual-router read compatibility

The existing `Client.VirtualRouters` service targets historical `virtualrouters/` routes. The current public guide documents distinct `/virtual_routers/` routes, selected explicitly with `Client.ModernVirtualRouters()`. This additive service does not alias, replace, or fall back to the historical service.

Construction-only external consumer example (does not perform a request):

```go
package example

import "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"

func prepare(client *cloudsigma.Client) (*cloudsigma.ModernVirtualRouterService, *cloudsigma.ModernVirtualRouterPageOptions) {
	limit := 25
	options := &cloudsigma.ModernVirtualRouterPageOptions{Limit: &limit}
	return client.ModernVirtualRouters(), options
}
```

With `service, options := prepare(client)` and a bounded context `ctx`, call `service.ListRaw(ctx, options)`; that method sends one GET request. Nil pagination pointers omit a query parameter; pointers to zero preserve explicit zero. Negative values are rejected. Responses remain raw JSON, retaining numeric tokens and unknown fields. The implementation refuses redirect responses, accepts up to 8 MiB with one additional overflow detection byte and a 128-level nesting limit, and rejects malformed page shapes. It does not follow pagination links.

`PackagesRaw` does not decide subscription eligibility or infer stock, balances, or capacity; missing fields remain missing. Service capabilities and resource profile are effective reads only; a pending apply is not readiness. Workflow revisions, desired/applied configuration versions, and traffic-reporting revisions are distinct values.

This SDK slice is not provider-verified. The guide documents collection `meta` and `objects`, but does not define every package catalogue envelope, so package content stays raw. `/virtual_routers/schema/` describes top-level fields rather than a full nested schema. No live API call, write, binding, traffic test, or QA workflow is part of this documentation.


The SDK limits router identifiers to nonempty ASCII letters, digits, `_` and `-`, excluding the reserved route names `detail`, `schema` and `packages` regardless of case. This is a conservative route policy, not a provider UUID grammar. The returned `uuid` must match the requested ID; an optional `resource_uri` must agree in the canonical `/api/2.0/virtual_routers/{uuid}/` form. Package, schema, capability and profile results are modeled as raw objects pending provider confirmation. `limit=0` asks for all items, not an empty page; prefer a positive bound.

Reads stop after 100 consecutive empty reads. A custom transport or body that blocks must cooperate with cancellation. Responses and legacy transport/API errors can contain private data; do not log them indiscriminately. No automatic follow-up or subscription action is performed. This additive API is not in the previously published v0.15.1 release.
