# Backup scheduler page readers

`BackupSchedulersService.ListPage` and `ListDetailPage` are additive, one-request readers for the documented `/backupschedulers/` and `/backupschedulers/detail/` endpoints. They do not change `List` or `ListDetail`; in particular, legacy `ListOptions.Limit` is a non-pointer field encoded even when zero, where zero means all resources.

```go
limit, offset := 25, 50
items, response, err := client.BackupSchedulers.ListPage(ctx, &cloudsigma.BackupSchedulerPageOptions{
    Type: "backup", Limit: &limit, Offset: &offset,
})
```

Use an exact `Type` of `backup`, `migration`, `dr`, or `snapshot`; empty type omits the filter. The provider guides’ common examples mention only backup/snapshot, while the scheduler API schema enumerates all four choices (including pre:9 migration and DR). This implementation accepts the four documented schema choices without asserting every provider deployment supports every choice. `Limit` and `Offset` pointers are independent: nil omits a query parameter; a pointer to zero sends literal `0`. Negative values and unsupported types fail before credentials or transport access. Detail page usage is otherwise identical with `ListDetailPage`.

The returned slice contains `BackupScheduler` raw-message maps, retaining unknown values and explicit JSON null/false/large numbers. An empty `objects` array returns a nonnil empty slice. The response must have an object `meta` with integer, nonnegative `limit`, `offset`, and `total_count`, plus an `objects` array of objects. Malformed JSON, duplicate keys, invalid Unicode surrogate escapes, null/non-object rows, or missing metadata are rejected. Local safety policy caps the response at the existing 8 MiB transport cap, JSON nesting at 64 via the shared strict validator, and objects at 4096. Pagination is caller-controlled; methods never traverse additional pages. Redirects and retries are not followed.

This change does not add field projection, automatic page walking, or validation of undocumented relationships between metadata and returned row count. The raw scheduler objects remain read representations, not evidence that fields are writable.
