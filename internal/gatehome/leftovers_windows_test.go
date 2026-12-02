package gatehome

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// earlierCopy lays out what the moves of 2026-11-24 and 2026-11-26 left on
// the Overlord's Dev Drive: a home moved by hand whose repos lead into the Dev
// Drive through a junction, beside the stale copy a move ended outright left,
// its marker with it, and a folder an earlier move set aside.
func earlierCopy(t *testing.T) (s scratch, kept, copied, aside string) {
	t.Helper()
	s = newScratch(t)
	mustMkdir(t, s.target)
	kept = filepath.Join(s.target, "repos")
	if err := os.Rename(filepath.Join(s.old, "repos"), kept); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(s.old, "repos"), kept)
	writeFile(t, filepath.Join(s.target, moveMarker), "")
	copied = filepath.Join(s.target, "worktrees", "a1", "r1", "file.txt")
	writeFile(t, copied, "a stale copy of a run's file\n")
	writeFile(t, filepath.Join(s.target, "state.sqlite"), "a stale copy")
	aside = filepath.Join(s.devDrive, DevDriveFolder+".left-20261124T144733Z")
	writeFile(t, filepath.Join(aside, "eval", "registry.db"), "set aside\n")
	return s, kept, copied, aside
}

func TestSweepLeftoversRemovesAnEarlierMovesCopyAndKeepsWhatTheHomeLinksTo(t *testing.T) {
	// Arrange
	s, kept, copied, aside := earlierCopy(t)
	var measured []string

	// Act
	swept, isMoving, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(path string) int64 {
		measured = append(measured, path)
		return 1
	})

	// Assert
	if err != nil || isMoving {
		t.Fatalf("err = %v, isMoving = %v", err, isMoving)
	}
	for _, gone := range []string{copied, filepath.Join(s.target, "state.sqlite"), filepath.Join(s.target, moveMarker), aside} {
		if _, err := os.Lstat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s stayed: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(kept, "a1.git", "HEAD")); err != nil {
		t.Errorf("the repositories the home links to lost a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.old, "repos", "a1.git", "HEAD")); err != nil {
		t.Errorf("the home no longer reaches its repositories: %v", err)
	}
	assertFile(t, filepath.Join(s.old, "worktrees", "a1", "r1", "file.txt"), "a run's file\n")
	if last := measured[len(measured)-1]; !sameFolder(last, filepath.Join(s.target, moveMarker)) {
		t.Errorf("the last place swept was %s, want the marker, so a cut-short sweep leaves a copy the next one knows", last)
	}
	if len(swept) != len(measured) {
		t.Errorf("swept %d places but measured %d", len(swept), len(measured))
	}
	for _, item := range swept {
		if item.Err != nil {
			t.Errorf("%s: %v", item.Path, item.Err)
		}
	}
}

func TestSweepLeftoversRemovesALinkInTheCopyAsALinkAlone(t *testing.T) {
	// Arrange
	s, _, _, _ := earlierCopy(t)
	held := filepath.Join(s.old, "worktrees", "a1", "r1")
	junction(t, filepath.Join(s.target, "worktrees", "a1", "linked"), held)

	// Act
	_, _, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(string) int64 { return 0 })

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(held, "file.txt"), "a run's file\n")
}

func TestSweepLeftoversKeepsACopyNoMoveMarked(t *testing.T) {
	// Arrange: a copy a move by hand made has no marker, so nothing says it
	// is a copy of the home.
	s, _, copied, aside := earlierCopy(t)
	if err := os.Remove(filepath.Join(s.target, moveMarker)); err != nil {
		t.Fatal(err)
	}

	// Act
	_, _, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(string) int64 { return 0 })

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, copied, "a stale copy of a run's file\n")
	if _, err := os.Lstat(aside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder a move set aside stayed: %v", err)
	}
}

// A move ended outright after it set the user's NM_HOME to the Dev Drive and
// started the daemon there leaves its marker beside the live home, while a
// process started before the move still finds the old home (#3025).
func TestSweepLeftoversKeepsAMarkedCopyThatMayBeTheLiveHome(t *testing.T) {
	cases := []struct {
		name string
		live func(t *testing.T, s scratch)
	}{
		{name: "the user's NM_HOME names it", live: func(t *testing.T, s scratch) {
			if err := s.env.Set(Variable, s.target); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a daemon wrote its pid there", live: func(t *testing.T, s scratch) {
			writeFile(t, filepath.Join(s.target, "daemon.pid"), "the new daemon's\n")
		}},
		{name: "a daemon holds its lock there", live: func(t *testing.T, s scratch) {
			writeFile(t, filepath.Join(s.target, "daemon.lock"), "")
		}},
		{name: "a daemon listens there", live: func(t *testing.T, s scratch) {
			writeFile(t, filepath.Join(s.target, "socket"), "")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, copied, _ := earlierCopy(t)
			tc.live(t, s)

			// Act
			_, _, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(string) int64 { return 0 })

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			for _, kept := range []string{copied, filepath.Join(s.target, "state.sqlite"), filepath.Join(s.target, moveMarker)} {
				if _, err := os.Stat(kept); err != nil {
					t.Errorf("%s of the home that may be live was removed: %v", kept, err)
				}
			}
		})
	}
}

