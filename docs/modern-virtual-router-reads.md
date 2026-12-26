# Modern virtual-router read compatibility

The existing `Client.VirtualRouters` service targets historical `virtualrouters/` routes. The current public guide documents distinct `/virtual_routers/` routes, selected explicitly with `Client.ModernVirtualRouters()`. This additive service does not alias, replace, or fall back to the historical service.

Construction-only external consumer example (does not perform a request):

```go
package example

import (
    "context"
    "github.com/cloudsigma/cloudsigma-sdk-go"
)

func prepare(client *cloudsigma.Client) {
    ctx := context.Background()
    limit := 25
    options := &cloudsigma.ModernVirtualRouterPageOptions{Limit: &limit}
    service := client.ModernVirtualRouters()
    _, _, _, _ = ctx, options, service, client
}
```

To read, call `service.ListRaw(ctx, options)`; that method sends one GET request. Nil pagination pointers omit a query parameter; pointers to zero preserve explicit zero. Negative values are rejected. Responses remain raw JSON, retaining numeric tokens and unknown fields. The implementation refuses redirect responses, reads at most 8 MiB, and rejects malformed page shapes. It does not follow pagination links.

`PackagesRaw` does not decide subscription eligibility or infer stock, balances, or capacity; missing fields remain missing. Service capabilities and resource profile are effective reads only; a pending apply is not readiness. Workflow revisions, desired/applied configuration versions, and traffic-reporting revisions are distinct values.

This SDK slice is not provider-verified. The guide documents collection `meta` and `objects`, but does not define every package catalogue envelope, so package content stays raw. `/virtual_routers/schema/` describes top-level fields rather than a full nested schema. No live API call, write, binding, traffic test, or QA workflow is part of this documentation.
