package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harnessmap"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/voice"
)

// pathVariable is the user PATH.
const pathVariable = "Path"

// ProjectsRootVariable names the folder that holds the operator's checkouts,
// which is what lets `--project <name>` stand for `<root>/<name>`. It is a
// fact about the machine, so it is kept where GOBLINS_HOME is and nowhere in the
// repository: every adopter's folder is somewhere else.
const ProjectsRootVariable = "GOBLINS_PROJECTS_ROOT"

// Service installs and uninstalls the CEO on one machine. Every destination
// is a field so a test can point the whole thing at a temp directory and a
// fake environment: nothing here reads the real user's configuration by
// default, because the file it merges into is someone's personal Claude Code
// setup and losing their hooks to our installer is the worst failure here.
type Service struct {
	// Root is the CEO home, the per-user home every install uses unless
	// GOBLINS_HOME names another. It is the value GOBLINS_HOME gets; its bin folder is
	// the directory added to PATH and the one holding goblins.exe.
	Root string
	// UserSettings is the Claude Code user settings file, normally
	// ~/.claude/settings.json.
	UserSettings string
	// RepoSettings is the checkout's own .claude/settings.json, whose CEO
	// hooks duplicate the ones the CEO's terminal starts with.
	RepoSettings string
	// Env is the user-scope environment.
	Env installbase.EnvStore
	// ProjectsRoot is the folder to record as the projects root. Empty leaves
	// whatever is recorded alone, so a plain re-install never forgets it.
	ProjectsRoot string
	// Contract and Policy are what a home gets from the binary, and Binary
	// is the running executable, copied into its bin folder.
	Contract fs.FS
	Policy   fs.FS
	Binary   string
	// Skills are the skills the binary ships, one folder each, which go to
	// the shared skills folder Harnesses names with a junction from Claude
	// Code's, never into the home.
	Skills fs.FS
	// Harnesses is where each harness keeps its configuration on this
	// machine, recorded in the home for the CEO and goblins to read.
	Harnesses harnessmap.Map
	// Link makes the directory junction Claude Code reads a shared skill
	// through.
	Link harnessmap.Linker
	// HarnessDirs are the configuration folders, by harness name, whose
	// board native hooks (written by `goblins hooks install`) an uninstall
	// removes.
	HarnessDirs map[string]string
	// StartMenuShortcut is the Code Goblins shortcut the install script puts
	// in the Start menu, which an uninstall removes.
	StartMenuShortcut string
	// DesktopShortcut is the Code Goblins shortcut the install script puts on
	// the desktop, which an uninstall removes.
	DesktopShortcut string
	// StartAtLoginKey is the key under HKEY_CURRENT_USER holding the
	// programs Windows starts at login. An uninstall clears it of the desktop
	// window's entry for this home, and an install makes that entry start
	// this home where it started an earlier copy of the window.
	StartAtLoginKey string
	// StartAtLogin is the person's choice of Start at login made at this
	// install, on or off, which the home keeps; empty keeps the choice the
	// home holds, and Start at login is on where it holds none.
	StartAtLogin string
	// EarlierWindow is the folder an earlier install kept the desktop window
	// in, on its own. An install whose home holds the window takes its place.
	EarlierWindow string
	// Checkout says Root is a code-goblins checkout an older build made the
	// home, which carries the contract itself, as files git tracks.
	Checkout bool
	// AppsEntryKey is the key under HKEY_CURRENT_USER of Code Goblins' entry
	// in Windows' Installed apps, which an install makes and an uninstall
	// removes; empty for none, as a test's machine has.
	AppsEntryKey string
	// Version is the build the entry names.
	Version string
}

