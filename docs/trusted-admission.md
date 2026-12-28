# Reserved trusted-read admission contract

`tools/trusted_admission.py` compares independently supplied policy, bracketing
repository snapshots, and producer observation bytes. Its only positive result
is `offline-consistent`; callers must require exact equality. This is a pure
metadata consistency check, not authentication, a GitHub success, approval,
merge or deployment permission. Inputs must be obtained from independently
trusted sources under immutable owner-controlled policy. Forged but mutually
consistent inputs pass: the comparison cannot self-bootstrap trust.

The reserved `.github/workflows/trusted-next-read.yml` path is a contract name,
not an existing or activated workflow. Current master has no trusted producer.
Event names, run IDs, attempt numbers, status strings and false execution flags
are claims, not evidence. A future collector must independently authenticate
the producer, pin the run before QA, check latest/current run state afterward,
read protected GitHub metadata before and after, and independently establish
all applicable current human and stale-review checks. Recheck all sources before
any later action and enforce single-use/replay prevention externally. No queue,
PR, fork, tag, schedule, merge-group or PR-target event is a substitute.

The interface rejects malformed, oversized, duplicate-key or schema-divergent
JSON without returning input details. It performs no I/O, network, secret or
environment access, subprocess, status write or provider call. Offline tests
use synthetic claims only and do not establish a live trusted signal.
