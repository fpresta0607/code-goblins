package gatehome

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two spellings of a folder are one folder exactly where the file system
// opens it by both, as Windows does, and two folders where it keeps case
// apart.
func TestSameFolderComparesByTheFileSystemsCase(t *testing.T) {
	// Arrange
	parent := t.TempDir()
	lower := filepath.Join(parent, "target")
	if err := os.Mkdir(lower, 0o755); err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(parent, "TARGET")
	_, statErr := os.Stat(upper)
	cases := []struct {
		name     string
		other    string
		wantSame bool
	}{
		{name: "the same spelling", other: lower, wantSame: true},
		{name: "the same spelling uncleaned", other: lower + string(filepath.Separator) + ".", wantSame: true},
		{name: "another case", other: upper, wantSame: statErr == nil},
		{name: "another folder", other: filepath.Join(parent, "other"), wantSame: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			isSame := sameFolder(lower, tc.other)

			// Assert
			if isSame != tc.wantSame {
				t.Fatalf("sameFolder(%s, %s) = %t, want %t", lower, tc.other, isSame, tc.wantSame)
			}
		})
	}
}

// slowWalk is a step's context whose every look at whether it ended takes
// pause, so a walk that looks once at each place it visits takes as long as
// the walk of a big home does.
type slowWalk struct {
	context.Context
	pause time.Duration
}

func (s slowWalk) Err() error {
	time.Sleep(s.pause)
	return s.Context.Err()
}

// A walk of the move that changes nothing, the prune of a copy the home
// still holds whole or the links walk of a folder with no link, tells its
// step each place it visits, so a walk that outlasts the stall completes.
func TestAWalkThatChangesNothingRunsPastTheStallAndItsStepCompletes(t *testing.T) {
	const stall = time.Second
	const files = 8
	cases := []struct {
		name string
		walk func(ctx context.Context, old, target string, report func(path string)) error
	}{
		{name: "prune", walk: func(ctx context.Context, old, target string, report func(path string)) error {
			plan := &copyPlan{old: old, target: target}
			return plan.prune(ctx, report)
		}},
		{name: "links", walk: func(ctx context.Context, _, target string, report func(path string)) error {
			return walkLinks(ctx, target, report, func(path, _ string) error { return fmt.Errorf("%s is no link", path) })
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			old, target := t.TempDir(), t.TempDir()
			for _, root := range []string{old, target} {
				for index := range files {
					if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("run-%d.log", index)), []byte("a run's line\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			mover := Mover{Stall: stall}

			// Act: each place costs 300ms, so the walk takes 2.4s, past the stall.
			err := mover.step(context.Background(), test.name, time.Hour, func(ctx context.Context, report func(path string)) error {
				return test.walk(slowWalk{Context: ctx, pause: 300 * time.Millisecond}, old, target, report)
			})

			// Assert
			if err != nil {
				t.Fatalf("the %s step: %v, want it completed", test.name, err)
			}
			entries, err := os.ReadDir(target)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != files {
				t.Errorf("%s holds %d entries after the walk, want all %d kept", target, len(entries), files)
			}
		})
	}
}
