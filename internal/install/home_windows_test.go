//go:build windows

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	codegoblins "github.com/fpresta0607/code-goblins"
)

// An install that updates a home while its old build still runs, such as the
// supervisor the one-line install opens the board with, moves that copy
// aside instead of failing to overwrite it, says the old build still runs,
// and removes the copy on a later install once nothing runs it.
func TestInstallReplacesAHomeBuildThatIsStillRunning(t *testing.T) {
	f := installedFixture(t, nil, codegoblins.Contract, codegoblins.Policy)
	f.install()
	// A running goblins.exe: ping, copied under that name, runs long enough
	// and needs no console.
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	running := filepath.Join(f.bin, "goblins.exe")
	if err := os.WriteFile(running, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(running, "-n", "120", "127.0.0.1")
	old.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = old.Wait()
		close(exited)
	}()
	stop := func() {
		_ = old.Process.Kill()
		<-exited
	}
	t.Cleanup(stop)
	writeFile(t, f.service.Binary, "build 2")

	output := f.install()

	for _, name := range []string{"goblins.exe"} {
		if got := readFile(t, filepath.Join(f.bin, name)); got != "build 2" {
			t.Errorf("%s = %q, want the new build", name, got)
		}
	}
	aside, err := filepath.Glob(filepath.Join(f.bin, "*.old"))
	if err != nil {
		t.Fatal(err)
	}
	if len(aside) != 1 || !strings.HasPrefix(filepath.Base(aside[0]), "goblins.exe.") || readFile(t, aside[0]) != string(ping) {
		t.Fatalf("copies moved aside = %v, want only the goblins.exe still running", aside)
	}
	if !strings.Contains(output, "the previous build still runs") {
		t.Errorf("the install does not say the old build still runs:\n%s", output)
	}

	stop()
	output = f.install()

	if left, _ := filepath.Glob(filepath.Join(f.bin, "*.old")); len(left) != 0 {
		t.Errorf("copies left once nothing runs them: %v", left)
	}
	if strings.Contains(output, "the previous build still runs") {
		t.Errorf("the install says an old build still runs once none does:\n%s", output)
	}
}

// A copy an older install moved aside at the home's root that something still
// runs cannot be removed, so the install moves it into bin, named for its
// program alone, as any copy moved aside is. Named again on top of its old
// name it once stayed in bin for good: the pass that removes old copies once
// nothing runs them did not know the name. A later install removes it once
// nothing runs it.
func TestARootCopyStillRunningMovesIntoBinUnderItsProgramsName(t *testing.T) {
	// Arrange: a running copy at the root, ping under the name an older
	// install gave a copy it moved aside.
	f := installedFixture(t, nil, codegoblins.Contract, codegoblins.Policy)
	f.install()
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	running := filepath.Join(f.root, "goblins.exe.ZWLFUCC5NGUANWZOS4MPE2XO2L.old")
	if err := os.WriteFile(running, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(running, "-n", "120", "127.0.0.1")
	old.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = old.Wait()
		close(exited)
	}()
	stop := func() {
		_ = old.Process.Kill()
		<-exited
	}
	t.Cleanup(stop)

	// Act
	output := f.install()

	// Assert
	moved, err := filepath.Glob(filepath.Join(f.bin, "goblins.exe.*.old"))
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || !regexp.MustCompile(`^goblins\.exe\.[A-Za-z0-9]+\.old$`).MatchString(filepath.Base(moved[0])) || readFile(t, moved[0]) != string(ping) {
		t.Fatalf("copies moved into bin = %v, want the running copy alone, named goblins.exe.<text>.old:\n%s", moved, output)
	}
	if _, err := os.Stat(running); !os.IsNotExist(err) {
		t.Errorf("the running copy is still at the home's root: %v", err)
	}

	stop()
	f.install()

	if left, _ := filepath.Glob(filepath.Join(f.bin, "goblins.exe.*.old")); len(left) != 0 {
		t.Errorf("copies left once nothing runs them: %v", left)
	}
}

// An install that brings a new desktop window while the old one is open moves
// the open copy aside as it does a running binary, says the previous window
// still runs, and removes the copy on a later install once it is closed.
func TestInstallReplacesADesktopWindowThatIsStillOpen(t *testing.T) {
	f := installedFixture(t, nil, codegoblins.Contract, codegoblins.Policy)
	beside := filepath.Join(filepath.Dir(f.service.Binary), "goblins-window.exe")
	writeFile(t, beside, "window 1")
	f.install()
	// An open goblins-window.exe: ping, copied under that name.
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	open := filepath.Join(f.bin, "goblins-window.exe")
	if err := os.WriteFile(open, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(open, "-n", "120", "127.0.0.1")
	old.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = old.Wait()
		close(exited)
	}()
	stop := func() {
		_ = old.Process.Kill()
		<-exited
	}
	t.Cleanup(stop)
	writeFile(t, beside, "window 2")

	output := f.install()

	if got := readFile(t, open); got != "window 2" {
		t.Errorf("goblins-window.exe = %q, want the new window", got)
	}
	aside, err := filepath.Glob(filepath.Join(f.bin, "*.old"))
	if err != nil {
		t.Fatal(err)
	}
	if len(aside) != 1 || !strings.HasPrefix(filepath.Base(aside[0]), "goblins-window.exe.") || readFile(t, aside[0]) != string(ping) {
		t.Fatalf("copies moved aside = %v, want only the open goblins-window.exe", aside)
	}
	// The open window moves onto the new program by itself once it is in the tray,
	// so nothing about it is left for the Overlord to do.
	if !strings.Contains(output, "the previous window still runs and moves onto this one by itself once it is in the tray") || strings.Contains(output, "quit it from its tray icon") {
		t.Errorf("the install does not say the previous window moves by itself:\n%s", output)
	}

	stop()
	f.install()

	if left, _ := filepath.Glob(filepath.Join(f.bin, "*.old")); len(left) != 0 {
		t.Errorf("copies left once the window is closed: %v", left)
	}
}