// Install wires the CEO into the machine and reports every change and every
// deliberate non-change. It is safe to run twice: a second run finds
// everything in place and writes nothing.
func (s Service) Install(out io.Writer) error {
	report := &reporter{out: out}

	// The environment store is probed before anything is written, so an
	// unsupported platform or an unreadable HKCU\Environment refuses here
	// with the machine untouched. The settings files then go before the
	// environment writes: they are the step that can refuse on content - a
	// hooks block this package cannot understand is not something to guess
	// at - and refusing there still leaves the environment as it was. A home
	// outside a checkout is written after them, for the same reason.
	if _, _, err := s.Env.Get(installbase.HomeVariable); err != nil {
		return err
	}
	if s.ProjectsRoot != "" {
		if info, err := os.Stat(s.ProjectsRoot); err != nil || !info.IsDir() {
			return fmt.Errorf("install: --projects-root %s is not a directory; name the folder that holds your checkouts", s.ProjectsRoot)
		}
	}
	if s.Contract == nil || s.Policy == nil || s.Skills == nil || s.Binary == "" {
		return errors.New("install: the contract, the policy, the skills and the running binary are all required to set up a home")
	}
	former, err := s.formerHome()
	if err != nil {
		return err
	}
	if err := s.writeUserSettings(report); err != nil {
		return err
	}
	if err := s.clearRepoHooks(report); err != nil {
		return err
	}
	if err := s.writeHome(report); err != nil {
		return err
	}
	if err := s.layOutData(report); err != nil {
		return err
	}
	if err := s.refreshPiHooks(report); err != nil {
		return err
	}
	if err := s.setHome(report); err != nil {
		return err
	}
	if err := s.addToPath(report, former); err != nil {
		return err
	}
	if err := s.setProjectsRoot(report); err != nil {
		return err
	}
	if err := s.adoptEarlierWindow(report); err != nil {
		return err
	}
	if err := s.keepStartAtLogin(report); err != nil {
		return err
	}
	if err := s.keepAppsEntry(report); err != nil {
		return err
	}
	return s.finish(report, "goblins install: already installed - nothing changed")
}

// Uninstall reverses Install. An adopter who cannot cleanly back out will
// never try it in the first place, so this removes exactly what Install
// added and leaves the rest of their configuration alone.
func (s Service) Uninstall(out io.Writer) error {
	report := &reporter{out: out}

	if _, _, err := s.Env.Get(installbase.HomeVariable); err != nil {
		return err
	}
	if _, err := s.formerHome(); err != nil {
		return err
	}
	if err := s.removeDictation(report); err != nil {
		return err
	}
	if err := s.removeUserSettings(report); err != nil {
		return err
	}
	if err := s.removeNativeHooks(report); err != nil {
		return err
	}
	if err := s.unsetHome(report); err != nil {
		return err
	}
	if err := s.removeFromPath(report); err != nil {
		return err
	}
	if err := s.unsetProjectsRoot(report); err != nil {
		return err
	}
	if err := s.removeStartMenuShortcut(report); err != nil {
		return err
	}
	if err := s.removeDesktopShortcut(report); err != nil {
		return err
	}
	if err := s.removeStartAtLogin(report); err != nil {
		return err
	}
	if err := s.removeSkills(report); err != nil {
		return err
	}
	if s.AppsEntryThere() {
		if err := s.RemoveAppsEntry(); err != nil {
			return err
		}
		report.change("apps", "took Code Goblins out of Installed apps")
	}
	report.same("home", "kept "+s.Root+" with its state and data; delete the folder to remove them")
	return s.finish(report, "goblins install --uninstall: nothing to remove")
}

// removeDictation removes the speech engine and model the install set
// dictation up with. Their folder is moved aside whole before it is removed,
// so an engine a running board still has loaded refuses the uninstall with
// nothing changed, rather than leaving half an engine behind.
func (s Service) removeDictation(report *reporter) error {
	dir := voice.Folder(s.Root)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		report.same("dictation", "no speech engine or model in "+dir)
		return nil
	} else if err != nil {
		return fmt.Errorf("install: inspect dictation's speech engine and model in %s: %w", dir, err)
	}
	aside, err := os.MkdirTemp(filepath.Dir(dir), "voice-removed-")
	if err != nil {
		return fmt.Errorf("install: remove dictation's speech engine and model in %s: %w", dir, err)
	}
	if err := os.Rename(dir, filepath.Join(aside, filepath.Base(dir))); err != nil {
		_ = fsx.Remove(aside)
		return fmt.Errorf("install: dictation's speech engine in %s is in use, so nothing was removed; quit Code Goblins with goblins stop, then run the uninstall again: %w", dir, err)
	}
	if err := fsx.RemoveAll(aside); err != nil {
		return fmt.Errorf("install: remove dictation's speech engine and model, moved to %s: %w", aside, err)
	}
	report.change("dictation", "removed dictation's speech engine and model in "+dir)
	return nil
}

