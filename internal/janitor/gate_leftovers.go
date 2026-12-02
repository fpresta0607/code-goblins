package janitor

import (
	"path/filepath"

	"github.com/fpresta0607/code-goblins/internal/gatehome"
)

// removeGateMoveLeftovers removes the copies of the gate's home that earlier
// moves of it left on the Dev Drive and no gate home uses
// (gatehome.SweepLeftovers): a move ended outright or undone left a whole
// second copy there, which every later failed move kept (#3025). Nothing goes
// while a move runs, and a place that cannot be removed is kept and named.
func (cfg Config) removeGateMoveLeftovers(record *Record) {
	if cfg.GateRoot == "" || cfg.Home.DevDrive == "" {
		return
	}
	swept, isMoving, err := gatehome.SweepLeftovers(cfg.GateRoot, cfg.Home.DevDrive, filepath.Join(cfg.Home.State, gatehome.MoveLock), Size)
	if err != nil {
		record.Notes = append(record.Notes, "what earlier moves of the gate's home left on the Dev Drive could not be read, so none of it was removed: "+err.Error())
		return
	}
	if isMoving {
		record.Notes = append(record.Notes, "a move of the gate's home runs, so what earlier moves of it left on the Dev Drive waits for the next sweep")
		return
	}
	for _, item := range swept {
		if item.Err != nil {
			record.Kept = append(record.Kept, Item{Kind: "gate-move", Path: item.Path, Detail: "a copy an earlier move of the gate's home left on the Dev Drive that could not all be removed: " + item.Err.Error()})
			continue
		}
		record.Removed = append(record.Removed, Item{Kind: "gate-move", Path: item.Path, Bytes: item.Bytes, Detail: "a copy of the gate's home an earlier move of it left on the Dev Drive, which no gate home uses"})
	}
}
