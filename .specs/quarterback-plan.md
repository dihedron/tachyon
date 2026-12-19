# Quarterback v1 — implementation plan

Status: proposed, 2026-12-19. Spec: `quarterback-core-engine.md`. Work agreed for later: `quarterback-backlog.md`.

v1 delivers the engine of the spec with no state store (spec §12, first tier). Milestones are ordered so that each one builds on tested code and ends in a working, released-quality state: tests written first from the acceptance criteria below (AGENTS.md rule 4), 80% coverage on what it touches (rule 16), lint clean, docs updated.

The first milestones use the standard library only. From M5 on, new dependencies are needed (`go.starlark.net`, `google.golang.org/protobuf`, `google.golang.org/grpc`, `github.com/hashicorp/go-plugin`, `golang.org/x/crypto/ssh`, `go.yaml.in/yaml/v3`, the maintained successor of `gopkg.in/yaml.v3`): see "Dependencies" at the end.

## M1 — Command line and foundations (standard library) — done

- `completion <shell>` (bash, zsh, fish, PowerShell), ported from raphael, generated from the go-flags parser.
- Package layout for the object/verb CLI: `internal/command/<object>`; objects are added as their milestone lands, never as stubs.
- `internal/redact`: the redactor (registered secret values, schema fields typed `secret`, name patterns), used by every sink.

Acceptance: completion scripts list exactly the commands and options of the parser; the redactor masks every registered value in text, JSON and diffs, including values split across writes; fuzz target on the redactor.

## M2 — Events, output and run records (standard library) — done

- Event model of spec §11 (`run.*`, `task.*`, `op.*`, `exec`, `log`, `warn`), `seq`, `ts`, `run_id`, `task_id`; JSON Schema published.
- Ordered event bus; sinks: `--output plain`, `--output json`, `--events-file`; the human renderer follows in M8.
- Run record writer (`.quarterback/runs/<run_id>/`) and `record list`, `record show`, `record diff`.
- Exit codes of spec §11; parse errors exit with 3 (usage). `record diff --exit-code` exits with 1 when the runs differ.

Acceptance: events arrive in `seq` order under concurrent producers; every sink sees redacted data only; a run record re-renders identically with `record show`.

## M3 — Inventory model and selection (standard library) — done

- Hosts, groups, vars; merge rule of spec §5 (host over group, conflicting groups fail with both names); runtime hosts.
- Selection expression language (`group:`, `host:` globs, `var:` comparisons, `and`/`or`/`not`, parentheses) with a hand-written parser; `--limit` intersection; empty-selection warning.
- `HostSet` operations (union, intersection, difference, filter, sort, batches).

Acceptance: every merge conflict is reported with both groups; selection results are deterministic and in inventory order; fuzz target on the expression parser.

## M4 — Scheduler and durability interface (standard library) — done

- `Durability` interface of spec §12 and its `direct` implementation (the only one in v1).
- Scheduler: `parallel`, `serial` (integer, percentage and canary batches, `pause`), `spawn`/`join`, failure policies (`max_fail`, `fail_fast`), `--forks`, per-host operation lock, cooperative cancellation, deadlines per operation and per run.
- Stable hierarchical task IDs (spec §11).

Acceptance: driven by fake operations in Go tests, including the race detector and a randomized stress test: limits are never exceeded, failure policies stop exactly where specified, results are in inventory order, task IDs are identical across runs.

## M5 — Language runtime (needs go.starlark.net) — done

- Loader: `//` project paths, `@std//`, `@op//`; frozen module globals; resolve options without `while` and recursion; step budget per thread.
- Entry point and `PARAMS`; `ctx` (params, inventory, mode, run ID, run start time); builtins of spec §3 (`struct`, `record`, `json`, `yaml.decode`, `template.render`, `fail`, `assert_`, `log`, `secret`, `attempt`, `retry`, `wait_for`).
- Engine types of spec §4 bridged to M2–M4; freezing across concurrency boundaries.
- `inventory.star` loading and `inventory show`; `play run` and `play lint` (loads and literal arguments).

Acceptance: a program cannot loop forever (each mechanism of spec §3 has a test); no clock, randomness or environment is reachable; a play with no operations runs end to end with events and a run record.

Moved: `wait_for` is declared and fails with a clear message until the SSH transport of M7 lands. Added: `inventory show`'s plain and JSON output, the inventory and parameter snapshots in the run record, and `@std//dicts.star` as the first standard-library module.

## M6 — Plugin protocol and operation registry (needs protobuf, gRPC, go-plugin) — done

