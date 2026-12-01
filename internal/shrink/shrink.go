// Package shrink minimizes a failing SyncFault workload into a small, deterministic
// counterexample sequence using delta debugging (ddmin).
package shrink

import (
	"context"
	"fmt"
	"strings"

	"github.com/Vishv07/syncfault/internal/adapter"
	"github.com/Vishv07/syncfault/internal/runner"
	"github.com/Vishv07/syncfault/internal/scenario"
)

// Config configures a counterexample shrinking run.
type Config struct {
	AdapterName   string
	TargetFactory func() adapter.Target
	Scenario      *scenario.Scenario
	Seed          uint64
	TargetVerdict runner.Verdict
	MaxIterations int
}

// Result describes the outcome of shrinking a failing run.
type Result struct {
	Adapter       string               `json:"adapter"`
	ScenarioName  string               `json:"scenario"`
	Seed          uint64               `json:"seed"`
	Verdict       string               `json:"verdict"`
	Reason        string               `json:"reason"`
	OriginalCount int                  `json:"original_ops"`
	MinimalCount  int                  `json:"minimal_ops"`
	FaultOpIndex  int                  `json:"fault_op_index"`
	Iterations    int                  `json:"iterations"`
	Shrunk        bool                 `json:"shrunk"`
	MinimalOps    []scenario.PlannedOp `json:"ops"`
}