// refreshPiHooks brings the board's pi extension, where `goblins hooks install
// pi` put one, up to this build, so an update reaches every pi session
// started after it.
func (s Service) refreshPiHooks(report *reporter) error {
	root, ok := s.Harnesses.Harness("pi")
	if !ok {
		return nil
	}
	changed, err := nativehook.RefreshPi(nativehook.InstallConfig{ConfigDir: root.Path, Executable: filepath.Join(s.bin(), home.Program), Home: s.Root, State: filepath.Join(s.Root, "state")})
	if err != nil {
		return fmt.Errorf("install: refresh the board's pi extension in %s: %w", root.Path, err)
	}
	if changed {
		report.change("native", "brought the board's pi extension in "+root.Path+" up to this build")
	}
	return nil
}

// removeNativeHooks removes the board's native lifecycle hooks from each
// harness's own configuration, leaving everything else there as it is.
func (s Service) removeNativeHooks(report *reporter) error {
	for _, harness := range []string{"claude", "codex", "pi"} {
		dir, ok := s.HarnessDirs[harness]
		if !ok {
			continue
		}
		removed, err := nativehook.Uninstall(harness, dir)
		if err != nil {
			return fmt.Errorf("install: remove the %s native hooks from %s: %w", harness, dir, err)
		}
		if removed {
			report.change("native", "removed the board's "+harness+" hooks from "+dir)
			continue
		}
		report.same("native", "no board hooks for "+harness+" in "+dir)
	}
	return nil
}

// windowShortcutName is the shortcut the desktop window had in the Start menu
// while it was installed on its own; Code Goblins opens the window now.
const windowShortcutName = "Code Goblins Window.lnk"

// removeStartMenuShortcut removes the Start-menu shortcuts an install made,
// when there are any: Code Goblins, and, where the home holds the desktop
// window, the one the window had while installed on its own. A home with no
// window leaves that shortcut, since the earlier copy is then the only window.
func (s Service) removeStartMenuShortcut(report *reporter) error {
	if s.StartMenuShortcut == "" {
		return nil
	}
	window := filepath.Join(filepath.Dir(s.StartMenuShortcut), windowShortcutName)
	shortcuts := []string{s.StartMenuShortcut}
	if _, err := os.Stat(filepath.Join(s.bin(), windowName)); err == nil {
		shortcuts = append(shortcuts, window)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("install: inspect the desktop window in %s: %w", s.bin(), err)
	}
	for _, shortcut := range shortcuts {
		err := os.Remove(shortcut)
		if errors.Is(err, fs.ErrNotExist) {
			// Only an earlier install made the window's own shortcut.
			if shortcut == s.StartMenuShortcut {
				report.same("start menu", "no shortcut at "+shortcut)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("install: remove the Start-menu shortcut %s: %w", shortcut, err)
		}
		report.change("start menu", "removed "+shortcut)
	}
	return nil
}

// removeDesktopShortcut removes the Code Goblins shortcut the install script
// put on the desktop, when there is one.
func (s Service) removeDesktopShortcut(report *reporter) error {
	if s.DesktopShortcut == "" {
		return nil
	}
	err := os.Remove(s.DesktopShortcut)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		report.same("desktop", "no shortcut at "+s.DesktopShortcut)
		return nil
	case err != nil:
		return fmt.Errorf("install: remove the desktop shortcut %s: %w", s.DesktopShortcut, err)
	}
	report.change("desktop", "removed "+s.DesktopShortcut)
	return nil
}

