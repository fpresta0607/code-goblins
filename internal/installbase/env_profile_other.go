//go:build !windows

package installbase

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// profileEnvStore keeps the user's variables off Windows, which has no user
// scope for them: their values in a JSON file in the user's configuration
// folder, from which each change writes a shell script that exports them,
// PATH's entries put before the PATH the shell already has, and a line in the
// user's login profiles that runs it. A store with nothing left to export
// removes the script and the lines.
type profileEnvStore struct {
	fileEnvStore
	// script is the shell script the store writes, and profiles the login
	// profiles that run it: .profile, and .zprofile for a user whose login
	// shell is zsh, which never reads .profile, both made where they are
	// missing, and those the user's shells read in place of .profile where
	// they are there.
	script   string
	profiles []string
	extra    []string
}

// profileMark ends the line the store adds to a profile, which is how it
// finds the line again.
const profileMark = "# Code Goblins: goblins uninstall removes this line"

// userProfileStore is the store in this user's folders: the configuration
// folder is $XDG_CONFIG_HOME, or ~/.config where it is unset, empty or
// relative, which the XDG base directory rules say to ignore.
func userProfileStore() (profileEnvStore, error) {
	user, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(user) {
		return profileEnvStore{}, fmt.Errorf("install: the user's home folder is unknown, so there is nowhere to keep the user's variables: %v", err)
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(user, ".config")
	}
	return newProfileEnvStore(filepath.Join(config, "code-goblins"), user, os.Getenv("SHELL")), nil
}

// newProfileEnvStore is the store kept in dir for the user whose home folder
// is user and whose login shell is shell.
func newProfileEnvStore(dir, user, shell string) profileEnvStore {
	profiles := []string{filepath.Join(user, ".profile")}
	extra := []string{filepath.Join(user, ".bash_profile"), filepath.Join(user, ".bash_login")}
	if filepath.Base(shell) == "zsh" {
		profiles = append(profiles, filepath.Join(user, ".zprofile"))
	} else {
		extra = append(extra, filepath.Join(user, ".zprofile"))
	}
	return profileEnvStore{
		fileEnvStore: fileEnvStore{path: filepath.Join(dir, "environment.json")},
		script:       filepath.Join(dir, "environment.sh"),
		profiles:     profiles,
		extra:        extra,
	}
}

// Set keeps the value and writes the shell files, so a shell started from
// now on has it, as a value set at user scope on Windows reaches the next
// terminal.
func (s profileEnvStore) Set(name, value string) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("install: make the folder of the user's variables: %w", err)
	}
	if err := s.fileEnvStore.Set(name, value); err != nil {
		return err
	}
	return s.Broadcast()
}

// Unset drops the variable and writes the shell files, as Set does.
func (s profileEnvStore) Unset(name string) error {
	if _, err := os.Stat(s.path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := s.fileEnvStore.Unset(name); err != nil {
		return err
	}
	return s.Broadcast()
}

// Broadcast writes the script from the variables kept, and the line that
// runs it into each profile, putting back one a profile lost; a shell
// already running keeps the variables it had.
func (s profileEnvStore) Broadcast() error {
	values, err := s.read()
	if err != nil {
		return err
	}
	line := `[ -f ` + shellQuote(s.script) + ` ] && . ` + shellQuote(s.script) + ` ` + profileMark
	profiles := profilesThere(s.profiles, s.extra)
	exports := exportLines(values)
	if len(exports) == 0 {
		var errs []error
		for _, profile := range profiles {
			errs = append(errs, editProfile(profile, "", false))
		}
		if err := os.Remove(s.script); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("install: remove %s: %w", s.script, err))
		}
		return errors.Join(errs...)
	}
	script := "# The variables goblins install keeps for this user's shells; goblins uninstall removes this file.\n" + strings.Join(exports, "\n") + "\n"
	if err := fsx.AtomicWriteFile(s.script, []byte(script)); err != nil {
		return fmt.Errorf("install: write %s: %w", s.script, err)
	}
	var errs []error
	for _, profile := range profiles {
		errs = append(errs, editProfile(profile, line, slices.Contains(s.profiles, profile)))
	}
	return errors.Join(errs...)
}

// profilesThere is always followed by those of extra that are there.
func profilesThere(always, extra []string) []string {
	profiles := append([]string(nil), always...)
	for _, profile := range extra {
		if _, err := os.Stat(profile); err == nil {
			profiles = append(profiles, profile)
		}
	}
	return profiles
}

// exportLines export each variable, in name order. PATH's entries go before
// the PATH the shell has, each only where that PATH lacks it, since a
// .bash_profile that runs .profile runs the script twice; an empty entry,
// which would have the shell run programs from whatever folder it is in, is
// dropped, and a PATH with no entry left exports nothing.
func exportLines(values map[string]string) []string {
	names := slices.Sorted(maps.Keys(values))
	lines := make([]string, 0, len(names))
	for _, name := range names {
		if !strings.EqualFold(name, "PATH") {
			lines = append(lines, "export "+name+"="+shellQuote(values[name]))
			continue
		}
		entries := slices.DeleteFunc(strings.Split(values[name], ":"), func(entry string) bool { return entry == "" })
		if len(entries) == 0 {
			continue
		}
		// The last entry goes on first, so the first ends up first.
		for _, entry := range slices.Backward(entries) {
			quoted := shellQuote(entry)
			lines = append(lines, `case ":${PATH}:" in *:`+quoted+`:*) ;; *) PATH=`+quoted+`"${PATH:+:$PATH}" ;; esac`)
		}
		lines = append(lines, "export PATH")
	}
	return lines
}

// shellQuote is value as one word of a POSIX shell, which a single-quoted
// word holds as written but for a single quote.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// editProfile puts line at the end of profile, in place of any line it added
// before, or with line empty takes that line out. A profile that is missing
// is made only where isMade, and left missing otherwise.
func editProfile(profile, line string, isMade bool) error {
	data, err := fsx.ReadFile(profile)
	if errors.Is(err, fs.ErrNotExist) {
		if line == "" || !isMade {
			return nil
		}
		data = nil
	} else if err != nil {
		return fmt.Errorf("install: read %s: %w", profile, err)
	}
	var kept []string
	for existing := range strings.Lines(string(data)) {
		if !strings.HasSuffix(strings.TrimRight(existing, "\r\n"), profileMark) {
			kept = append(kept, existing)
		}
	}
	text := strings.Join(kept, "")
	if line != "" {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += line + "\n"
	}
	if bytes.Equal([]byte(text), data) {
		return nil
	}
	info, err := os.Stat(profile)
	mode := fs.FileMode(0o644)
	if err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(profile, []byte(text), mode); err != nil {
		return fmt.Errorf("install: write %s: %w", profile, err)
	}
	return nil
}