// Shrink expands the scenario workload for cfg.Seed, verifies the failing verdict,
// and applies delta debugging to find the smallest operation subsequence that still
// reproduces the exact same verdict.
func Shrink(ctx context.Context, cfg Config) (*Result, error) {
	if cfg.Scenario == nil {
		return nil, fmt.Errorf("shrink requires a non-nil scenario")
	}
	if cfg.MaxIterations <= 0 {
		cfg.MaxIterations = 60
	}

	fullOps, err := scenario.ExpandWorkload(cfg.Scenario.Workload, cfg.Seed)
	if err != nil {
		return nil, fmt.Errorf("expand workload: %w", err)
	}
	if len(fullOps) == 0 {
		return nil, fmt.Errorf("expanded workload is empty")
	}

	baseRes, err := evalCandidate(ctx, cfg, fullOps, cfg.Scenario.Fault.At.OpIndex, 0)
	if err != nil {
		return nil, fmt.Errorf("baseline execution: %w", err)
	}

	targetVerdict := cfg.TargetVerdict
	if targetVerdict == "" {
		targetVerdict = baseRes.Verdict
	}

	out := &Result{
		Adapter:       cfg.AdapterName,
		ScenarioName:  cfg.Scenario.Name,
		Seed:          cfg.Seed,
		Verdict:       string(baseRes.Verdict),
		Reason:        baseRes.Reason,
		OriginalCount: len(fullOps),
		MinimalCount:  len(fullOps),
		FaultOpIndex:  cfg.Scenario.Fault.At.OpIndex,
		Iterations:    1,
		MinimalOps:    cloneAndReindex(fullOps),
	}

	if baseRes.Verdict == runner.VerdictClean || baseRes.Verdict != targetVerdict {
		return out, nil
	}

	current := cloneOps(fullOps)
	currentFaultOp := cfg.Scenario.Fault.At.OpIndex
	lastReason := baseRes.Reason
	iters := 1

	tryCandidate := func(cand []scenario.PlannedOp) bool {
		if len(cand) == 0 || iters >= cfg.MaxIterations {
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		reindexed := cloneAndReindex(cand)
		faultAt := mapFaultIndex(cand, currentFaultOp, len(reindexed))
		iters++
		res, err := evalCandidate(ctx, cfg, reindexed, faultAt, iters)
		if err != nil {
			return false
		}
		if res.Verdict == targetVerdict {
			current = reindexed
			currentFaultOp = faultAt
			lastReason = res.Reason
			return true
		}
		return false
	}

	n := 2
	for len(current) >= 2 && iters < cfg.MaxIterations {
		if n > len(current) {
			n = len(current)
		}
		reduced := false
		chunkSize := (len(current) + n - 1) / n

		// Phase 1: Try keeping a single chunk (fast binary reduction)
		for i := 0; i < len(current) && iters < cfg.MaxIterations; i += chunkSize {
			end := i + chunkSize
			if end > len(current) {
				end = len(current)
			}
			subset := current[i:end]
			if len(subset) < len(current) && tryCandidate(subset) {
				n = 2
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		// Phase 2: Try removing one chunk (complement)
		for i := 0; i < len(current) && iters < cfg.MaxIterations; i += chunkSize {
			end := i + chunkSize
			if end > len(current) {
				end = len(current)
			}
			comp := make([]scenario.PlannedOp, 0, len(current)-(end-i))
			comp = append(comp, current[:i]...)
			comp = append(comp, current[end:]...)
			if len(comp) > 0 && len(comp) < len(current) && tryCandidate(comp) {
				if n > 2 {
					n--
				}
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		if n >= len(current) {
			break
		}
		n *= 2
		if n > len(current) {
			n = len(current)
		}
	}

	out.MinimalOps = current
	out.MinimalCount = len(current)
	out.FaultOpIndex = currentFaultOp
	out.Reason = lastReason
	out.Iterations = iters
	out.Shrunk = len(current) < len(fullOps)
	return out, nil
}

// FormatReport renders a concise human-readable counterexample summary.
func (r *Result) FormatReport() string {
	var b strings.Builder
	fmt.Fprintf(&b, "SyncFault Counterexample Shrinker\n")
	fmt.Fprintf(&b, "=================================\n")
	fmt.Fprintf(&b, "adapter:        %s\n", r.Adapter)
	fmt.Fprintf(&b, "scenario:       %s (seed=%d)\n", r.ScenarioName, r.Seed)
	fmt.Fprintf(&b, "verdict:        %s (%s)\n", r.Verdict, r.Reason)
	fmt.Fprintf(&b, "operations:     %d -> %d (iterations=%d)\n", r.OriginalCount, r.MinimalCount, r.Iterations)
	if r.FaultOpIndex > 0 {
		fmt.Fprintf(&b, "fault_op_index: %d\n", r.FaultOpIndex)
	}
	fmt.Fprintf(&b, "\nMinimal operation sequence:\n")
	for _, op := range r.MinimalOps {
		switch op.Kind {
		case scenario.OpRename:
			fmt.Fprintf(&b, "  %2d. [%s] %-9s %s -> %s\n", op.OpIndex, op.Side, op.Kind, op.Path, op.TargetPath)
		case scenario.OpSyncCycle:
			fmt.Fprintf(&b, "  %2d. [%s] %s\n", op.OpIndex, op.Side, op.Kind)
		default:
			fmt.Fprintf(&b, "  %2d. [%s] %-9s %s (%dB)\n", op.OpIndex, op.Side, op.Kind, op.Path, op.Size)
		}
	}
	return b.String()
}

func evalCandidate(ctx context.Context, cfg Config, ops []scenario.PlannedOp, faultOpIndex int, iter int) (*runner.RunResult, error) {
	scCopy := *cfg.Scenario
	scCopy.Fault.At.OpIndex = faultOpIndex

	rc := runner.RunConfig{
		RunID:       fmt.Sprintf("shrink-%s-%s-%d-i%d", cfg.AdapterName, cfg.Scenario.Name, cfg.Seed, iter),
		AdapterName: cfg.AdapterName,
		Scenario:    &scCopy,
		Seed:        cfg.Seed,
		PlannedOps:  ops,
	}
	if cfg.TargetFactory != nil {
		rc.Target = cfg.TargetFactory()
	}
	return runner.ExecuteSingle(ctx, rc)
}

func mapFaultIndex(cand []scenario.PlannedOp, oldFaultOp int, newLen int) int {
	if oldFaultOp <= 0 {
		return 0
	}
	for i, op := range cand {
		if op.OpIndex >= oldFaultOp {
			return i + 1
		}
	}
	return newLen
}

func cloneOps(in []scenario.PlannedOp) []scenario.PlannedOp {
	out := make([]scenario.PlannedOp, len(in))
	copy(out, in)
	return out
}

func cloneAndReindex(in []scenario.PlannedOp) []scenario.PlannedOp {
	out := make([]scenario.PlannedOp, len(in))
	for i, op := range in {
		op.OpIndex = i + 1
		out[i] = op
	}
	return out
}
