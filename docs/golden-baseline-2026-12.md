# Golden baseline — December 2026

This document records the three reference metrics for Sprint 1. Each metric is
computed by `internal/store/golden_baseline_test.go` (`TestGoldenBaseline`),
which runs ten fixed synthetic scenarios with mock members only.

## Metrics

1. Runs that ended without an explicit `end_reason` (ratio): **0.0000** (post Sprint 1).
2. Repetition rate (3-gram overlap between turns of one run): **0.0000** average across turns (post Sprint 1).
3. Groups paused because of timeout (ratio): **0.0000** (post Sprint 1).

## Scenarios

The ten scenarios cover: auto round robin, @mention-directed turns, leader round,
review flow, parallel round, timeout skip, all-timeout pause, budget exceeded,
human stop, and an Arabic-named group. At least three scenarios use Arabic names.

## Before Sprint 1

Pre-Sprint-1 numbers were not captured in this branch, because the run/turn
ledger did not exist yet. The post-Sprint-1 values above are the new baseline to
compare future sprints against. Run `go test -run TestGoldenBaseline ./internal/store/`
to reproduce them.