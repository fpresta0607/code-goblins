package userunit

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// commands stands in for systemctl and loginctl: it records each command it
// runs and answers it from answers, by its words, or with success.
type commands struct {
	ran     []string
	answers map[string]execx.Result
}

func (c *commands) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	words := strings.Join(append([]string{request.Name}, request.Args...), " ")
	c.ran = append(c.ran, words)
	return c.answers[words], nil
}

func testUnit(t *testing.T, runner *commands) Unit {
	t.Helper()
	return Unit{
		ConfigHome: t.TempDir(),
		Program:    "/home/goblin/.local/share/code-goblins/bin/goblins",
		Home:       "/home/goblin/.local/share/code-goblins",
		Path:       "/home/goblin/.local/bin:/usr/bin",
		State:      t.TempDir(),
		Commands:   runner,
	}
}

// written reports whether the unit's file holds what Text writes.
func written(t *testing.T, unit Unit) bool {
	t.Helper()
	data, err := os.ReadFile(unit.File())
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data) == unit.Text()
}

// A path is one quoted word of the unit, whatever it holds: a space, a
// quote, a backslash or a specifier's %. Only the command expands a
// variable's $, so only there is it doubled.
func TestTheUnitRunsServeForItsHomeWithEveryPathQuoted(t *testing.T) {
	// Arrange
	unit := testUnit(t, &commands{})
	unit.Program = `/home/my goblin/50%/"q"/$HOME\bin/goblins`
	unit.Home = `/srv/a$b/50%/code-goblins`

	// Act
	text := unit.Text()

	// Assert
	for _, want := range []string{
		`ExecStart="/home/my goblin/50%%/\"q\"/$$HOME\\bin/goblins" serve`,
		`Environment="GOBLINS_HOME=/srv/a$b/50%%/code-goblins"`,
		`Environment="PATH=/home/goblin/.local/bin:/usr/bin"`,
		"Restart=on-failure",
		"RestartPreventExitStatus=1",
		"KillMode=mixed",
		"WantedBy=default.target",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the unit lacks the line %s:\n%s", want, text)
		}
	}
}

// The program a written unit starts reads back as it was given, however it
// was quoted, so an uninstall can tell its own home's unit from another's.
func TestTheWrittenProgramReadsBackAsItWasGiven(t *testing.T) {
	for _, program := range []string{
		"/home/goblin/.local/share/code-goblins/bin/goblins",
		`/home/my goblin/50%/"q"/$HOME\bin/goblins`,
	} {
		t.Run(program, func(t *testing.T) {
			// Arrange
			unit := testUnit(t, &commands{})
			unit.Program = program
			if _, err := unit.Enable(t.Context()); err != nil {
				t.Fatal(err)
			}

			// Act
			got, ok, err := unit.WrittenProgram()

			// Assert
			if err != nil || !ok || got != program {
				t.Fatalf("WrittenProgram = %q, %t, %v; want %q", got, ok, err, program)
			}
		})
	}
}

func TestNoWrittenUnitStartsNoProgram(t *testing.T) {
	// Arrange
	unit := testUnit(t, &commands{})

	// Act
	got, ok, err := unit.WrittenProgram()

	// Assert
	if err != nil || ok {
		t.Fatalf("WrittenProgram of no unit = %q, %t, %v; want none", got, ok, err)
	}
}

