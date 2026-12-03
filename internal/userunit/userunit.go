// Package userunit starts Code Goblins at sign-in on Linux: a systemd user
// unit runs goblins serve, and lingering keeps the user's manager, and the
// unit with it, running from boot and after the last logout, which a server
// reached over SSH needs. It writes only the unit's file and runs systemctl
// and loginctl, so a test points it at a temporary folder and a fake runner.
package userunit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Name is the unit's name, which systemctl --user takes.
const Name = "code-goblins.service"

// lingerMark is the file in a home's state folder that says install turned
// lingering on, so removing the unit turns it off only then.
const lingerMark = "linger-turned-on"

// Unit is the user unit of one home.
type Unit struct {
	// ConfigHome is $XDG_CONFIG_HOME, or ~/.config where it is unset.
	ConfigHome string
	// Program is the goblins program the unit runs, and Home the home it
	// serves, as GOBLINS_HOME.
	Program string
	Home    string
	// Path is the PATH serve runs with: a user manager starts a unit with
	// only the system's folders, where no harness a goblin runs is.
	Path string
	// State is the home's state folder, which keeps whether install turned
	// lingering on.
	State string
	// Commands runs systemctl and loginctl.
	Commands execx.Runner
}

// ConfigHome is where systemd reads a user's units from: $XDG_CONFIG_HOME, or
// ~/.config when it is unset, empty or relative, which the XDG base directory
// rules say to ignore.
func ConfigHome(getenv func(string) string) (string, error) {
	if config := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(config) {
		return filepath.Clean(config), nil
	}
	user := getenv("HOME")
	if !filepath.IsAbs(user) {
		return "", errors.New("userunit: neither XDG_CONFIG_HOME nor HOME names an absolute folder, so there is no folder for the user's units")
	}
	return filepath.Join(filepath.Clean(user), ".config"), nil
}

// File is where the unit is written.
func (u Unit) File() string {
	return filepath.Join(u.ConfigHome, "systemd", "user", Name)
}

// Text is the unit's file. Restart=on-failure starts serve again after a
// crash, a panic's exit 2 included, but not after it exits 1 refusing to
// start because another serve holds the home, which would otherwise retry for
// as long as that one runs. KillMode=mixed stops serve alone first, so it
// closes what it started before systemd ends what is left; each goblin's
// terminal runs in a scope of its own and outlives the unit.
func (u Unit) Text() string {
	return strings.Join([]string{
		"[Unit]",
		"Description=Code Goblins board and supervisor",
		"Documentation=https://github.com/fpresta0607/code-goblins",
		"",
		"[Service]",
		"Type=simple",
		"Environment=" + quote("GOBLINS_HOME="+u.Home, false),
		"Environment=" + quote("PATH="+u.Path, false),
		"ExecStart=" + quote(u.Program, true) + " serve",
		"Restart=on-failure",
		"RestartPreventExitStatus=1",
		"RestartSec=10s",
		"KillMode=mixed",
		"",
		"[Install]",
		"WantedBy=default.target",
		"",
	}, "\n")
}

// quote writes value as one quoted word of a unit file, in which a
// backslash and a quote are escaped and % starts a specifier. In a command,
// $ starts a variable too; an Environment= value expands none.
func quote(value string, isCommand bool) string {
	escapes := []string{`\`, `\\`, `"`, `\"`, "%", "%%"}
	if isCommand {
		escapes = append(escapes, "$", "$$")
	}
	return `"` + strings.NewReplacer(escapes...).Replace(value) + `"`
}

// WrittenProgram is the program the written unit starts, which may be
// another home's. ok is false where no unit is written or it starts no
// program Text writes.
func (u Unit) WrittenProgram() (program string, ok bool, err error) {
	data, err := fsx.ReadFile(u.File())
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("userunit: read %s: %w", u.File(), err)
	}
	for line := range strings.Lines(string(data)) {
		if quoted, isStart := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); isStart {
			program, ok = unquote(quoted)
			return program, ok, nil
		}
	}
	return "", false, nil
}

// unquote reads the quoted word quote writes at the start of value.
func unquote(value string) (string, bool) {
	rest, isQuoted := strings.CutPrefix(value, `"`)
	if !isQuoted {
		return "", false
	}
	var word strings.Builder
	for index := 0; index < len(rest); index++ {
		switch character := rest[index]; {
		case character == '"':
			return word.String(), true
		case (character == '\\' || character == '%' || character == '$') && index+1 < len(rest) && (rest[index+1] == character || character == '\\' && rest[index+1] == '"'):
			word.WriteByte(rest[index+1])
			index++
		default:
			word.WriteByte(character)
		}
	}
	return "", false
}

