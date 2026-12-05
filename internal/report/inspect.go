package report

import (
	"fmt"
	"strings"

	"github.com/Vishv07/syncfault/internal/journal"
)

// RenderInspectText formats a single stored run for terminal inspection.
func RenderInspectText(r journal.StoredRun) string {
	var b strings.Builder
	fmt.Fprintf(&b, "SyncFault Run Inspection\n")
	fmt.Fprintf(&b, "========================\n")
	fmt.Fprintf(&b, "run_id:         %s\n", r.RunID)
	fmt.Fprintf(&b, "adapter:        %s (%s)\n", r.Adapter, r.TargetVersion)
	fmt.Fprintf(&b, "scenario:       %s (recipe=%s, fault=%s, seed=%d)\n", r.ScenarioName, r.Recipe, r.FaultType, r.Seed)
	fmt.Fprintf(&b, "verdict:        %s\n", r.Verdict)
	fmt.Fprintf(&b, "reason:         %s\n", r.Reason)
	if len(r.Flags) > 0 {
		fmt.Fprintf(&b, "flags:          %s\n", strings.Join(r.Flags, ", "))
	}
	fmt.Fprintf(&b, "duration_ms:    %d\n", r.DurationMS)
	fmt.Fprintf(&b, "flaky:          %v\n", r.Flaky)
	fmt.Fprintf(&b, "\nOperation Timeline (%d entries):\n", len(r.Entries))
	for _, e := range r.Entries {
		fmt.Fprintf(&b, "  %s\n", formatTimelineEntry(e))
	}
	return b.String()
}

// RenderGitHubIssue formats a stored run as a copy-pasteable Markdown issue bundle
// with exact replay and shrink reproducer commands.
func RenderGitHubIssue(r journal.StoredRun) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### SyncFault Finding: `%s` on `%s` (`%s`, seed `%d`)\n\n", r.Verdict, r.Adapter, r.ScenarioName, r.Seed)
	fmt.Fprintf(&b, "| Field | Value |\n")
	fmt.Fprintf(&b, "|---|---|\n")
	fmt.Fprintf(&b, "| Verdict | `%s` |\n", r.Verdict)
	fmt.Fprintf(&b, "| Adapter | `%s` (`%s`) |\n", r.Adapter, r.TargetVersion)
	fmt.Fprintf(&b, "| Scenario | `%s` (`recipe=%s`, `fault=%s`) |\n", r.ScenarioName, r.Recipe, r.FaultType)
	fmt.Fprintf(&b, "| Seed | `%d` |\n", r.Seed)
	fmt.Fprintf(&b, "| Run ID | `%s` |\n", r.RunID)
	fmt.Fprintf(&b, "| Reason | %s |\n\n", r.Reason)

	fmt.Fprintf(&b, "#### Reproducer Commands\n\n")
	fmt.Fprintf(&b, "```bash\n")
	fmt.Fprintf(&b, "# Replay 10 times to verify determinism\n")
	fmt.Fprintf(&b, "syncfault replay --run-id %s --replays 10\n\n", r.RunID)
	fmt.Fprintf(&b, "# Shrink workload to minimal failing sequence\n")
	fmt.Fprintf(&b, "syncfault shrink --run-id %s\n", r.RunID)
	fmt.Fprintf(&b, "```\n\n")

	fmt.Fprintf(&b, "#### Operation Timeline (%d entries)\n\n", len(r.Entries))
	fmt.Fprintf(&b, "```text\n")
	for _, e := range r.Entries {
		fmt.Fprintf(&b, "%s\n", formatTimelineEntry(e))
	}
	fmt.Fprintf(&b, "```\n")

	if strings.TrimSpace(r.ScenarioYAML) != "" {
		fmt.Fprintf(&b, "\n#### Scenario YAML\n\n")
		fmt.Fprintf(&b, "```yaml\n%s\n```\n", strings.TrimSpace(r.ScenarioYAML))
	}
	return b.String()
}

func formatTimelineEntry(e journal.Entry) string {
	if e.Op == "fault_fire" || e.FaultFired != "" {
		return fmt.Sprintf("op=%02d [FAULT] %s (path=%s in_flight=%v)", e.OpIndex, e.FaultFired, e.Path, e.InFlightAtFault)
	}
	side := e.Side
	if side == "" {
		side = "A"
	}
	switch e.Op {
	case "rename":
		return fmt.Sprintf("op=%02d [%s] rename %s -> %s (hash=%s)", e.OpIndex, side, e.Path, e.TargetPath, trimHash(e.ContentHashAfter))
	case "synccycle":
		return fmt.Sprintf("op=%02d [%s] synccycle", e.OpIndex, side)
	case "delete":
		return fmt.Sprintf("op=%02d [%s] delete %s (prev=%s)", e.OpIndex, side, e.Path, trimHash(e.ContentHashBefore))
	default:
		return fmt.Sprintf("op=%02d [%s] %s %s (%dB hash=%s)", e.OpIndex, side, e.Op, e.Path, e.Bytes, trimHash(e.ContentHashAfter))
	}
}

func trimHash(h string) string {
	if len(h) > 10 {
		return h[:10]
	}
	if h == "" {
		return "-"
	}
	return h
}