func TestEnableWritesTheUnitAndEnablesItWithoutStartingIt(t *testing.T) {
	// Arrange
	runner := &commands{}
	unit := testUnit(t, runner)

	// Act
	isChanged, err := unit.Enable(t.Context())

	// Assert
	if err != nil || !isChanged {
		t.Fatalf("Enable = %t, %v; want a change", isChanged, err)
	}
	if !written(t, unit) {
		t.Fatal("after Enable the unit is not written")
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable " + Name}
	if !slices.Equal(runner.ran, want) {
		t.Errorf("Enable ran %q, want %q", runner.ran, want)
	}
}

func TestEnablingAgainChangesNothingButStillEnablesIt(t *testing.T) {
	// Arrange
	runner := &commands{}
	unit := testUnit(t, runner)
	if _, err := unit.Enable(t.Context()); err != nil {
		t.Fatal(err)
	}
	runner.ran = nil

	// Act
	isChanged, err := unit.Enable(t.Context())

	// Assert
	if err != nil || isChanged {
		t.Fatalf("a second Enable = %t, %v; want no change", isChanged, err)
	}
	if !slices.Contains(runner.ran, "systemctl --user enable "+Name) {
		t.Errorf("a second Enable ran %q, want the unit enabled again, in case it was disabled by hand", runner.ran)
	}
}

// A unit written for another home or program is written again.
func TestEnableRewritesAUnitWrittenForAnotherHome(t *testing.T) {
	// Arrange
	unit := testUnit(t, &commands{})
	other := unit
	other.Home = "/srv/other-home"
	if _, err := other.Enable(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Act
	isChanged, err := unit.Enable(t.Context())

	// Assert
	if err != nil || !isChanged {
		t.Fatalf("Enable over another home's unit = %t, %v; want a change", isChanged, err)
	}
	if !written(t, unit) {
		t.Error("the unit still names the other home")
	}
}

// A machine whose user manager does not run, such as a container, refuses
// with systemctl's own words and keeps no unit that nothing enabled, or
// keeps the unit it had as it was.
func TestEnableThatSystemctlRefusesLeavesTheUnitAsItWas(t *testing.T) {
	for _, test := range []struct {
		name    string
		hadUnit bool
	}{
		{"no unit before", false},
		{"another home's unit before", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			unit := testUnit(t, &commands{})
			before := unit
			before.Home = "/srv/other-home"
			if test.hadUnit {
				if _, err := before.Enable(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			unit.Commands = &commands{answers: map[string]execx.Result{
				"systemctl --user daemon-reload": {ExitCode: 1, Stderr: []byte("Failed to connect to bus: No medium found")},
			}}

			// Act
			isChanged, err := unit.Enable(t.Context())

			// Assert
			if err == nil || isChanged || !strings.Contains(err.Error(), "Failed to connect to bus") {
				t.Fatalf("Enable = %t, %v; want systemctl's refusal and no change", isChanged, err)
			}
			if written(t, before) != test.hadUnit {
				t.Errorf("the other home's unit is kept: %t, want %t", written(t, before), test.hadUnit)
			}
			if _, err := os.Stat(unit.File()); test.hadUnit == os.IsNotExist(err) {
				t.Errorf("the unit's file after a refused Enable: %v", err)
			}
		})
	}
}

func TestRemoveDisablesTheUnitAndRemovesItsFile(t *testing.T) {
	// Arrange
	runner := &commands{}
	unit := testUnit(t, runner)
	if _, err := unit.Enable(t.Context()); err != nil {
		t.Fatal(err)
	}
	runner.ran = nil

	// Act
	isRemoved, err := unit.Remove(t.Context())

	// Assert
	if err != nil || !isRemoved {
		t.Fatalf("Remove = %t, %v; want it removed", isRemoved, err)
	}
	if _, err := os.Stat(unit.File()); !os.IsNotExist(err) {
		t.Errorf("the unit's file is still there: %v", err)
	}
	want := []string{"systemctl --user disable " + Name, "systemctl --user daemon-reload"}
	if !slices.Equal(runner.ran, want) {
		t.Errorf("Remove ran %q, want %q", runner.ran, want)
	}
}

// Where systemctl cannot be reached, the file still goes, so nothing is left
// to start, and the error says what systemd was not told.
func TestRemoveThatSystemctlRefusesStillRemovesTheFile(t *testing.T) {
	// Arrange
	unit := testUnit(t, &commands{})
	if _, err := unit.Enable(t.Context()); err != nil {
		t.Fatal(err)
	}
	unit.Commands = &commands{answers: map[string]execx.Result{
		"systemctl --user disable " + Name: {ExitCode: 1, Stderr: []byte("Failed to connect to bus: No medium found")},
	}}

	// Act
	isRemoved, err := unit.Remove(t.Context())

	// Assert
	if !isRemoved || err == nil || !strings.Contains(err.Error(), "Failed to connect to bus") {
		t.Fatalf("Remove = %t, %v; want it removed with systemctl's refusal", isRemoved, err)
	}
	if _, err := os.Stat(unit.File()); !os.IsNotExist(err) {
		t.Errorf("the unit's file is still there: %v", err)
	}
}

func TestRemovingNoUnitRunsNothing(t *testing.T) {
	// Arrange
	runner := &commands{}
	unit := testUnit(t, runner)

	// Act
	isRemoved, err := unit.Remove(t.Context())

	// Assert
	if err != nil || isRemoved || len(runner.ran) != 0 {
		t.Fatalf("Remove of no unit = %t, %v, having run %q; want nothing", isRemoved, err, runner.ran)
	}
}

// Lingering is turned off only where install turned it on: a user who had it
// on keeps it.
func TestLingeringIsTurnedOffOnlyWhereInstallTurnedItOn(t *testing.T) {
	for _, test := range []struct {
		name          string
		lingers       string
		wantTurnedOn  bool
		wantTurnedOff bool
	}{
		{"off before install", "no\n", true, true},
		{"on before install", "yes\n", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			runner := &commands{answers: map[string]execx.Result{
				"loginctl show-user --property=Linger --value": {Stdout: []byte(test.lingers)},
			}}
			unit := testUnit(t, runner)

			// Act
			isTurnedOn, onErr := unit.TurnOnLinger(t.Context())
			isTurnedOff, offErr := unit.TurnOffLinger(t.Context())

			// Assert
			if onErr != nil || offErr != nil {
				t.Fatalf("TurnOnLinger = %v, TurnOffLinger = %v", onErr, offErr)
			}
			if isTurnedOn != test.wantTurnedOn || isTurnedOff != test.wantTurnedOff {
				t.Errorf("lingering turned on %t and off %t, want %t and %t; ran %q", isTurnedOn, isTurnedOff, test.wantTurnedOn, test.wantTurnedOff, runner.ran)
			}
			if slices.Contains(runner.ran, "loginctl enable-linger") != test.wantTurnedOn || slices.Contains(runner.ran, "loginctl disable-linger") != test.wantTurnedOff {
				t.Errorf("ran %q", runner.ran)
			}
		})
	}
}

// A user whose session may not turn lingering on, as over SSH where polkit
// asks for a password, is told loginctl's words and no mark is kept.
func TestALingerLogindRefusesKeepsNoMark(t *testing.T) {
	// Arrange
	runner := &commands{answers: map[string]execx.Result{
		"loginctl show-user --property=Linger --value": {Stdout: []byte("no\n")},
		"loginctl enable-linger":                       {ExitCode: 1, Stderr: []byte("Could not enable linger: Access denied")},
	}}
	unit := testUnit(t, runner)

	// Act
	isTurnedOn, err := unit.TurnOnLinger(t.Context())

	// Assert
	if err == nil || isTurnedOn || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("TurnOnLinger = %t, %v; want logind's refusal", isTurnedOn, err)
	}
	if _, err := os.Stat(filepath.Join(unit.State, lingerMark)); !os.IsNotExist(err) {
		t.Errorf("a mark was kept for lingering logind refused: %v", err)
	}
}

// A home whose state takes no mark, as on a full disk, has lingering left
// off, since the uninstall would never find it to turn off again.
func TestALingerThatCannotBeMarkedIsNotTurnedOn(t *testing.T) {
	// Arrange
	runner := &commands{answers: map[string]execx.Result{
		"loginctl show-user --property=Linger --value": {Stdout: []byte("no\n")},
	}}
	unit := testUnit(t, runner)
	unit.State = filepath.Join(unit.State, "a file")
	if err := os.WriteFile(unit.State, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	isTurnedOn, err := unit.TurnOnLinger(t.Context())

	// Assert
	if err == nil || isTurnedOn {
		t.Errorf("TurnOnLinger = %t, %v; want the mark's failure", isTurnedOn, err)
	}
	if slices.Contains(runner.ran, "loginctl enable-linger") {
		t.Errorf("lingering was turned on with no mark: ran %v", runner.ran)
	}
}
