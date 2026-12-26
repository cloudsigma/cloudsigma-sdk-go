# Public API evidence ledger

Reviewed **2026-12-25** against Go source `8639e216ee0db257006ec45df715f24364e11091`.
This is an audit baseline, **not** a live qualification or release claim. No account or provider is needed to reproduce it.

## What is counted

* `sources.json` locks all 80 HTML documents named by the public Sphinx search index, including the space-prefixed OmniFabric page, an unlinked backfilling guide, and 25 router subguides. Utility indexes and search forms are not API guides. SHA-256 covers the exact HTML (including site metadata); template changes also require review. Never execute downloaded content.
* `operations.csv` has one key per HTTP verb, templated path and distinct action (including HA's body selector). 143 Sphinx declarations normalize to 128 operations; 6 more come from examples or general discovery and 38 from modern router guides, for **172**. Repeated examples and option-specific declarations are not additional base operations. `OPTIONS` is one generic operation, not one per path. SDK endpoint bindings were reviewed manually; the generator checks referenced exported signatures and anchors, not behavioral equivalence. The private inventory helper uses Go's standard-library parser and AST, parses only top-level `cloudsigma/*.go` files, excludes `_test.go`, and never loads or executes SDK packages.
* **121** rows have named bindings but are conservatively `partial` until their request, response, error and variant evidence is complete. One is generic-only and **50** lack a named binding. `missing` does not mean a custom HTTP client cannot send a request. `unmapped_sdk.csv` explicitly distinguishes 14 unmatched legacy methods from local-only `Client.Usage` and `Client.ModernVirtualRouters` accessors when present; neither accessors nor missing historical names are HTTP operation bindings. The historical `virtualrouters/` methods are **not** evidence for `virtual_routers/`.
* The standalone ledger uses the pinned baseline SDK. When all 25 additional reviewed service methods are present, 20 add a named binding and five extend an existing one. That gives **141** partial, **1** generic-only and **30** missing operations, not live verification. The two local accessors add no HTTP operations. These counts describe the source combination, not a released version.
* `representations.csv` covers the baseline response disposition per operation and the three traffic export choices (174 rows). JSON is the documented general default, not a claim that every successful response has a body. `shared.csv` dispositions global XML, encoding, authentication, discovery, and adjacent protocols separately; it does not multiply every REST operation by every global encoding. XML per-endpoint support is unknown. `variants.csv` tracks 66 selected request variants, including six policy-object operations and feature-specific full saves. Neither table is a count of distinct resources.
* `fields.csv` contains strict HTTP example paths by **operation × direction × normalized path**. It is a lower bound, not all possible fields: 297 request, 56 query, 1,524 response. A link names an existing concrete assertion and its input line; absence of a link means **not yet adjudicated**, not absent support. There are 30 reviewed links across those paths and 16 base operations with selected test witnesses. A positive test does not imply all fields or all semantics are proven. The live column remains unverified.
* Two conditional reviewed field groups add 12 `GET /usage/` paths and 13 `PUT /notification_preferences/` paths only when their exact named binding is active. Seven reviewed assertion/input/call groups share six assertion lines across five named cases. Each group pins the entire test file by SHA-256 and binds the selector, fixture and SDK call to its case. Usage checks cover three query options, raw metadata, records and the objects array. Notification requests share `preferencesUpdateWire.RoundTrip` via `tc.raw` → `w.want`, with separate `single` and `multiple` inputs. Response links use the raw objects comparison in the separate selector test’s `single` case. `--tests` requires each linked case, not just its parent. Counts are 30 for the standalone baseline, 42 or 43 for either isolated service, and 55 when both are present. These raw synthetic tests prove neither provider behavior nor notification delivery. Receipts remain structural and unauthenticated, not source-bound execution attestations.
* `schemas.csv` holds 355 declared paths across 20 scoped schema examples, retaining type, read-only, required and nullable metadata. Blank is unknown. A schema display in a guide alone does not establish an addressable HTTP schema operation. `fragments.csv` records unpaired structured snippets; `guide_rows.csv` keeps grouped router and scheduler field labels intact. These ledgers overlap and must not be summed. Examples are not schemas; keys representing dynamic resources are collapsed for pricing and current usage. No fixture values are copied. `exceptions.csv` identifies malformed, conflicting or unpaired cases needing review. Do not treat a local snapshot example on a remote guide as a successful remote operation.
* Some documentation conflicts remain: `/tag/` vs `/tags/`, `/drive/upload/` vs `/drives/upload/`, IP address vs UUID, missing leading or trailing slashes, and local vs remote snapshot filters. Resolve with reviewed evidence; never replay a write to discover which spelling works. `/user/` values that appear only as resource links are not independent method declarations.

## Reconciling a source change

The checked-in CSVs must describe the SDK in the **same checkout**. The baseline
methods stay mandatory. An optional reviewed binding is included only when its
method is present with the approved signature and source location. A new export,
a changed descriptor or the loss of a required binding needs explicit review.
After reviewing the wire contract and the resulting diff, regenerate on the
actual combined revision. Never copy a projected CSV into a baseline checkout.
Route presence is not field-level, provider or delivery evidence.

## Reproduce

From the repository root use Python 3.10+ with `lxml` (verified with Python 3.12.3, lxml 6.0.2), curl, and Go. Keep snapshots and test output outside the repository. Run the remote check only from trusted code, without provider credentials. The `--cache` destination must not exist; an unavailable or changed document fails closed.

```sh
work=$(mktemp -d)
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off
python3 docs/contract/sources.py --cache "$work/docs"
python3 docs/contract/sources.py --offline "$work/docs"
go test -count=1 -json ./... > "$work/tests.jsonl"
python3 docs/contract/build.py "$work/docs" --check --tests "$work/tests.jsonl"
python3 -m unittest discover -s docs/contract -p 'test_*.py'
```

`--tests` strictly validates the nonempty Go JSONL event stream: each package must start and end successfully (with package-level no-test skip accepted only for the internal inventory helper); test events must be paired and ordered, and each required witness must pass in the exact SDK package. Malformed JSON, duplicate object keys, failures, missing tests, skips in place of required passes, foreign-package substitutions, and events after package terminal are rejected. This is structural validation only: a valid receipt is not authenticated or bound to source, revision, or command, and cannot establish execution of an individual branch by name. Only a trusted harness can attest provenance; review each cited line on the same source revision. A detector run without arguments (`python3 docs/contract/sources.py`) compares the live public website without storing responses. On drift, inspect changed documentation and source anchors, update the reviewed mappings, then explicitly record reviewed inputs with `sources.py --offline DIR --record-reviewed` and regenerate with `build.py DIR`. Review the resulting diff and rerun all checks; never update the lock automatically. The snapshot and statement profile are distinct from direct HTTP/SDK NEXT evidence.
