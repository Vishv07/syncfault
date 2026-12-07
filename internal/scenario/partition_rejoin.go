package scenario

import (
	"fmt"
	"path/filepath"
)

func init() {
	RegisterRecipe("partition_rejoin", expandPartitionRejoin)
}

// expandPartitionRejoin models a 3-replica topology (A, B, C) where A and B sync
// while C is offline, C creates and mutates stale files independently, and C rejoins
// under a fault trigger.
func expandPartitionRejoin(spec WorkloadSpec, stream *Stream) ([]PlannedOp, error) {
	fileCount := spec.Files
	if fileCount <= 0 {
		fileCount = 6
	}

	var ops []PlannedOp
	var paths []string

	// Phase 1: Seed shared files on Side A and sync to B
	for i := 0; i < fileCount; i++ {
		rel := filepath.ToSlash(fmt.Sprintf("mesh/note_%03d.txt", i+1))
		size := stream.Int64Range(spec.FileSize.MinBytes, spec.FileSize.MaxBytes)
		ops = append(ops, PlannedOp{
			Side: "A",
			Kind: OpCreate,
			Path: rel,
			Size: size,
		})
		paths = append(paths, rel)
	}
	ops = append(ops, PlannedOp{Side: "A", Kind: OpSyncCycle})

	// Phase 2: While C is offline, A edits half the files and B edits one; sync A <-> B
	for i := 0; i < len(paths)/2; i++ {
		ops = append(ops, PlannedOp{
			Side: "A",
			Kind: OpEdit,
			Path: paths[i],
			Size: stream.Int64Range(spec.FileSize.MinBytes, spec.FileSize.MaxBytes),
		})
	}
	ops = append(ops, PlannedOp{Side: "A", Kind: OpSyncCycle})

	// Phase 3: Offline node C mutates overlapping files and adds an offline file, then rejoins
	for i := 0; i < min(2, len(paths)); i++ {
		ops = append(ops, PlannedOp{
			Side: "C",
			Kind: OpEdit,
			Path: paths[i],
			Size: stream.Int64Range(spec.FileSize.MinBytes, spec.FileSize.MaxBytes) + 19,
		})
	}
	ops = append(ops,
		PlannedOp{
			Side: "C",
			Kind: OpCreate,
			Path: "mesh/offline_node_c.txt",
			Size: stream.Int64Range(spec.FileSize.MinBytes, spec.FileSize.MaxBytes),
		},
		PlannedOp{Side: "C", Kind: OpSyncCycle},
	)

	return ops, nil
}