// An earlier copy of the desktop window that is open cannot be removed, so
// the install names it and leaves it, and a later install removes it once it
// is closed.
func TestInstallLeavesAnEarlierWindowThatIsStillOpen(t *testing.T) {
	// Arrange
	f := installedFixture(t, nil, codegoblins.Contract, codegoblins.Policy)
	earlier := earlierWindow(t, f)
	// An open goblins-window.exe: ping, copied under that name.
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	open := filepath.Join(earlier, "goblins-window.exe")
	if err := os.WriteFile(open, ping, 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command(open, "-n", "120", "127.0.0.1")
	old.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = old.Wait()
		close(exited)
	}()
	stop := func() {
		_ = old.Process.Kill()
		<-exited
	}
	t.Cleanup(stop)

	// Act
	output := f.install()

	// Assert
	if got := readFile(t, open); got != string(ping) {
		t.Errorf("the open window's program was changed")
	}
	if got := readFile(t, filepath.Join(earlier, "goblins-window.png")); got != "picture" {
		t.Errorf("the open window's picture = %q, want it as it was", got)
	}
	if !strings.Contains(output, open+" is still open") || !strings.Contains(output, "quit it from its tray icon") {
		t.Errorf("the install does not say the earlier window is still open and how to end it:\n%s", output)
	}

	stop()
	f.install()

	if _, err := os.Stat(earlier); !os.IsNotExist(err) {
		t.Errorf("the earlier copy's folder is still there once the window is closed: %v", err)
	}
}

func TestInstallDoesNotDuplicateAPathEntryWrittenWithVariables(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOBLINS_TEST_TOOLS", dir)
	f := newFixture(t, adopterSettings, map[string]string{"Path": `C:\Windows;%GOBLINS_TEST_TOOLS%\code-goblins\bin`})
	f.service.Root = filepath.Join(dir, "code-goblins")
	f.install()

	if got, want := f.env.values["Path"], `C:\Windows;%GOBLINS_TEST_TOOLS%\code-goblins\bin`; got != want {
		t.Errorf("PATH = %q, want it untouched at %q", got, want)
	}
}

// An engine a running board still has loaded cannot be removed, so the
// uninstall refuses with nothing changed and the engine whole, and says to
// quit Code Goblins first.
func TestUninstallRefusesWithNothingChangedWhileDictationsEngineIsInUse(t *testing.T) {
	// Arrange
	f := newFixture(t, adopterSettings, nil)
	f.install()
	engine := filepath.Join(f.root, "caches", "voice", "engine-1.0", "engine.dll")
	if err := os.MkdirAll(filepath.Dir(engine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine, []byte("loaded"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := os.Open(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.Close()

	// Act
	var out strings.Builder
	err = f.service.Uninstall(&out)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "goblins stop") {
		t.Fatalf("Uninstall = %v, want a refusal that says to quit Code Goblins\n%s", err, out.String())
	}
	if _, err := os.Stat(engine); err != nil {
		t.Errorf("the engine in use was not left whole: %v", err)
	}
	if f.env.values["GOBLINS_HOME"] != f.root {
		t.Errorf("GOBLINS_HOME = %q after the refusal, want it kept as %q", f.env.values["GOBLINS_HOME"], f.root)
	}
	if left, _ := filepath.Glob(filepath.Join(f.root, "caches", "voice-removed-*")); len(left) != 0 {
		t.Errorf("the refusal left %v", left)
	}
}

// A record that cannot be written stops the install before the settings
// change, so no rule is ever added that the uninstall would not find.
func TestInstallThatCannotRecordTheRulesAddsNone(t *testing.T) {
	// Arrange: a record the install reads but cannot replace.
	f := newFixture(t, adopterSettings, nil)
	record := f.user + rulesRecordSuffix
	writeFile(t, record, "[]")
	if err := os.Chmod(record, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(record, 0o644) })

	// Act
	var out strings.Builder
	err := f.service.Install(&out)

	// Assert
	if err == nil {
		t.Fatalf("install succeeded with nowhere to record the rules it adds:\n%s", out.String())
	}
	if got := readFile(t, f.user); got != adopterSettings {
		t.Errorf("the settings changed although the rules could not be recorded:\n%s", got)
	}
}