func TestSweepLeftoversRemovesNothingWhileAMoveRuns(t *testing.T) {
	// Arrange
	s, _, copied, aside := earlierCopy(t)
	unlock, isTaken, err := lockFile(s.lock)
	if err != nil || !isTaken {
		t.Fatalf("the move's lock could not be taken: %v", err)
	}
	defer unlock()

	// Act
	swept, isMoving, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(string) int64 { return 0 })

	// Assert
	if err != nil || !isMoving || len(swept) != 0 {
		t.Fatalf("swept %v, isMoving = %v, err = %v; want nothing swept while a move runs", swept, isMoving, err)
	}
	for _, kept := range []string{copied, aside} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed while a move ran: %v", kept, err)
		}
	}
}

func TestSweepLeftoversLeavesAHomeOnTheDevDrive(t *testing.T) {
	cases := []struct {
		name string
		home func(s scratch) string
	}{
		{name: "the home is the Dev Drive's", home: func(s scratch) string { return s.target }},
		{name: "the home is a junction to it", home: func(s scratch) string {
			link := filepath.Join(filepath.Dir(s.old), "linked-home")
			junction(t, link, s.target)
			return link
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, _, copied, _ := earlierCopy(t)

			// Act
			swept, _, err := SweepLeftovers(tc.home(s), s.devDrive, s.lock, func(string) int64 { return 0 })

			// Assert
			if err != nil || len(swept) != 0 {
				t.Fatalf("swept %v, err = %v; want nothing", swept, err)
			}
			assertFile(t, copied, "a stale copy of a run's file\n")
		})
	}
}

// A move that fails after it set an earlier move's copy aside removes that
// copy rather than putting it back, which kept a second copy of the gate's
// home on the Dev Drive through every failed move (#3025).
func TestAFailedMoveRemovesTheCopyAnEarlierMoveLeft(t *testing.T) {
	// Arrange
	s, kept, copied, _ := earlierCopy(t)
	if err := os.RemoveAll(filepath.Join(s.devDrive, DevDriveFolder+".left-20261124T144733Z")); err != nil {
		t.Fatal(err)
	}
	s.daemon.failStart = s.target

	// Act
	_, _, err := s.mover().Move(context.Background(), s.old, s.devDrive)

	// Assert
	if err == nil {
		t.Fatal("the move succeeded")
	}
	if _, err := os.Lstat(copied); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the earlier move's copy was put back: %v", err)
	}
	entries, err := os.ReadDir(s.target)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if err != nil || !slices.Equal(names, []string{"repos"}) {
		t.Errorf("the gate's folder on the Dev Drive holds %v (%v), want only the repositories the home links to", names, err)
	}
	if devDrive, _ := os.ReadDir(s.devDrive); len(devDrive) != 1 {
		t.Errorf("the Dev Drive folder holds %v, want the gate's folder alone", devDrive)
	}
	if _, err := os.Stat(filepath.Join(kept, "a1.git", "HEAD")); err != nil {
		t.Errorf("the repositories the home links to lost a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.old, "state.sqlite")); err != nil {
		t.Errorf("the old home lost its database: %v", err)
	}
}

// A move that sets an earlier move's copy aside only in part, because a
// folder of it is held open, leaves its marker beside what stayed, so the
// janitor still removes that copy.
func TestAMoveThatSetsAnEarlierCopyAsideInPartLeavesItsMarker(t *testing.T) {
	// Arrange
	s, _, copied, _ := earlierCopy(t)
	held, err := os.Open(copied)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	_, _, moveErr := s.mover().Move(context.Background(), s.old, s.devDrive)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	swept, isMoving, err := SweepLeftovers(s.old, s.devDrive, s.lock, func(string) int64 { return 1 })

	// Assert
	if moveErr == nil {
		t.Fatal("the move succeeded while a folder of the earlier copy was held open")
	}
	if err != nil || isMoving {
		t.Fatalf("err = %v, isMoving = %v", err, isMoving)
	}
	for _, gone := range []string{copied, filepath.Join(s.target, moveMarker)} {
		if _, err := os.Lstat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s stayed after the sweep (%v); swept %v", gone, err, swept)
		}
	}
	if _, err := os.Stat(filepath.Join(s.old, "state.sqlite")); err != nil {
		t.Errorf("the old home lost its database: %v", err)
	}
}
