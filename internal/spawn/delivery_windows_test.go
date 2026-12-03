package spawn

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A task that asked for direct-PR with no change assessment starts strict, so
// its goblin's first message names no-mistakes as its frozen mode, puts it
// over the brief's mode line and Verification section, and gives the checks
// to the pipeline alone, whatever the brief it was started with says.
func TestAStrictStartOfADirectPRRequestNamesItsOneValidationOwner(t *testing.T) {
	for _, test := range []struct{ name, brief string }{
		{"queued row", fleet.QueuedBriefText(fleet.QueuedTask{Row: fleet.BacklogRow{ID: "task-7", Repo: "northwind", Title: "Say why a billing sync fails", Mode: "direct-PR"}}, nil)},
		{"pre-upgrade root brief", "# Brief task-7\n\n## Task\n\n> Fix the report.\n\n## Acceptance criteria\n\nThe report is fixed.\n\n## Constraints\n\nChange only what this root needs.\n\n## Verification\n\nBefore each push run `goblins verify task-7`. Fix that before you push.\n\n## Authentication\n\ncredentials: none\nmcp: none\n\n## Delivery\n\nkind: ship\nmode: direct-PR\nready: true\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			fixture := newQuickFixture(t)
			if err := os.WriteFile(fixture.brief, []byte(test.brief), 0o600); err != nil {
				t.Fatal(err)
			}
			selection := project.SelectDelivery(project.Manifest{}, test.brief, "direct-PR", "")
			fixture.request.Mode, fixture.request.Delivery = selection.Mode, &selection

			// Act
			_, err := fixture.service.Spawn(t.Context(), fixture.request)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			submitted := submittedLines(t, fixture, 1)
			if len(submitted) != 1 {
				t.Fatalf("submitted = %q, want the goblin's first message", submitted)
			}
			instruction := delivered(t, submitted[0])
			for _, want := range []string{"Your delivery mode is no-mistakes", "it supersedes the brief's mode line and Verification section", "Drive `goblins pipeline run task-7 --intent-file <file>`", "Do not start a separate goblins verify"} {
				if !strings.Contains(instruction, want) {
					t.Errorf("first message lacks %q:\n%s", want, instruction)
				}
			}
			if strings.Contains(instruction, "Before each push run") {
				t.Errorf("first message gives the checks a second owner:\n%s", instruction)
			}
		})
	}
}

func TestSpawnPersistsDeliveryBeforeTheWorkerStarts(t *testing.T) {
	// Arrange
	fixture := newQuickFixture(t)
	selection := project.SelectDelivery(project.Manifest{}, "", "no-mistakes", "")
	fixture.request.Delivery = &selection
	isReadBeforeLaunch := false
	fixture.request.BeforeLaunch = func() error {
		meta, err := state.ReadTaskMeta(fixture.stateDir, fixture.request.ID)
		if err != nil {
			return err
		}
		frozen, err := state.ReadTaskDelivery(meta)
		if err != nil {
			return err
		}
		if frozen == nil || meta.DeliveryHash == "" || frozen.Mode != selection.Mode {
			return errors.New("delivery selection was not frozen before launch")
		}
		isReadBeforeLaunch = true
		return nil
	}

	// Act
	result, err := fixture.service.Spawn(t.Context(), fixture.request)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	meta, err := state.ReadTaskMeta(fixture.stateDir, fixture.request.ID)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := state.ReadTaskDelivery(meta)
	if err != nil || !isReadBeforeLaunch || meta.DeliveryHash == "" || frozen == nil || frozen.Mode != "no-mistakes" || result.Meta.DeliveryHash != meta.DeliveryHash {
		t.Fatalf("meta=%+v selection=%+v error=%v", meta, frozen, err)
	}
}

// fittedChecks are the lines that tell a goblin to fit its checks to the type
// of its change (#3259).
var fittedChecks = []string{
	"Fit your checks to your change.",
	"A fix starts from a test that reproduces its bug, seen failing before the fix and passing after it.",
	"A change to a view a person sees runs only the browser tests that show that view, never the whole browser suite",
	"keeps a picture of each such view from before your first edit and after your last, taken by those tests, for your pull request or, when you open none, your report.",
	"A change of documentation alone needs no new test: the checks above are all it runs.",
}

// checkFitsTheTask fails a test whose instruction does not give a ship
// goblin its mode's checks fitted to its change, or gives a scout any check.
func checkFitsTheTask(t *testing.T, instruction, id, kind, mode string) {
	t.Helper()
	isShip := kind == "ship"
	for _, line := range fittedChecks {
		if strings.Contains(instruction, line) != isShip {
			t.Errorf("instruction tells %q = %t, want %t:\n%s", line, !isShip, isShip, instruction)
		}
	}
	if isChecked := strings.Contains(instruction, fleet.BriefVerification(id, mode)); isChecked != isShip {
		t.Errorf("instruction gives the %s mode's checks = %t, want %t:\n%s", mode, isChecked, isShip, instruction)
	}
	if isScoutTold := strings.Contains(instruction, "A scout's report is its deliverable: it changes no code, so it runs no tests."); isScoutTold == isShip {
		t.Errorf("instruction tells a scout's report is its deliverable = %t, want %t:\n%s", isScoutTold, !isShip, instruction)
	}
}

