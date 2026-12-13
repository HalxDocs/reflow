# ADR-008: Repository uses SHA-1 object format (GitHub Actions compatibility)

Status: Accepted
Date: 2026-12-13

## Context

The repository was initially created in SHA-256 object format. GitHub hosts
such repositories, but the Actions ecosystem cannot fetch them:
`actions/checkout` fails with `couldn't find remote ref <sha>` and a stock
SHA-1 git client reports `mismatched algorithms: client sha1; server
sha256`. Every CI job therefore failed at checkout before running anything.

## Decision

Recreate the repository in SHA-1 object format via
`git fast-export` → `git fast-import`, preserving all commits, messages,
authorship, tags, and file contents (verified byte-identical trees and
subject sequences). The SHA-256 remote is preserved at
`HalxDocs/reflow-sha256` for reference.

## Consequences

- Commit hashes changed (object format), so old hash references in external
  documents are stale; the working URL is unchanged.
- CI (checkout, govulncheck, caches) works with stock tooling.
- Revisit only if/when GitHub Actions natively supports SHA-256 remotes.
