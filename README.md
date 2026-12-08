# SyncFault

**SyncFault is a deterministic fault-injection correctness harness for file-synchronization tools.**

Think *"Jepsen, but for desktop file sync."*

---

## Why SyncFault Exists

Suppose a user renames `thesis_draft.docx` to `thesis_final.docx` and their laptop battery dies at that exact instant. Inside a file-sync engine, a rename is multiple state transitions; the crash landed between them. On reboot, does the tool recover the file, duplicate it, wedge itself, or propagate the half-finished delete to the cloud and back to the laptop, destroying every copy?

SyncFault makes that crash happen on demand, anchored to a deterministic operation index, across thousands of seeded runs, and verifies every byte of the resulting replicas against an Oracle of acceptable end states.

Each run produces one of five severity-ordered verdicts:

```
DATA_LOSS (40) > WRONG_BYTES (30) > DUPLICATE (20) > STALL (10) > CLEAN (0)
```

---

## Architecture

```
 scenarios/*.yaml --> +------------------------------------------+
                      | ORCHESTRATOR (seeded PCG stream)         |
                      |  * workload driver   * fault injector    |
                      |  * append-only fsynced run journal       |
                      +-------------------+----------------------+
                                          | controls (never reaches inside target)
                 +------------------------v---------------------------------+
                 | SANDBOX  ($XDG_RUNTIME_DIR/syncfault/<run_id>/)          |
                 |  sideA/ <--> [ target process ] <--> remote <--> sideB/  |
                 |   (bisync | alto | unison | mutagen | syncthing | ref*)  |
                 +------------------------+---------------------------------+
                                          | after quiescence loop
                      +-------------------v----------------------+
                      | ORACLE: acceptable end states from journal|
                      | VERIFIER: walk A, B, remote -> classify   |
                      +-------------------+----------------------+
                                          v
                       runs.db (SQLite) --> report/scorecard.md & index.html
```

---

## Built-In Workload Recipes & Fault Injectors

- **11 Workload Recipes:** `basic_crud`, `rename_storm`, `move_tree`, `mass_delete`, `concurrent_edit`, `many_small_files`, `one_huge_file`, `case_collision` (case-only renames across APFS/NTFS/ext4), `unicode_norm` (NFC vs NFD UTF-8 path normalization), `symlink_swap` (atomic release directory swaps), and `partition_rejoin` (3-replica offline node C rejoin).
- **9 Fault Injectors:** `none`, `sigkill` (including `in_flight: true` live mid-transfer subprocess kills), `netcut`, `netslow`, `enospc`, `volatile_write` (in-flight file mutation during active sync), `clock_skew` (NTP drift and 2s FAT32 `mtime` coarsening), `state_corrupt` (local state-listing cache corruption), and `http_fault` (WebDAV/S3 HTTP 429/500/412 and mid-body TCP resets via `{remoteURL}`).
- **Failure Inspector & Counterexample Shrinker:** `syncfault inspect --run-id <id> --format issue` exports a copy-pasteable GitHub issue bundle, and `syncfault shrink` minimizes failing workloads via delta debugging (`ddmin`).
- **Multi-Language Clients & OpenAPI 3.1:** Zero-dependency Python (`clients/python/syncfault.py`) and TypeScript (`clients/ts/syncfault.ts`) wrappers plus `docs/openapi.yaml` for `syncfault serve`.
- **8 Target Adapters:** `bisync` (`rclone bisync`), `alto`, `unison`, `mutagen`, `syncthing`, `cmd` (any shell command via `--sync-cmd`), `refgood` (reference pass target), and `refbad` (sabotaged reference fail target).

---

## Use SyncFault as an SDK, CLI, HTTP API, or GitHub Action

### 1. Public Go SDK (`pkg/syncfault`)

