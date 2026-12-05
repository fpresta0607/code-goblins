package supervisor

import "testing"

func TestSnapshotNamesTheVersionTheBoardRunsForWhatsNew(t *testing.T) {
	// Arrange
	handler, _ := orderBoard(t)
	handler.Service.Options.Version = "v0.5.23"

	// Act
	snapshot, err := handler.Service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Version != "v0.5.23" {
		t.Fatalf("the snapshot names version %q, want v0.5.23, the release whose What's New the board owes", snapshot.Version)
	}
}
