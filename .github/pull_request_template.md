## Summary

<!-- What changes and why. Link the issue if one exists. -->

## Verification

- [ ] `gofmt -l .` clean, `go vet ./...` clean
- [ ] `go test ./... -count=1 -race` passes
- [ ] Live PostgreSQL tests pass (`TEST_POSTGRES_DSN=... go test ./...`)
- [ ] `make e2e-postgres` (or compose/kind equivalent) passes when behavior changed
- [ ] New behavior has tests; bug fixes include a regression test
- [ ] Docs updated (README / docs / changelog) and "verified" claims name their evidence

## Risk notes

<!-- Anything about migrations, workflow versioning, rollback, or data safety
operators should know before merging. -->
