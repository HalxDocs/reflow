---
name: Feature request
about: Propose a connector, write semantics, or an operational capability
title: "feat: "
labels: enhancement
---

## Problem

<!-- What backfill/migration pain does this solve? Who hits it? -->

## Proposal

<!-- The behavior you want, including consistency/idempotency expectations. -->

## Alternatives considered

## Connector checklist (if proposing a connector)

- [ ] Source, destination, or both?
- [ ] How are writes made idempotent (stable keys? batch marker?)
- [ ] Can `Reconcile` determine commit truth after a lost response?
- [ ] Bulk/staged load path (not row-by-row)?
- [ ] Available test instance for live verification?

## Scope acknowledgment

Reflow deliberately does **not** offer: generic exactly-once across arbitrary
systems, a raw SQL proxy, or automatic schema evolution. Proposals should
work within at-least-once + idempotency + reconciliation.