- Protocol of spec §9: handshake, `Provider`, `InventorySource`, `Executor` and `Events` services, generic `Value`, separate `secrets` map, manifest and schemas.
- Plugin host with lockfile pinning (`plugin install`, `plugin lock`, `plugin list`); operation registry with schema validation of inputs and outputs; `operation list`, `operation show`.
- Go plugin SDK (`pkg/sdk`) with struct-tag schemas and the idempotency conformance harness; the in-process `std` plugin skeleton.

Acceptance: arguments and results that break a schema are refused with the field path; a plugin never receives an unresolved secret; an unpinned or mismatched plugin does not start.

Moved: hosts are out of reach until the SSH transport of M7 lands, so `cmd.run`, the one operation of the `std` skeleton, fails with `kind = "unreachable"`; `_check` and Unknown values come with M9. Plugins and inventory sources get the defaults of their settings only, until `quarterback.yaml` is read (below, M7). `SecretSource` (`vault:`, `sops:`) is not part of the protocol yet: backlog B-7. Added: `PerHost.changed()` and `any_changed`, secrets returned by operations, `-i plugin:NAME`, `plugins.json` in the run record, a 16 KiB cap on strings in the events of operations.

## M7 — Remote execution (needs golang.org/x/crypto/ssh) — done

- SSH transport: agent, keys and certificates, strict host keys, jump hosts, one multiplexed connection per host, channel cap.
- `quarterback.yaml` (strict decoding, spec §13) with the settings of plugins, inventory sources and the transport; `config show`.
- `qblib` (POSIX `sh`, embedded), feature probe, preamble, scriptlet invocation on stdin; result protocol parser; raw output capture with caps.
- Privilege escalation: passwordless `sudo`/`doas`; password mode per group (spec §10).
- File transfer (`cat` into temp, checksum, rename; SFTP for large files); host lease.

Acceptance: `qblib` passes `shellcheck -s sh` and runs under dash, BusyBox ash and bash in tests; the result parser has a fuzz target and never mistakes command output for a record; a lease blocks a second run on the same host.

Changed: no SFTP (`cat` is fast enough, spec §10); password escalation writes no file on the target; features that are missing are probed again. Added: `wait_for`, `password` and `jump` in the inventory, `make lab` (Debian, AlmaLinux and Alpine in containers; a BSD is backlog B-10), log and warning records as events. Moved: helpers of the SDK for the records of a scriptlet come with the first operations that need them (M8).

## M8 — Core operations and human output — done

- Namespaces of the Ansible assessment: `cmd`, `file` (including `line`, `block`, `replace`, `download`, `unpack`), `user`, `pkg`, `service`, `facts`, `conn`, `system`, `http`.
- The human renderer (live task tree, collapsed `ok`, diffs on `changed`, stderr on `failed`).

Acceptance: every operation passes the idempotency harness on Debian, a RHEL-like distribution and Alpine targets; `file.line`/`block`/`replace` refuse to write on a checksum mismatch.

Changed: `file.content` takes secret text in an argument of its own, `secret_data`; `file.unpack` needs `creates`; `file.replace` refuses an expression that matches its own replacement. Added: `http.get`, which changes nothing; `service.restart` and `reload`; scriptlets left for the end of the run (`at_end`, for `file.tempdir`); `HostSet.filter()` (was B-11); services under systemd and OpenRC in the lab. Moved: `system.reboot` is tested against a simulated host only, because containers share the boot ID of their machine (B-12); `authorized_key` goes to the `ssh` plugin; what else is left is B-13 to B-16.

## M9 — Check mode, lint and tests

- `play check`: predictions, Unknown values and their propagation (spec §6), `is_known`.
- `play lint`: static validation of operation calls with literal arguments, futures that escape without `join`.
- `play test` with mocked operations.
- Git modules: `load("@git//...")`, `module lock`, `module vendor`.

Acceptance: a check run of the worked example of spec §13 reports every downstream operation of an unprovisioned VM as "would run, inputs unknown"; lint finds a misspelled argument without running anything.

## M10 — Lab, documents and release 0.1.0

- Lab on LXD: done for six Linux distributions (`quarterback-lab.md`); to do: FreeBSD, and driving it by a play (B-17); soak run planned overnight (rules 10, 14, 15).
- Setup Guide, Operator's Guide, Architecture and Design Guide, Plugin Developer's Guide, Language Reference (rule 12).
- README Status section and release 0.1.0 (rule 18).

## Dependencies

New modules are fetched from the Go module proxy as usual, by CI and by the development sandbox (which needs `proxy.golang.org`, `sum.golang.org` and `storage.googleapis.com` allowed).
