package scenario

import "testing"

func TestPartitionRejoinRecipeUsesThreeSides(t *testing.T) {
	spec := WorkloadSpec{
		Recipe:   "partition_rejoin",
		Files:    4,
		FileSize: SizeRange{MinBytes: 256, MaxBytes: 1024},
		Sides:    []string{"A", "B", "C"},
	}

	ops, err := ExpandWorkload(spec, 17)
	if err != nil {
		t.Fatalf("ExpandWorkload: %v", err)
	}
	sawA, sawC := false, false
	for _, op := range ops {
		if op.Side == "A" {
			sawA = true
		}
		if op.Side == "C" {
			sawC = true
		}
	}
	if !sawA || !sawC {
		t.Fatalf("expected operations on sides A and C, got sawA=%v sawC=%v", sawA, sawC)
	}
}