// DesktopVariable names the folder the install puts the desktop shortcut in,
// in place of the user's desktop, as a test's own folder.
const DesktopVariable = "CODE_GOBLINS_DESKTOP"

// DesktopShortcutPath is where the install script puts the Code Goblins
// shortcut on the desktop: in the folder DesktopVariable names, or else on the
// desktop Windows shows, which OneDrive may keep, or nothing when neither can
// be found.
func DesktopShortcutPath() string {
	folder := os.Getenv(DesktopVariable)
	if folder == "" {
		folder = userDesktop()
	}
	if folder == "" {
		return ""
	}
	return filepath.Join(folder, "Code Goblins.lnk")
}

// StartMenuShortcutPath is where the install script puts the Code Goblins
// shortcut: the user's Start-menu programs, under APPDATA, or nothing when
// APPDATA is not set.
func StartMenuShortcutPath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Code Goblins.lnk")
}

// EarlierWindowDir is the folder an earlier install kept the desktop window
// in: CodeGoblinsWindow under LOCALAPPDATA, or nothing when LOCALAPPDATA is
// not set.
func EarlierWindowDir() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	return filepath.Join(local, "CodeGoblinsWindow")
}

// finish publishes the environment change once, at the end, rather than
// after each variable, and prints the summary line. Off Windows the
// broadcast writes the shell script and profile lines the variables reach
// shells through, so it runs each time, putting back a line the user removed
// or one an earlier run failed to write.
func (s Service) finish(report *reporter, idleLine string) error {
	if report.envChanged || runtime.GOOS != "windows" {
		if err := s.Env.Broadcast(); err != nil {
			return err
		}
	}
	if !report.changed {
		fmt.Fprintln(report.out, idleLine)
	}
	return nil
}

func (s Service) setHome(report *reporter) error {
	current, set, err := s.Env.Get(installbase.HomeVariable)
	if err != nil {
		return err
	}
	if set && installbase.SameDirectory(current, s.Root) {
		report.same("GOBLINS_HOME", "already "+current)
		return nil
	}
	if err := s.Env.Set(installbase.HomeVariable, s.Root); err != nil {
		return err
	}
	report.envChanged = true
	if set {
		report.change("GOBLINS_HOME", fmt.Sprintf("changed from %s to %s (user scope)", current, s.Root))
		return nil
	}
	report.change("GOBLINS_HOME", "set to "+s.Root+" (user scope)")
	return nil
}

func (s Service) unsetHome(report *reporter) error {
	current, set, err := s.Env.Get(installbase.HomeVariable)
	if err != nil {
		return err
	}
	if !set {
		report.same("GOBLINS_HOME", "not set")
		return nil
	}
	if err := s.Env.Unset(installbase.HomeVariable); err != nil {
		return err
	}
	report.envChanged = true
	report.change("GOBLINS_HOME", "removed (was "+current+")")
	return nil
}

func (s Service) setProjectsRoot(report *reporter) error {
	current, set, err := s.Env.Get(ProjectsRootVariable)
	if err != nil {
		return err
	}
	switch {
	case s.ProjectsRoot == "" && set:
		report.same("projects", "root is "+current)
		return nil
	case s.ProjectsRoot == "":
		report.same("projects", "root not set; `goblins install --projects-root <dir>` lets --project take a bare name")
		return nil
	case set && installbase.SameDirectory(current, s.ProjectsRoot):
		report.same("projects", "root already "+current)
		return nil
	}
	if err := s.Env.Set(ProjectsRootVariable, s.ProjectsRoot); err != nil {
		return err
	}
	report.envChanged = true
	if set {
		report.change("projects", fmt.Sprintf("root changed from %s to %s (user scope)", current, s.ProjectsRoot))
		return nil
	}
	report.change("projects", "root set to "+s.ProjectsRoot+" (user scope)")
	return nil
}

