package report

import (
	"strings"
	"testing"

	"github.com/Vishv07/syncfault/internal/journal"
)

func TestRenderInspectTextAndGitHubIssue(t *testing.T) {
	run := journal.StoredRun{
		RunID:         "refbad-rename_storm_sigkill-seed-1",
		Adapter:       "refbad",
		TargetVersion: "refbad-1.0.0-sabotaged",
		ScenarioName:  "rename_storm_sigkill",
		ScenarioYAML:  "name: rename_storm_sigkill\nworkload:\n  recipe: rename_storm\n",
		Recipe:        "rename_storm",
		FaultType:     "sigkill",
		Seed:          1,
		Verdict:       "DATA_LOSS",
		Reason:        "required file final_001.docx is missing from all replicas and trash",
		DurationMS:    412,
		Entries: []journal.Entry{
			{OpIndex: 1, Side: "A", Op: "create", Path: "draft_001.docx", ContentHashAfter: "abcdef1234567890", Bytes: 512},
			{OpIndex: 2, Side: "A", Op: "rename", Path: "draft_001.docx", TargetPath: "final_001.docx", ContentHashAfter: "abcdef1234567890"},
			{OpIndex: 2, Op: "fault_fire", FaultFired: "sigkill", InFlightAtFault: true},
		},
	}

	txt := RenderInspectText(run)
	if !strings.Contains(txt, "DATA_LOSS") || !strings.Contains(txt, "[FAULT] sigkill") {
		t.Fatalf("unexpected inspect text:\n%s", txt)
	}

	issue := RenderGitHubIssue(run)
	for _, want := range []string{
		"### SyncFault Finding: `DATA_LOSS`",
		"syncfault replay --run-id refbad-rename_storm_sigkill-seed-1 --replays 10",
		"syncfault shrink --run-id refbad-rename_storm_sigkill-seed-1",
		"```yaml",
	} {
		if !strings.Contains(issue, want) {
			t.Fatalf("expected %q in GitHub issue output:\n%s", want, issue)
		}
	}
}
