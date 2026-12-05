package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const repoScenarios = "../../scenarios"

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
	buildDir  string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

func binary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end tests build the binary; skipped in -short mode")
	}
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "syncfault-e2e-")
		if buildErr != nil {
			return
		}
		binPath = filepath.Join(buildDir, "syncfault")
		out, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput()
		if err != nil {
			buildErr = errors.New(string(out))
		}
	})
	if buildErr != nil {
		t.Fatalf("building the syncfault binary: %v", buildErr)
	}
	return binPath
}

// runSF runs the built binary and returns stdout and the process exit code.
func runSF(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(binary(t), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("running syncfault %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return stdout.String(), code
}

func decodeLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line is not JSON: %q (%v)", line, err)
		}
		lines = append(lines, m)
	}
	return lines
}

func writeScenario(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const renameSigkillYAML = `name: e2e_rename_sigkill
workload:
  recipe: rename_storm
  params:
    depth: 3
    files: 8
    file_size: { min: 256B, max: 1KiB }
  sides: [A]
fault:
  type: sigkill
  at:
    op_index: 10
runs:
  seeds: [1, 2]
  timeout_s: 30
`

func TestE2ERunJSONCleanOnRefgood(t *testing.T) {
	db := filepath.Join(t.TempDir(), "runs.db")
	out, code := runSF(t, "run", "--json", "--adapter", "refgood",
		"--scenario", filepath.Join(repoScenarios, "basic_crud_none.yaml"), "--seed", "2", "--db", db)
	if code != 0 {
		t.Fatalf("exit %d, output: %s", code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 || lines[0]["verdict"] != "CLEAN" || lines[0]["seed"].(float64) != 2 {
		t.Fatalf("unexpected JSON: %v", lines)
	}
}

func TestE2ESabotagedAdapterExitsWithDataLossCode(t *testing.T) {
	dir := t.TempDir()
	scen := writeScenario(t, dir, "e2e_rename_sigkill", renameSigkillYAML)
	out, code := runSF(t, "run", "--json", "--adapter", "refbad", "--scenario", scen, "--seed", "1",
		"--db", filepath.Join(dir, "runs.db"))
	if code != ExitDataLoss {
		t.Fatalf("expected exit %d, got %d (%s)", ExitDataLoss, code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 || lines[0]["verdict"] != "DATA_LOSS" || lines[0]["exit_code"].(float64) != ExitDataLoss {
		t.Fatalf("unexpected JSON: %v", lines)
	}
}

func TestE2ECmdAdapterDetectsSyncThatDoesNothing(t *testing.T) {
	db := filepath.Join(t.TempDir(), "runs.db")
	out, code := runSF(t, "run", "--json", "--adapter", "cmd", "--sync-cmd", "true",
		"--scenario", filepath.Join(repoScenarios, "basic_crud_none.yaml"), "--seed", "1", "--db", db)
	if code == 0 {
		t.Fatalf("a sync command that copies nothing must not exit 0: %s", out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 || lines[0]["adapter"] != "cmd" || lines[0]["verdict"] == "CLEAN" {
		t.Fatalf("unexpected JSON: %v", lines)
	}
	if int(lines[0]["exit_code"].(float64)) != code {
		t.Fatalf("process exit %d does not match JSON exit_code %v", code, lines[0]["exit_code"])
	}
}

func TestE2ECiJSONEmitsRunsAndSummary(t *testing.T) {
	dir := t.TempDir()
	scenDir := filepath.Join(dir, "scen")
	if err := os.MkdirAll(scenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeScenario(t, scenDir, "e2e_rename_sigkill", renameSigkillYAML)
	db := filepath.Join(dir, "runs.db")

	out, code := runSF(t, "ci", "--json", "--adapter", "refbad", "--suite", "smoke", "--scenarios", scenDir, "--db", db)
	if code != ExitDataLoss {
		t.Fatalf("expected CI to fail with %d, got %d (%s)", ExitDataLoss, code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 3 {
		t.Fatalf("expected 2 run lines and 1 summary line, got %d: %v", len(lines), lines)
	}
	last := lines[len(lines)-1]
	summary, ok := last["summary"].(map[string]any)
	if !ok || summary["worst_verdict"] != "DATA_LOSS" || last["failed"] != true {
		t.Fatalf("unexpected summary line: %v", last)
	}

	out, code = runSF(t, "ci", "--json", "--adapter", "refbad", "--suite", "smoke", "--scenarios", scenDir,
		"--fail-on", "stall", "--db", filepath.Join(dir, "second.db"))
	if code != 0 {
		t.Fatalf("--fail-on stall must ignore DATA_LOSS findings, got exit %d (%s)", code, out)
	}
}

func TestE2EMisuseExitsWithHarnessError(t *testing.T) {
	cases := [][]string{
		{},
		{"nope"},
		{"run"},
		{"run", "--adapter", "cmd", "--scenario", filepath.Join(repoScenarios, "basic_crud_none.yaml")},
		{"run", "--sync-cmd", "true", "--scenario", filepath.Join(repoScenarios, "basic_crud_none.yaml")},
		{"serve", "--addr", "0.0.0.0:0"},
	}
	for _, args := range cases {
		if _, code := runSF(t, args...); code != ExitHarnessError {
			t.Errorf("syncfault %v: expected exit %d, got %d", args, ExitHarnessError, code)
		}
	}
}

func TestE2EServeAnswersHTTP(t *testing.T) {
	cmd := exec.Command(binary(t), "serve", "--addr", "127.0.0.1:0", "--scenarios", repoScenarios)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if i := strings.Index(sc.Text(), "http://"); i >= 0 {
				urlCh <- strings.TrimSpace(sc.Text()[i:])
				break
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()

	var base string
	select {
	case base = <-urlCh:
	case <-time.After(10 * time.Second):
		t.Fatal("serve never printed its address")
	}

	resp, err := http.Get(base + "/v1/health")
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health status %d", resp.StatusCode)
	}

	resp, err = http.Post(base+"/v1/runs", "application/json",
		strings.NewReader(`{"adapter":"refgood","scenario_name":"move_tree_sigkill","seed":1}`))
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	defer resp.Body.Close()
	var res map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || res["verdict"] != "CLEAN" {
		t.Fatalf("unexpected run response %d: %v", resp.StatusCode, res)
	}
}

func TestE2EShrinkMinimizesFailingScenario(t *testing.T) {
	dir := t.TempDir()
	scen := writeScenario(t, dir, "e2e_rename_sigkill", renameSigkillYAML)
	out, code := runSF(t, "shrink", "--json", "--adapter", "refbad", "--scenario", scen, "--seed", "1", "--max-iterations", "30")
	if code != 0 {
		t.Fatalf("shrink exit %d, output: %s", code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("expected 1 JSON line, got %d", len(lines))
	}
	if lines[0]["verdict"] != "DATA_LOSS" || lines[0]["shrunk"] != true {
		t.Fatalf("expected shrunk DATA_LOSS counterexample, got %v", lines[0])
	}
	orig := lines[0]["original_ops"].(float64)
	min := lines[0]["minimal_ops"].(float64)
	if min >= orig {
		t.Fatalf("expected minimal_ops (%v) < original_ops (%v)", min, orig)
	}
}

func TestE2EInspectOutputsIssueBundle(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "runs.db")
	scen := writeScenario(t, dir, "e2e_rename_sigkill", renameSigkillYAML)
	_, code := runSF(t, "run", "--adapter", "refbad", "--scenario", scen, "--seed", "1", "--db", db)
	if code != ExitDataLoss {
		t.Fatalf("expected DATA_LOSS exit %d, got %d", ExitDataLoss, code)
	}

	out, code := runSF(t, "inspect", "--run-id", "refbad-e2e_rename_sigkill-seed-1", "--db", db, "--format", "issue")
	if code != 0 {
		t.Fatalf("inspect exit %d: %s", code, out)
	}
	if !strings.Contains(out, "### SyncFault Finding: `DATA_LOSS`") || !strings.Contains(out, "syncfault shrink --run-id") {
		t.Fatalf("unexpected inspect issue output:\n%s", out)
	}
}
