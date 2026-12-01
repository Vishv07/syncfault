package shrink

import (
	"context"
	"strings"
	"testing"

	_ "github.com/Vishv07/syncfault/internal/adapter/refbad"
	_ "github.com/Vishv07/syncfault/internal/adapter/refgood"
	"github.com/Vishv07/syncfault/internal/runner"
	"github.com/Vishv07/syncfault/internal/scenario"
)

func TestShrinkReducesFailingRenameStormOnRefBad(t *testing.T) {
	sc := &scenario.Scenario{
		Name: "shrink_rename_sigkill",
		Workload: scenario.WorkloadSpec{
			Recipe:   "rename_storm",
			Depth:    3,
			Files:    8,
			FileSize: scenario.SizeRange{MinBytes: 256, MaxBytes: 1024},
			Sides:    []string{"A"},
		},
		Fault: scenario.FaultSpec{
			Type: "sigkill",
			At:   scenario.FaultTrigger{OpIndex: 10},
		},
		Runs: scenario.RunsSpec{Seeds: []uint64{1}, TimeoutS: 30},
	}

	res, err := Shrink(context.Background(), Config{
		AdapterName:   "refbad",
		Scenario:      sc,
		Seed:          1,
		MaxIterations: 40,
	})
	if err != nil {
		t.Fatalf("Shrink failed: %v", err)
	}
	if res.Verdict != string(runner.VerdictDataLoss) {
		t.Fatalf("expected DATA_LOSS verdict, got %s (%s)", res.Verdict, res.Reason)
	}
	if !res.Shrunk {
		t.Fatalf("expected workload to shrink below %d ops, got %d", res.OriginalCount, res.MinimalCount)
	}
	if res.MinimalCount >= res.OriginalCount/2 {
		t.Fatalf("expected substantial reduction from %d ops, got %d", res.OriginalCount, res.MinimalCount)
	}
	report := res.FormatReport()
	if !strings.Contains(report, "DATA_LOSS") || !strings.Contains(report, "Minimal operation sequence") {
		t.Fatalf("unexpected report output:\n%s", report)
	}
}

func TestShrinkLeavesCleanRunUntouched(t *testing.T) {
	sc := &scenario.Scenario{
		Name: "shrink_clean_basic",
		Workload: scenario.WorkloadSpec{
			Recipe:   "basic_crud",
			Depth:    2,
			Files:    4,
			FileSize: scenario.SizeRange{MinBytes: 256, MaxBytes: 512},
			Sides:    []string{"A"},
		},
		Fault: scenario.FaultSpec{Type: "none"},
		Runs:  scenario.RunsSpec{Seeds: []uint64{1}, TimeoutS: 30},
	}

	res, err := Shrink(context.Background(), Config{
		AdapterName: "refgood",
		Scenario:    sc,
		Seed:        1,
	})
	if err != nil {
		t.Fatalf("Shrink failed: %v", err)
	}
	if res.Verdict != string(runner.VerdictClean) {
		t.Fatalf("expected CLEAN verdict, got %s", res.Verdict)
	}
	if res.Shrunk {
		t.Fatal("clean run must not be marked as shrunk")
	}
}
