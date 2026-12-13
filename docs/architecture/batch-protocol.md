# Batch protocol

Reflow's value depends on correctness under partial failure. A progress bar
isn't enough. This document defines what "a completed batch" means, including
what happens when an outcome is **unknown**.

## Batch identity

```
batch_id = sha256( run_id ‖ partition_id ‖ start_key ‖ start_valid ‖ end_key )
```

Derived from **immutable run configuration + source partition + key range**
(run_id uniquely pins the frozen config snapshot). Retries of the same batch
reuse the same `batch_id`. `DeriveBatchIDFromConfig` is provided for
configuration-anchored derivation. `batch_key` is a stable per-run key (last
key / range label).

## Batch lifecycle

`pending → running → committed | failed | needs-reconciliation`

- `committed`: destination outcome **confirmed** (verified / reconciled);
  checkpoint advanced; event + progress recorded.
- `failed`: permanent error or retries exhausted without confirmation that no
  side effects occurred; checkpoint **not** advanced past unconfirmed data.
- `needs-reconciliation`: outcome **unknown**; checkpoint **not** advanced;
  human/automated reconciliation required; run marked `needs-reconciliation`,
  **never** silently `completed`.

## Steps (per bounded batch)

1. **Derive** deterministic `batch_id` from immutable run + partition + key
   range.
2. **Read** a bounded, repeatable range in stable key order:
   - keyset pagination: `WHERE key > last_committed_key ORDER BY key ASC
     LIMIT n`; `key > start` / `key < end` bounds; **no OFFSET.**
   - stable ordering key: immutable, unique, indexed; integer or text; source
     records changing mid-run must match `consistency_model`.
3. **Transform** deterministically where possible.
4. **Write** to staging or an idempotent destination op; attach `batch_id` +
   business keys.
5. **Commit / merge** keyed on `batch_id` + stable business keys; repeated
   attempts don't create duplicate logical records. Semantics:
   `append` (+ batch marker dedup), `merge_upsert`, `replace_partition`.
   PostgreSQL v1: `append`, `merge_upsert`, `replace_partition`; temporary
   staging table + `COPY` + `INSERT ... ON CONFLICT`; transactional
   `_reflow_batch_log`. `replace_partition` deletes the partition values in
   staging before inserting, atomically with the batch marker.
   **Consistency model** (enforced, not just declared):
   `high_water_mark` captures `max(key)` at plan time; the bound threads
   through every batch activity as an inclusive `HighWaterKey`, so rows
   inserted after planning are excluded from the run. `immutable_range`
   is an operator-attested stable range. `snapshot` is rejected in v1 —
   no source holds one transaction across a whole run.
6. **Verify** destination outcome: `verified`, query/load IDs, batch marker,
   source vs destination counts / keys where supported.
7. **Only after confirmed destination outcome**, `Advance` checkpoint +
   mark `committed` + append events + update run progress. Checkpoint:
   `last_committed_key`, `batch_id`, `version`, `status`, `updated_at`,
   `job_id`, `run_id`, `partition_id`. **Monotonic:** progress never moves
   backwards; **versioned:** optimistic concurrency; conditional writes; stale
   workers can't advance; checkpoint writes happen **after** destination
   commit, not before. Checkpoint + batch outcome atomic when destination &
   checkpoint share a transactional system; cross-system relies on idempotency
   + reconciliation.
8. **If uncertain, reconcile before retrying or advancing.** Retryable
   transient errors are retried **only because** supported writes are
   idempotent. Permanent errors don't retry. Unknown → `needs-reconciliation`
   + `Reconcile`. `Reconcile` checks batch marker / query id / destination
   counts. **Temporal retries an activity when it can't determine completion;
   at-least-once delivery; no generic exactly-once.**

## Retry classification

- `retryable` — transient (network, throttle, timeout pre-commit, etc.);
  exponential backoff + jitter; bounded `max_attempts`.
- `permanent` — config, schema, permissions, validation, unsupported; no retry;
  run `failed`.
- `uncertain` — can't tell whether destination committed; **reconcile first**;
  `needs-reconciliation` if can't resolve. Conservative default for unknown
  errors.

## Final run status is a claim about remote state

A run is marked `completed` only on **positive evidence** from the destination,
never from local accounting alone. Before `completed`, the workflow:

1. enumerates every batch recorded as `committed` for the run;
2. checks the number of records it believes it committed matches that set;
3. asks the destination to reconcile each batch ID;
4. requires `committed` status and a destination row count equal to the
   recorded count for that batch; and
5. requires the reconciled counts to sum to the run's destination count.

If any step cannot be performed or disagrees — listing fails, the destination
query errors or returns `unknown`/`not_committed`, the count differs, or the
batch set is incomplete — the run becomes `needs-reconciliation` with
`error_code=reconciliation_unverified` and a human-readable reason. Reflow
does **not** fall back to `completed` when it cannot see the destination.
This deliberately means a non-persistent or per-invocation destination (for
example the `memory` test connector) can never produce `completed`: its
reconciliation truth is not durable across activities, so the honest outcome
is `needs-reconciliation`.

## Source consistency

Declared per job (`consistency_model`), enforced as follows in v1:

- **high_water_mark** *(enforced)*: `Plan` captures `max(key)` over the
  planned range; every batch read is bounded inclusively by that key, so
  rows inserted after planning are excluded from this run. Updates/deletes
  of already-read keys are not retroactively visible (keyset already passed
  them); CDC catch-up remains future work.
- **immutable_range** *(default)*: the operator attests the ordered key
  range is stable for the run's duration (append-only / immutable keyspace,
  or a bounded range via `start_key`/`end_key`). Reflow cannot enforce this
  assumption — it is recorded in the plan risks.
- **snapshot**: **rejected in v1** (`ErrUnsupported` at validation and in
  both source `Plan` implementations). A true snapshot would require
  holding one repeatable-read transaction open across the whole run; use
  `high_water_mark` instead.

## Pause / resume / cancel (batch boundary)

- **Pause:** stop claiming new batches; let in-flight batch finish (its
  confirmed checkpoint stays); checkpoint retains last committed; `paused`.
- **Resume:** read checkpoint; continue keyset from `last_committed_key`;
  `running`. No re-reading committed keys; no rewriting committed batches
  (idempotent replay safe anyway).
- **Cancel:** stop claiming new batches; in-flight batch completes or is
  safely abandoned; checkpoint retains last *committed* batch; `cancelled`.
- Deployment replacement / worker kill: Temporal + checkpoint + idempotency
  make retry safe. No pod-restart recovery assumption.

## Failure cases (tested + listed)

Worker crashes before destination; worker writes then crashes before recording
success; **network timeout after destination accepted**; two workers same
partition (lease / duplicate scheduling); source changes mid-run; destination
throttled/unavailable; pause while batch in flight; deployment replaces
workers; workflow upgraded with active runs; duplicate starts; stale checkpoint
versions; checkpoint backwards; invalid key types; injection attempts in
identifiers; uncertain commit response; concurrent checkpoint advance;
committed-but-response-lost (**release gate**); destination replay; verify
failure; checkpoint-not-advancing; stalled run.