// Exists reports whether a unit of this name is written, for any home.
func (u Unit) Exists() (bool, error) {
	_, err := os.Stat(u.File())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("userunit: inspect %s: %w", u.File(), err)
	}
	return true, nil
}

// Enable writes the unit, has the user's manager read it and enables it, so
// it starts at the next sign-in, or at boot with lingering. It does not start
// it now, since a serve already running for the home would hold it. isChanged
// is false where the unit was already written as it is. Where systemctl
// fails, as on a machine with no user manager, the unit's file is put back as
// it was, so no unit reads as starting the home that nothing enabled.
func (u Unit) Enable(ctx context.Context) (isChanged bool, err error) {
	before, err := fsx.ReadFile(u.File())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("userunit: read %s: %w", u.File(), err)
	}
	hasFile := err == nil
	isChanged = !bytes.Equal(before, []byte(u.Text())) || !hasFile
	if isChanged {
		if err := os.MkdirAll(filepath.Dir(u.File()), 0o755); err != nil {
			return false, fmt.Errorf("userunit: make the folder of the user's units: %w", err)
		}
		if err := fsx.AtomicWriteFile(u.File(), []byte(u.Text())); err != nil {
			return false, fmt.Errorf("userunit: write %s: %w", u.File(), err)
		}
	}
	err = u.systemctl(ctx, "daemon-reload")
	if err == nil {
		err = u.systemctl(ctx, "enable", Name)
	}
	if err == nil || !isChanged {
		return isChanged, err
	}
	if hasFile {
		return false, errors.Join(err, fsx.AtomicWriteFile(u.File(), before))
	}
	return false, errors.Join(err, os.Remove(u.File()))
}

// Remove disables the unit and removes its file. isRemoved is false where
// there was none. The file goes even where systemctl fails, as on a machine
// with no user manager, which then has no unit to start; err then says what
// systemd was not told, with isRemoved still true.
func (u Unit) Remove(ctx context.Context) (isRemoved bool, err error) {
	exists, err := u.Exists()
	if err != nil || !exists {
		return false, err
	}
	disableErr := u.systemctl(ctx, "disable", Name)
	if err := os.Remove(u.File()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, errors.Join(disableErr, fmt.Errorf("userunit: remove %s: %w", u.File(), err))
	}
	return true, errors.Join(disableErr, u.systemctl(ctx, "daemon-reload"))
}

// TurnOnLinger turns lingering on for this user unless it is on, and keeps a
// mark in the home that it did. The mark is written first, so lingering is
// never on without it for the uninstall to find, and goes again where logind
// refuses. isTurnedOn is false where it was on already.
func (u Unit) TurnOnLinger(ctx context.Context) (isTurnedOn bool, err error) {
	isOn, err := u.isLingering(ctx)
	if err != nil || isOn {
		return false, err
	}
	mark := filepath.Join(u.State, lingerMark)
	if err := fsx.AtomicWriteFile(mark, []byte("on\n")); err != nil {
		return false, fmt.Errorf("userunit: keep that install turns lingering on: %w", err)
	}
	if err := u.run(ctx, "loginctl", "enable-linger"); err != nil {
		if removeErr := os.Remove(mark); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
		return false, err
	}
	return true, nil
}

// TurnOffLinger turns lingering off where TurnOnLinger turned it on, and
// leaves it as it is where the user had turned it on. isTurnedOff is false
// where it was left.
func (u Unit) TurnOffLinger(ctx context.Context) (isTurnedOff bool, err error) {
	mark := filepath.Join(u.State, lingerMark)
	if _, err := os.Stat(mark); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("userunit: inspect %s: %w", mark, err)
	}
	if err := u.run(ctx, "loginctl", "disable-linger"); err != nil {
		return false, err
	}
	if err := os.Remove(mark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, fmt.Errorf("userunit: remove %s: %w", mark, err)
	}
	return true, nil
}

// isLingering asks logind whether this user lingers.
func (u Unit) isLingering(ctx context.Context) (bool, error) {
	result, err := u.Commands.Run(ctx, execx.Request{Name: "loginctl", Args: []string{"show-user", "--property=Linger", "--value"}})
	if err != nil {
		return false, fmt.Errorf("userunit: ask logind whether this user lingers: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fmt.Errorf("userunit: loginctl show-user exited %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return strings.TrimSpace(string(result.Stdout)) == "yes", nil
}

func (u Unit) systemctl(ctx context.Context, args ...string) error {
	return u.run(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

func (u Unit) run(ctx context.Context, name string, args ...string) error {
	result, err := u.Commands.Run(ctx, execx.Request{Name: name, Args: args})
	if err != nil {
		return fmt.Errorf("userunit: %s %s: %w", name, strings.Join(args, " "), err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("userunit: %s %s exited %d: %s", name, strings.Join(args, " "), result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return nil
}
