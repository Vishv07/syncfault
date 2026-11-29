# Go SDK, Zero-Code CLI Adapter, HTTP API, and GitHub Action

SyncFault can be used in four ways depending on your language and CI setup:

1. **Public Go SDK (`pkg/syncfault`)**: Import SyncFault directly inside `go test` suites.
2. **Zero-Code Shell Adapter (`--adapter cmd --sync-cmd ...`)**: Fault-test any CLI sync tool (`rsync`, `rclone`, custom binaries) without writing Go.
3. **Local JSON HTTP API (`syncfault serve`)**: Drive SyncFault from Python, Rust, TypeScript, or Swift test runners.
4. **GitHub Action (`action.yml`)**: Run suites in CI and publish the Markdown scorecard to `$GITHUB_STEP_SUMMARY`.

---

## 1. Public Go SDK (`pkg/syncfault`)

```go
package mysync_test

import (
	"context"
	"testing"

	"github.com/Vishv07/syncfault/pkg/syncfault"
)

func TestMySyncSurvivesFaults(t *testing.T) {
	syncfault.AssertClean(t, syncfault.Spec{
		Recipe:  "case_collision",
		Fault:   "volatile_write",
		OpIndex: 6,
		Seeds:   syncfault.SeedRange(1, 10),
		SyncFunc: func(ctx context.Context, d syncfault.Dirs) error {
			return mySync.RunOnce(ctx, d.SideA, d.SideB)
		},
	})
}
```

Available helpers in `pkg/syncfault`:

- `syncfault.AssertClean(t, spec)`: Runs all seeds in `spec` and fails `t` with the exact `run_id` and `seed` on any non-`CLEAN` verdict.
- `syncfault.Run(ctx, spec)`: Returns `([]syncfault.Result, error)` for custom assertions.
- `syncfault.SeedRange(from, to)`: Expands an inclusive `uint64` seed range.
- `syncfault.Catalog()`: Returns the registered workload recipe names and fault injector names.

---

## 2. Zero-Code Shell Adapter (`--adapter cmd`)

Test any CLI command by passing `--adapter cmd` and `--sync-cmd` with `{sideA}`, `{sideB}`, `{remote}`, and `{work}` placeholders (also exported as `SYNCFAULT_SIDE_A`, `SYNCFAULT_SIDE_B`, `SYNCFAULT_REMOTE`, and `SYNCFAULT_WORK`):

```bash
./syncfault run \
  --adapter cmd \
  --sync-cmd "rsync -a --update {sideA}/ {sideB}/ && rsync -a --update {sideB}/ {sideA}/" \
  --scenario scenarios/basic_crud_none.yaml \
  --seed 7
```

With `--json`, `run`, `suite`, and `ci` emit one JSON object per line:

```bash
./syncfault run --json --adapter refgood --scenario scenarios/basic_crud_none.yaml --seed 4
```

---

## 3. Local JSON HTTP API (`syncfault serve`)

Start the loopback-only HTTP server:

```bash
./syncfault serve --addr 127.0.0.1:8475 --scenarios scenarios
```

Pass `--allow-cmd` only if you want `POST /v1/runs` to accept `"adapter": "cmd"` requests. Non-loopback bind addresses (such as `0.0.0.0`) are rejected.

### Endpoints

- `GET /v1/health`: Returns `{"status":"ok"}`.
- `GET /v1/catalog`: Lists registered `recipes`, `faults`, `adapters`, `scenarios`, `verdicts`, and `cmd_enabled`.
- `POST /v1/runs`: Executes a named scenario (`scenario_name`) or inline YAML (`scenario_yaml`) for a given `adapter` and `seed`, returning `RunJSON`.
- `POST /v1/verify`: Pure Oracle + Verifier check over caller-supplied `entries`, `side_a`, `side_b`, `remote`, `policy`, and `converged` without touching disk.

Example:

```bash
curl -s -X POST http://127.0.0.1:8475/v1/runs \
  -H 'Content-Type: application/json' \
  -d '{"adapter":"refgood","scenario_name":"case_collision_sigkill","seed":2}'
```

---

## 4. Reusable GitHub Action (`action.yml`)

Add SyncFault to `.github/workflows/ci.yml`:

```yaml
- uses: Vishv07/syncfault@main
  with:
    adapter: cmd
    sync-cmd: "./my-sync-bin --src {sideA} --dst {sideB}"
    suite: smoke
    fail-on: data_loss,wrong_bytes
```

The action builds `syncfault`, runs `syncfault ci --json`, appends `scorecard.md` to `$GITHUB_STEP_SUMMARY`, sets the `exit-code` output, and uploads the report and `.jsonl` log as a workflow artifact.
