# ADR-009: Consistency models are enforced, snapshot is rejected in v1

Status: Accepted
Date: 2026-12-13

## Context

Jobs declare a `consistency_model` (`immutable_range`, `high_water_mark`,
`snapshot`), but originally nothing enforced it: the PostgreSQL `Plan`
hardcoded `immutable_range` regardless of the declared model. A declared
model that is silently ignored is worse than no model — operators believe
they have a guarantee they do not.

## Decision

- **`high_water_mark` (enforced):** `Plan` captures `max(key)` over the
  planned range as `HighWaterKey`. The bound threads Plan → Partition →
  every `BatchInput` → `ReadSpec.HighWaterKey` (inclusive; distinct from
  the exclusive `EndKey`), so rows inserted after planning are excluded
  from the run. Proven by live PostgreSQL and workflow tests.
- **`immutable_range` (default):** operator-attested stable range; recorded
  in plan risks. Reflow cannot enforce another system's immutability.
- **`snapshot` (rejected in v1):** validation and both source `Plan`
  implementations return `ErrUnsupported` with guidance to use
  `high_water_mark`. Holding one repeatable-read transaction across an
  entire multi-batch run is explicitly not supported.

`ErrUnsupported` is classified permanent by the engine: retrying cannot fix
an unsupported operation.

## Consequences

- Existing jobs declaring `snapshot` now fail validation loudly instead of
  running with false guarantees (intended breaking change, pre-1.0).
- Live tests caught a real implementation trap: `max(key::text)` compares
  integer keys lexicographically; the max is computed in native ordering
  and cast afterwards (`max(key)::text`).
