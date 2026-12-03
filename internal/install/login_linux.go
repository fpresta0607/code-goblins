package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/userunit"
)

// StartAtLoginKey names the user's systemd manager, which starts the home's
// unit at sign-in. A Service with no key, as a test's machine has, touches
// no unit.
const StartAtLoginKey = "systemd --user"

// unitWait bounds each systemctl and loginctl a unit change runs, which wait
// on the user's manager and logind over D-Bus.
const unitWait = 30 * time.Second

// unit is this home's user unit, which runs the home's goblins serve with the
// PATH this process has, the home's programs first, since the user's manager
// starts a unit with none of the folders a goblin's harness is in. An empty
// entry, which would have serve run programs from its working folder, is
// dropped.
func (s Service) unit() (userunit.Unit, error) {
	config, err := userunit.ConfigHome(os.Getenv)
	if err != nil {
		return userunit.Unit{}, fmt.Errorf("install: %w", err)
	}
	path := []string{s.bin()}
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry != "" && entry != s.bin() {
			path = append(path, entry)
		}
	}
	return userunit.Unit{
		ConfigHome: config,
		Program:    filepath.Join(s.bin(), home.Program),
		Home:       s.Root,
		Path:       strings.Join(path, string(os.PathListSeparator)),
		State:      filepath.Join(s.Root, "state"),
		Commands:   execx.OSRunner{},
	}, nil
}

// startsHere reports whether the user's unit starts a program in this home.
func startsHere(unit userunit.Unit) (bool, error) {
	program, ok, err := unit.WrittenProgram()
	if err != nil || !ok {
		return false, err
	}
	return filepath.Dir(program) == filepath.Dir(unit.Program), nil
}

// anotherHome is the program of another home the user's unit starts, where
// that program is there; a unit naming a program that is gone starts
// nothing, and this home takes its place.
func anotherHome(unit userunit.Unit) (string, error) {
	program, ok, err := unit.WrittenProgram()
	if err != nil || !ok || filepath.Dir(program) == filepath.Dir(unit.Program) {
		return "", err
	}
	if _, err := os.Stat(program); err != nil {
		return "", nil
	}
	return program, nil
}

// StartAtLoginPlace is where Start at login is kept: the user's unit.
func (s Service) StartAtLoginPlace() string {
	unit, err := s.unit()
	if err != nil {
		return userunit.Name
	}
	return unit.File()
}

// StartsHereAtLogin reports whether the user's unit starts this home, which
// reads and changes nothing.
func (s Service) StartsHereAtLogin() (bool, error) {
	if s.StartAtLoginKey == "" {
		return false, nil
	}
	unit, err := s.unit()
	if err != nil {
		return false, err
	}
	return startsHere(unit)
}

// removeStartAtLogin is the uninstall's: it removes the user's unit where it
// starts this home, and turns lingering off where an install of this home
// turned it on, whether or not the unit is still there. Another home's unit
// is left as it is.
func (s Service) removeStartAtLogin(report *reporter) error {
	if s.StartAtLoginKey == "" {
		return nil
	}
	unit, err := s.unit()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), unitWait)
	defer cancel()
	if err := removeUnit(ctx, unit, report); err != nil {
		return err
	}
	isTurnedOff, err := unit.TurnOffLinger(ctx)
	if err != nil {
		report.same("lingering", "left on, which the install had turned on: "+err.Error())
		report.detail("sudo loginctl disable-linger " + userName() + " turns it off")
		return nil
	}
	if isTurnedOff {
		report.change("lingering", "turned off, as the install had turned it on")
	}
	return nil
}

// removeUnit removes the user's unit where it starts this home. A
// systemctl that cannot be reached, as on a machine with no user manager,
// leaves no unit either, so the report says so and the removal goes on.
func removeUnit(ctx context.Context, unit userunit.Unit, report *reporter) error {
	isHere, err := startsHere(unit)
	if err != nil || !isHere {
		return err
	}
	isRemoved, err := unit.Remove(ctx)
	if !isRemoved {
		if err != nil {
			return fmt.Errorf("install: remove the user unit that starts Code Goblins at sign-in: %w", err)
		}
		return nil
	}
	report.change("start at login", "removed the user unit "+unit.File())
	if err != nil {
		report.detail("systemd was not told: " + err.Error())
	}
	return nil
}

// adoptStartAtLogin has nothing to adopt on Linux, where no earlier desktop
// window started a home at sign-in.
func (s Service) adoptStartAtLogin(*reporter) error { return nil }

