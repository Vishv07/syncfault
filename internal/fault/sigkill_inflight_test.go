package fault

import (
	"context"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Vishv07/syncfault/internal/journal"
	"github.com/Vishv07/syncfault/internal/sandbox"
)

func TestSigkillInFlightKillsLiveSubprocess(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	sb, err := sandbox.New("sigkill-inflight-test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Teardown()

	j, err := journal.Open("sigkill-inflight-test", filepath.Join(sb.Work, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()

	var activePID atomic.Int64
	inj := NewSigkillInjector()
	err = inj.Arm(context.Background(), Trigger{
		OpIndex:  1,
		JitterMS: 15,
		InFlight: true,
		Journal:  j,
		Targetfn: func() int { return int(activePID.Load()) },
	}, sb)
	if err != nil {
		t.Fatal(err)
	}
	defer inj.Heal()

	// Trigger the anchor while PID is still 0 (before SyncCycle spawns the subprocess)
	if err := j.Append(journal.Entry{OpIndex: 1, Op: "synccycle"}); err != nil {
		t.Fatal(err)
	}

	// Now spawn the live subprocess (simulating SyncCycle starting after the journal entry)
	cmd := exec.Command("sleep", "10")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	activePID.Store(int64(cmd.Process.Pid))

	start := time.Now()
	waitErr := cmd.Wait()
	elapsed := time.Since(start)
	activePID.Store(0)

	if waitErr == nil {
		t.Fatal("expected in-flight SIGKILL to terminate sleep subprocess with error")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("expected live subprocess killed quickly, took %s", elapsed)
	}
	if err := inj.Heal(); err != nil {
		t.Fatalf("Heal: %v", err)
	}
}
