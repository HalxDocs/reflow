# Benchmarks (local, indicative)

Throughput numbers are machine- and deployment-relative. They exist to guide
batch-size choices and catch regressions — not as throughput claims.

## Method

`scripts/bench-local.sh` seeds a scratch PostgreSQL table (20,000 rows),
boots the real API + worker against local PostgreSQL 16 and a Temporal dev
server, then times full `merge_upsert` backfills at several batch sizes
(destination truncated and batch log cleared between runs).

```bash
PGPORT=5433 bash scripts/bench-local.sh   # PGPORT = host port of your PG
```

## Results (development machine, local containers, 2026-12-13)

| Batch size | Batches | Wall time | Throughput |
|---:|---:|---:|---:|
| 50 | 400 | 50.8 s | ~394 rows/s |
| 500 | 40 | 5.3 s | ~3,774 rows/s |
| 5000 | 4 | 2.1 s | ~9,346 rows/s |

## Reading the numbers

- **Per-batch overhead dominates at small sizes.** Each batch costs several
  activity round-trips (read, write, checkpoint advance, progress/event
  writes). At batch_size=50 that fixed cost is paid 400 times.
- **5,000 is near the local ceiling for this shape** (single partition,
  sequential batches, local PG on both sides). Larger batches mostly move the
  bottleneck to the destination insert itself.
- **Rate limiting** (`--rate-limit`) caps throughput below these numbers by
  design; concurrency is v1-sequential per partition, so partitioning is the
  scaling lever once multi-partition execution lands.

Rule of thumb from these runs: prefer batch sizes in the **500–5,000** range
for bulk backfills; use small batches only when you need fine-grained
progress visibility or tight memory bounds.