func (s Service) unsetProjectsRoot(report *reporter) error {
	current, set, err := s.Env.Get(ProjectsRootVariable)
	if err != nil {
		return err
	}
	if !set {
		report.same("projects", "root not set")
		return nil
	}
	if err := s.Env.Unset(ProjectsRootVariable); err != nil {
		return err
	}
	report.envChanged = true
	report.change("projects", "root removed (was "+current+")")
	return nil
}

// projectsRoot reads the machine's projects root, or "" when none is recorded.
// The process environment answers first, so an operator can point one command
// somewhere else. The user scope answers second, because a session that was
// already open when `goblins install --projects-root` ran keeps its old
// environment for as long as it lives, and the CEO's own session is exactly
// that.
func projectsRoot(env installbase.EnvStore) (string, error) {
	if root := strings.TrimSpace(os.Getenv(ProjectsRootVariable)); root != "" {
		return root, nil
	}
	root, _, err := env.Get(ProjectsRootVariable)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(root), nil
}

// MachineProjectsRoot is projectsRoot against this machine's own user scope.
func MachineProjectsRoot() (string, error) {
	return projectsRoot(installbase.NewEnvStore(execx.OSRunner{}))
}

// SetMachineProjectsRoot records root as this machine's projects root in the
// user scope, as goblins install --projects-root does.
func SetMachineProjectsRoot(root string) error {
	return installbase.NewEnvStore(execx.OSRunner{}).Set(ProjectsRootVariable, root)
}

// AddToUserPath appends dir to this machine's user PATH unless the PATH holds
// it already, keeping every entry there as it is written.
func AddToUserPath(dir string) error {
	env := installbase.NewEnvStore(execx.OSRunner{})
	raw, _, err := env.Get(pathVariable)
	if err != nil {
		return err
	}
	entries := pathEntries(raw)
	for _, entry := range entries {
		if samePathEntry(entry, dir) {
			return nil
		}
	}
	if err := env.Set(pathVariable, strings.Join(append(entries, dir), pathSeparator)); err != nil {
		return err
	}
	return env.Broadcast()
}

// addToPath puts the home's bin folder on the user PATH, where the hooks and
// every terminal find goblins, and takes off the home's root, where an
// older install put the binaries, and the root of the former home it takes
// over from, so neither an older build left there nor a goblins.exe built in that
// checkout ever runs before this home's bin.
func (s Service) addToPath(report *reporter, former string) error {
	raw, _, err := s.Env.Get(pathVariable)
	if err != nil {
		return err
	}
	entries := pathEntries(raw)
	kept := make([]string, 0, len(entries)+1)
	present := false
	var dropped []string
	for _, entry := range entries {
		switch {
		case samePathEntry(entry, s.Root) || former != "" && samePathEntry(entry, former):
			dropped = append(dropped, entry)
		case samePathEntry(entry, s.bin()):
			present = true
			kept = append(kept, entry)
		default:
			kept = append(kept, entry)
		}
	}
	if present && len(dropped) == 0 {
		report.same("PATH", "already contains "+s.bin())
		return nil
	}
	if !present {
		kept = append(kept, s.bin())
	}
	if err := s.Env.Set(pathVariable, strings.Join(kept, pathSeparator)); err != nil {
		return err
	}
	report.envChanged = true
	if !present {
		report.change("PATH", fmt.Sprintf("appended %s, keeping the %d other entries already there", s.bin(), len(kept)-1))
	}
	for _, entry := range dropped {
		report.change("PATH", "removed "+entry+", where an older build's binaries were")
	}
	return nil
}

