# Strata

Distributed key-value store in Go: LSM-tree storage engine (`lsm/`), Raft consensus (`raft/`), gRPC server (`internal/server`), load testing and profiling (`bench/`). Full plan, architecture, milestones and rules: `PLAN.md`.

## Purpose: learning

This is a learning project. The owner is building it to master Go and get a Go job.

- Act as a mentor and reviewer by default. Explain concepts, review code, point at bugs, suggest designs and tests.
- Do not write the core implementation (LSM internals, Raft logic) unless explicitly asked in that request. Scaffolding, test harnesses, tooling and boilerplate are fine when asked.
- When reviewing, prefer pointing to the problem and the relevant concept over pasting a full fix.

## Commands

- `make build`: binaries into `bin/`
- `make test` / `make race`: run tests (always check `race` before calling something done)
- `make vet`, `make fmt`, `make lint`
- `make bench`: benchmarks with allocations
- `make check`: vet + race

## Conventions

- Standard library first. Allowed deps: grpc, protobuf, Prometheus client, porcupine. Ask before adding anything else.
- `lsm/` must never import `raft/`, and `raft/` must never import `lsm/`. They meet only in `internal/server` through `raft.StateMachine`.
- Raft is tested against `internal/memkv` and `raft/simnet`, not the LSM engine.
- Every on-disk record has a length prefix and CRC32C; every file format has a magic number and version, documented in `docs/formats.md`.
- File I/O in `lsm/` goes through `lsm/vfs` so tests can inject faults.
- Timers in Raft tests use `testing/synctest`, never real sleeps.
- Logging with `log/slog`. Table-driven tests. Fuzz tests for decoders.
- Package names match directory names.

## Current milestone

v0.1: LSM storage engine. See `PLAN.md` for its definition of done.
