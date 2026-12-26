# Modern virtual-router read compatibility

The existing `Client.VirtualRouters` service targets the historical `virtualrouters/` routes. The current public guide documents distinct `/virtual_routers/` routes, so this additive slice is explicitly selected with `Client.ModernVirtualRouters()`; it does not alias, replace, or fall back to the historical service.

```go
ctx := context.Background()
client := cloudsigma.NewClient(credentials)
page, response, err := client.ModernVirtualRouters().ListRaw(ctx, &cloudsigma.ModernVirtualRouterPageOptions{
    Limit: ptr(25), Offset: ptr(0), // explicit zero is preserved
})
_ = page
_ = response
_ = err
```

`ptr` is a small caller helper returning a pointer to its argument. All response values are raw JSON and preserve numeric tokens and unknown fields. These calls read exactly one page; they do not follow pagination links. `PackagesRaw` does not decide subscription eligibility or infer available capacity. Service capabilities and resource profile are effective reads only; a pending apply is not readiness. Workflow revisions, desired/applied configuration versions, and traffic-reporting revisions are distinct values.

This SDK slice is not provider-verified. The documentation describes collection `meta` and `objects`, but does not define every package catalogue envelope; the implementation therefore validates only documented page keys and leaves package content raw. The guide describes `/virtual_routers/schema/` as top-level field metadata, not a full nested schema. No live API call, write, binding, traffic test, or QA workflow is part of this example.