func (s Service) removeFromPath(report *reporter) error {
	raw, _, err := s.Env.Get(pathVariable)
	if err != nil {
		return err
	}
	entries := pathEntries(raw)
	kept := make([]string, 0, len(entries))
	for _, entry := range entries {
		if samePathEntry(entry, s.bin()) || samePathEntry(entry, s.Root) {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == len(entries) {
		report.same("PATH", "does not contain "+s.bin())
		return nil
	}
	if err := s.Env.Set(pathVariable, strings.Join(kept, pathSeparator)); err != nil {
		return err
	}
	report.envChanged = true
	report.change("PATH", fmt.Sprintf("removed %s, keeping the other %d entries", s.bin(), len(kept)))
	return nil
}

// bin is the home's folder for the installed binaries.
func (s Service) bin() string {
	return filepath.Join(s.Root, home.BinDir)
}

// writeUserSettings takes the CEO hooks out of the user's Claude Code
// settings and merges the Command Center allow rules into them in one write,
// so the one backup holds the file as it stood before either.
//
// The hooks were written there until 2026-10, where every Claude Code session
// of the user ran them: each Bash call, turn end and start, in his own
// sessions and in every goblin's, started goblins.exe, about 0.1 s each, only for
// the hook to leave on its environment. The CEO's terminal starts with them
// instead (CEOSettings), so no other session runs them at all, and an install
// removes the ones an older build wrote.
func (s Service) writeUserSettings(report *reporter) error {
	file, err := loadSettings(s.UserSettings)
	if err != nil {
		return err
	}
	foreign := file.foreignHookCount()
	hooksBefore, err := json.Marshal(file.values["hooks"])
	if err != nil {
		return err
	}
	if err := file.pruneCEOHooks(); err != nil {
		return err
	}
	hooksAfter, err := json.Marshal(file.values["hooks"])
	if err != nil {
		return err
	}
	allow, err := file.allowRules()
	if err != nil {
		return err
	}
	missing := missingRules(allow)
	// The record is written before the rules, so no rule is ever added that
	// it does not name, and put back when the settings write fails, so it
	// never names a rule the file does not hold, which a rule the adopter
	// writes there later would answer to.
	restoreRecord := func() error { return nil }
	if len(missing) > 0 {
		recorded, err := readRulesRecord(s.UserSettings)
		if err != nil {
			return err
		}
		grown := slices.Clone(recorded)
		for _, rule := range missing {
			if !slices.Contains(grown, rule) {
				grown = append(grown, rule)
			}
		}
		if len(grown) > len(recorded) {
			if err := writeRulesRecord(s.UserSettings, grown); err != nil {
				return err
			}
			restoreRecord = func() error {
				if recorded == nil {
					return os.Remove(s.UserSettings + rulesRecordSuffix)
				}
				return writeRulesRecord(s.UserSettings, recorded)
			}
		}
		if err := file.setAllowRules(append(allow, missing...)); err != nil {
			return err
		}
	}
	_, backup, err := file.save()
	if err != nil {
		return errors.Join(err, restoreRecord())
	}
	if bytes.Equal(hooksBefore, hooksAfter) {
		report.same("user hooks", "none of the CEO's in "+s.UserSettings)
	} else {
		report.change("user hooks", "removed the CEO hooks an older build wrote into "+s.UserSettings)
	}
	report.detail("the CEO's terminal starts with its hooks, so no other Claude Code session runs them")
	if len(missing) > 0 {
		report.change("permissions", fmt.Sprintf("added %d Command Center allow rules to %s: %s", len(missing), s.UserSettings, strings.Join(missing, ", ")))
		report.detail("so Claude Code's auto mode lets the CEO file questions, run items, reviews, presentations, documents and credential requests for the Overlord")
	} else {
		report.same("permissions", fmt.Sprintf("the %d Command Center allow rules are already in %s", len(PermissionRules()), s.UserSettings))
	}
	if backup != "" {
		report.detail("backed up the previous file to " + backup)
	}
	report.detail(fmt.Sprintf("left %d hook(s) that are not the CEO's exactly as they were", foreign))
	return nil
}

// removeUserSettings takes the CEO hooks and the allow rules goblins install
// recorded adding out of the user's Claude Code settings in one write, and
// then the record. A rule the adopter wrote stays, even one install would
// have added.
func (s Service) removeUserSettings(report *reporter) error {
	file, err := loadSettings(s.UserSettings)
	if err != nil {
		return err
	}
	hooksBefore, err := json.Marshal(file.values["hooks"])
	if err != nil {
		return err
	}
	if err := file.pruneCEOHooks(); err != nil {
		return err
	}
	hooksAfter, err := json.Marshal(file.values["hooks"])
	if err != nil {
		return err
	}
	recorded, err := readRulesRecord(s.UserSettings)
	if err != nil {
		return err
	}
	// Only a recorded rule is removed, so with none recorded the permissions
	// block is not read at all.
	removed := 0
	if len(recorded) > 0 {
		allow, err := file.allowRules()
		if err != nil {
			return err
		}
		kept := slices.DeleteFunc(slices.Clone(allow), func(rule string) bool { return slices.Contains(recorded, rule) })
		if removed = len(allow) - len(kept); removed > 0 {
			if err := file.setAllowRules(kept); err != nil {
				return err
			}
		}
	}
	_, backup, err := file.save()
	if err != nil {
		return err
	}
	if err := os.Remove(s.UserSettings + rulesRecordSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("install: remove the record of the rules added to %s: %w", s.UserSettings, err)
	}
	hooksChanged := !bytes.Equal(hooksBefore, hooksAfter)
	if hooksChanged {
		report.change("user hooks", "removed the CEO hooks from "+s.UserSettings)
	} else {
		report.same("user hooks", "none of the CEO's in "+s.UserSettings)
	}
	if removed > 0 {
		report.change("permissions", fmt.Sprintf("removed the %d Command Center allow rules goblins install added to %s, keeping the rest", removed, s.UserSettings))
	} else {
		report.same("permissions", "none of the Command Center allow rules goblins install added are in "+s.UserSettings)
	}
	if backup != "" {
		report.detail("backed up the previous file to " + backup)
	}
	if hooksChanged || removed > 0 {
		report.detail(fmt.Sprintf("left %d hook(s) that are not the CEO's exactly as they were", file.foreignHookCount()))
	}
	return nil
}

// clearRepoHooks drops the checkout's own hooks block. The CEO's terminal
// starts with its hooks, so a block here fires each of them twice in the
// CEO's own session, two session digests and two wake handlers, and once in
// every other session opened in the checkout. The permissions block and
// every other key in that file are left exactly as they are.
func (s Service) clearRepoHooks(report *reporter) error {
	if _, err := os.Stat(s.RepoSettings); err != nil {
		report.same("repo hooks", "no "+s.RepoSettings)
		return nil
	}
	file, err := loadSettings(s.RepoSettings)
	if err != nil {
		return err
	}
	if _, present := file.values["hooks"]; !present {
		report.same("repo hooks", "already absent from "+s.RepoSettings)
		return nil
	}
	delete(file.values, "hooks")
	changed, backup, err := file.save()
	if err != nil {
		return err
	}
	if !changed {
		report.same("repo hooks", "already absent from "+s.RepoSettings)
		return nil
	}
	report.change("repo hooks", "removed the duplicate hooks block from "+s.RepoSettings)
	if backup != "" {
		report.detail("backed up the previous file to " + backup)
	}
	return nil
}

// UserSettingsPath resolves the Claude Code user settings file the way
// Claude Code does: CLAUDE_CONFIG_DIR when it is set, ~/.claude otherwise.
func UserSettingsPath() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("install: resolve the home directory: %w", err)
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// reporter prints one aligned line per step, so the output says what changed
// and what was deliberately left alone, and remembers whether anything
// changed at all.
type reporter struct {
	out        io.Writer
	changed    bool
	envChanged bool
}

func (r *reporter) change(step, detail string) {
	r.changed = true
	fmt.Fprintf(r.out, "  %-11s changed   %s\n", step, detail)
}

func (r *reporter) same(step, detail string) {
	fmt.Fprintf(r.out, "  %-11s unchanged %s\n", step, detail)
}

func (r *reporter) detail(detail string) {
	fmt.Fprintf(r.out, "  %-11s           %s\n", "", detail)
}