// A goblin's spawn fits its checks to the type of its change. A scout, which
// goblins spawn records as a local-only ship task, is known by its brief's
// kind line and told of no check (#3259).
func TestASpawnFitsAGoblinsChecksToItsTask(t *testing.T) {
	for _, kind := range []string{"ship", "scout"} {
		t.Run(kind, func(t *testing.T) {
			// Arrange
			fixture := newQuickFixture(t)
			brief := strings.Replace(completedSpawnBrief, "kind: ship\nmode: no-mistakes\n", "kind: "+kind+"\nmode: local-only\n", 1)
			writeFile(t, fixture.brief, brief)
			selection := project.SelectDelivery(project.Manifest{}, brief, "local-only", "")
			fixture.request.Mode, fixture.request.Delivery = selection.Mode, &selection

			// Act
			_, err := fixture.service.Spawn(t.Context(), fixture.request)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			checkFitsTheTask(t, delivered(t, submittedLines(t, fixture, 1)[0]), "task-7", kind, selection.Mode)
		})
	}
}

// A goblin of careful work, which goes direct-PR with no gate run, is told to
// commit its change and audit its own diff with its review skill, then run
// its one review and one reread on another provider. No other goblin is: not
// one of work that is not careful, a scout, or careful work that asked for
// the gate (#3269).
func TestASpawnTellsCarefulWorkToRunItsReviewAndItsReread(t *testing.T) {
	for _, test := range []struct {
		name, delivery, mode string
		isTold               bool
	}{
		{name: "careful work", delivery: "kind: ship\ncareful: yes\n", mode: "direct-PR", isTold: true},
		{name: "work that is not careful", delivery: "kind: ship\ncareful: no\n", mode: "direct-PR"},
		{name: "a careful scout", delivery: "kind: scout\ncareful: yes\n", mode: "direct-PR"},
		{name: "careful work that asked for the gate", delivery: "kind: ship\ncareful: yes\n", mode: "no-mistakes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			fixture := newQuickFixture(t)
			fixture.service.DataDir = t.TempDir()
			writeFile(t, filepath.Join(fixture.service.DataDir, routing.FileName), carefulTable)
			brief := strings.Replace(completedSpawnBrief, "kind: ship\nmode: no-mistakes\n", carefulAssessment+test.delivery+"mode: "+test.mode+"\n", 1)
			writeFile(t, fixture.brief, brief)
			selection := project.SelectDelivery(carefulProject, brief, "", "")
			fixture.request.Mode, fixture.request.Delivery = selection.Mode, &selection

			// Act
			_, err := fixture.service.Spawn(t.Context(), fixture.request)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			instruction := delivered(t, submittedLines(t, fixture, 1)[0])
			for _, line := range []string{
				"Your brief marks this task careful. Before its pull request, commit your whole change, audit your diff with your harness's code-review skill and fix what it finds, then run goblins careful task-7 once",
				"then run goblins careful task-7 --reread once, which rereads only what changed since.",
				"when either fails report it with goblins notify --blocked rather than run it again.",
			} {
				if strings.Contains(instruction, line) != test.isTold {
					t.Errorf("instruction tells %q = %t, want %t:\n%s", line, !test.isTold, test.isTold, instruction)
				}
			}
		})
	}
}

// carefulProject is a project that delivers direct-PR with checks, and
// carefulAssessment a change of it that would take a gate run unless it is
// careful work. carefulTable is a routing table that names a careful lane.
var carefulProject = project.Manifest{Delivery: project.DeliveryPolicy{Posture: "direct-PR"}, Verification: project.Verification{Fast: []project.Command{{"go", "test", "./..."}}}}

const (
	carefulAssessment = "surface: internal\nrisk: credentials\nreason: changes how a key is read\n"
	carefulTable      = `{"lanes": {"review": {"harness": "pi", "model": "openrouter/some/model"}}, "default_lane": "review", "careful_lane": "review"}`
)

// Careful work goes direct-PR with no gate run, so it does not start where
// the routing table names no careful lane to run the review that replaces
// that run (#3269).
func TestASpawnRefusesCarefulWorkWhileNoCarefulLaneIsNamed(t *testing.T) {
	// Arrange
	fixture := newQuickFixture(t)
	fixture.service.DataDir = t.TempDir()
	writeFile(t, filepath.Join(fixture.service.DataDir, routing.FileName), `{"lanes": {"review": {"harness": "pi", "model": "openrouter/some/model"}}, "default_lane": "review"}`)
	brief := strings.Replace(completedSpawnBrief, "kind: ship\nmode: no-mistakes\n", carefulAssessment+"kind: ship\ncareful: yes\nmode: direct-PR\n", 1)
	writeFile(t, fixture.brief, brief)
	selection := project.SelectDelivery(carefulProject, brief, "", "")
	fixture.request.Mode, fixture.request.Delivery = selection.Mode, &selection

	// Act
	_, err := fixture.service.Spawn(t.Context(), fixture.request)

	// Assert
	if selection.Mode != "direct-PR" || err == nil || !strings.Contains(err.Error(), "task-7 is careful work, whose review on another provider replaces the gate run, but") || !strings.Contains(err.Error(), "names no careful_lane to run it") {
		t.Fatalf("mode %s, Spawn error = %v; want careful direct-PR work refused", selection.Mode, err)
	}
	if _, err := state.ReadTaskMeta(fixture.stateDir, "task-7"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("task record read error = %v, want none written", err)
	}
}