// keepStartAtLogin has the user's systemd manager start this home's goblins
// serve at sign-in, unless the person turned Start at login off: then this
// home's unit goes, and lingering stays as it is, for the uninstall to turn
// off. A choice made with --start-at-login is kept in the home first. A unit
// that starts another home is left as it is. Lingering is turned on, so the
// unit starts at boot and outlives the last logout, as a server reached over
// SSH needs; where logind refuses it, as over SSH where it asks for a
// password, the unit still starts at sign-in and the report says how to turn
// lingering on. A machine with no user manager gets no unit, and the report
// says why.
func (s Service) keepStartAtLogin(report *reporter) error {
	state := filepath.Join(s.Root, "state")
	if s.StartAtLogin != "" {
		if err := installbase.WriteStartAtLogin(state, s.StartAtLogin); err != nil {
			return fmt.Errorf("install: %w", err)
		}
	}
	if s.StartAtLoginKey == "" {
		return nil
	}
	choice, err := installbase.ReadStartAtLogin(state)
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	unit, err := s.unit()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), unitWait)
	defer cancel()
	if choice == installbase.StartAtLoginOff {
		if err := removeUnit(ctx, unit, report); err != nil {
			return err
		}
		report.same("start at login", "off, as chosen; goblins install --start-at-login on turns it on")
		return nil
	}
	if other, err := anotherHome(unit); err != nil {
		return err
	} else if other != "" {
		report.same("start at login", "kept the user unit that starts another Code Goblins home: "+other)
		return nil
	}
	isChanged, err := unit.Enable(ctx)
	if err != nil {
		report.same("start at login", "not set: "+err.Error())
		return nil
	}
	if isChanged {
		report.change("start at login", "the user unit "+unit.File()+" starts goblins serve at sign-in")
	} else {
		report.same("start at login", "the user unit "+unit.File()+" starts goblins serve at sign-in")
	}
	report.detail("systemctl --user start " + userunit.Name + " starts it now")
	isTurnedOn, err := unit.TurnOnLinger(ctx)
	switch {
	case err != nil:
		report.same("lingering", "not turned on, so the unit starts at sign-in and not at boot: "+err.Error())
		report.detail("sudo loginctl enable-linger " + userName() + " has it start at boot")
	case isTurnedOn:
		report.change("lingering", "turned on, so the unit starts at boot and outlives the last logout")
	default:
		report.same("lingering", "already on, so the unit starts at boot")
	}
	return nil
}

// userName is the user lingering is for, which sudo would otherwise take as
// root.
func userName() string {
	if current, err := user.Current(); err == nil {
		return current.Username
	}
	return "$(id -un)"
}

// StartsAtLogin reports whether the user's unit starts this home at sign-in,
// as the board shows it.
func (s Service) StartsAtLogin() (on bool, unavailable string, err error) {
	if s.StartAtLoginKey == "" {
		return false, "this machine starts no user unit", nil
	}
	unit, err := s.unit()
	if err != nil {
		return false, "", err
	}
	on, err = startsHere(unit)
	return on, "", err
}

// SetStartsAtLogin turns Start at login on or off for this home, as the
// board's switch does, and keeps the choice in the home. Off removes the
// unit and leaves lingering on: turning it off would stop the user's manager
// on a server with no one signed in, and the board serving the switch with
// it. On refuses a unit that starts another home, and says where logind
// refused lingering, with the unit then starting at sign-in alone.
func (s Service) SetStartsAtLogin(on bool) error {
	choice := installbase.StartAtLoginOff
	if on {
		choice = installbase.StartAtLoginOn
	}
	if err := installbase.WriteStartAtLogin(filepath.Join(s.Root, "state"), choice); err != nil {
		return err
	}
	if s.StartAtLoginKey == "" {
		if on {
			return errors.New("this machine starts no user unit")
		}
		return nil
	}
	unit, err := s.unit()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), unitWait)
	defer cancel()
	if !on {
		return removeUnit(ctx, unit, &reporter{out: io.Discard})
	}
	if other, err := anotherHome(unit); err != nil {
		return err
	} else if other != "" {
		return fmt.Errorf("the user unit %s starts another Code Goblins home, %s; that home's board turns it off", unit.File(), other)
	}
	if _, err := unit.Enable(ctx); err != nil {
		return err
	}
	if _, err := unit.TurnOnLinger(ctx); err != nil {
		return fmt.Errorf("Start at login is on, at sign-in only: lingering, which starts it at boot, was refused (sudo loginctl enable-linger %s turns it on): %w", userName(), err)
	}
	return nil
}