```go
syncfault.AssertClean(t, syncfault.Spec{
    Recipe:   "case_collision",
    Fault:    "volatile_write",
    OpIndex:  6,
    Seeds:    syncfault.SeedRange(1, 10),
    SyncFunc: func(ctx context.Context, d syncfault.Dirs) error {
        return mySync.RunOnce(ctx, d.SideA, d.SideB)
    },
})
```

### 2. Zero-Code Shell Command Adapter (`--adapter cmd`)

```bash
./syncfault run \
  --adapter cmd \
  --sync-cmd "rsync -a --update {sideA}/ {sideB}/ && rsync -a --update {sideB}/ {sideA}/" \
  --scenario scenarios/basic_crud_none.yaml \
  --seed 7 \
  --json
```

### 3. Local JSON HTTP API (`syncfault serve`)

```bash
./syncfault serve --addr 127.0.0.1:8475 --scenarios scenarios
curl -s -X POST http://127.0.0.1:8475/v1/runs \
  -d '{"adapter":"refgood","scenario_name":"case_collision_sigkill","seed":2}'
```

### 4. GitHub Action (`action.yml`)

```yaml
- uses: Vishv07/syncfault@main
  with:
    adapter: cmd
    sync-cmd: "./my-sync-bin --src {sideA} --dst {sideB}"
    suite: smoke
```

---

## Quickstart

```bash
# 1. Build the single static binary
go build -o syncfault ./cmd/syncfault

# 2. Verify host environment and sandbox capabilities
./syncfault doctor

# 3. Run the Self-Validation Gate (verifies refgood passes and refbad is caught 10/10)
./syncfault selfcheck

# 4. Run a single scenario with a specific seed
./syncfault run --adapter refgood --scenario scenarios/case_collision_sigkill.yaml --seed 412

# 5. Replay a recorded run deterministically 10 times
./syncfault replay --run-id refgood-case_collision_sigkill-seed-412 --replays 10

# 6. Shrink a failing workload into a minimal counterexample
./syncfault shrink --adapter refbad --scenario scenarios/rename_storm_sigkill.yaml --seed 1

# 7. Run a full scenario suite and generate the Markdown + HTML scorecard
./syncfault suite --adapter bisync --suite smoke --db runs.db
./syncfault report --db runs.db --out report/
```

---

## CLI Exit Codes

| Exit Code | Meaning |
|---:|---|
| `0` | `CLEAN`: Replicas converged to an acceptable state |
| `2` | Harness or configuration error (never masquerades as a verdict) |
| `10` | `STALL`: Failed to converge within the quiescence window |
| `20` | `DUPLICATE`: Unexpected duplicate artifacts remain |
| `30` | `WRONG_BYTES`: Torn or corrupted file content hash detected |
| `40` | `DATA_LOSS`: Required file version missing across all replicas and trash |

---

## Testing SyncFault

```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go build -o syncfault ./cmd/syncfault
./syncfault doctor
./syncfault selfcheck
```

---

## Documentation

- [Go SDK, Shell Adapter, HTTP API, and GitHub Action](docs/sdk-and-api.md)
- [Methodology, Oracle Semantics & Quiescence Rule](docs/methodology.md)
- [Write a Target Adapter in an Afternoon](docs/adapters.md)
- [Author Scenarios in YAML Without Writing Go](docs/scenarios.md)
- [Responsible Disclosure Policy](docs/disclosure.md)
- [Contributing & Good First Issues](CONTRIBUTING.md)

---

## Limitations

- **Process, network, quota, clock, and cache faults:** SyncFault injects `sigkill`, `netcut`, `netslow`, `enospc`, `volatile_write`, `clock_skew`, and `state_corrupt`. VM/QEMU snapshot power-loss testing (destroying unsynced kernel page cache) is planned for future releases.
- **Two-replica topology:** Tests `sideA <-> remote <-> sideB`; multi-node mesh topologies are planned for future releases.
- **Not a speed benchmark:** Convergence time is recorded strictly as a secondary diagnostic metric.

## License

Apache-2.0. See [LICENSE](LICENSE).
