## Summary
Describe what this PR changes and why.

## Related Issue
Closes #

## Verification Checklist
- [ ] `gofmt -l cmd internal sdk` produces no output
- [ ] `go vet ./...` passes
- [ ] `go test -count=1 ./...` passes (`TEST_POSTGRES_DSN` tested if store/SQL touched)
- [ ] `pnpm test`, `pnpm typecheck`, and `pnpm build` pass (if frontend touched)
- [ ] Python tests pass (`sdk/python/tests` & `tests/templates_examples`, if touched)
- [ ] Public `/a/:token` room behavior & secrets isolation preserved
- [ ] No `.env`, tokens, or temporary artifacts committed
