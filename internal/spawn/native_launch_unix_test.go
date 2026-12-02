//go:build linux || darwin

package spawn

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/harness"
)

// fakeShell writes a login shell named name whose body runs before the
// command it is handed, and the account whose passwd entry names it.
func fakeShell(t *testing.T, name, body string) account {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(dir, name)
	script := "#!/bin/sh\n" + body + "\nshift 3\nexec /bin/sh -c \"$1\"\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return account{Name: "harbor", Home: home, Shell: shell}
}

// writeFileWithFolders writes text to a file at path, created with its folders, with
// mode.
func writeFileWithFolders(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// entryNames is the names env's entries set.
func entryNames(env []string) []string {
	names := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	return names
}

func TestLoginEnvironmentKeepsOnlyWhatTheShellPrintsAfterTheMarker(t *testing.T) {
	// Arrange: a profile that prints NULs and entries before the shell runs
	// the command, writes to standard error, and sets a variable of its own.
	t.Setenv("GOBLINS_PARENT_ONLY", "inherited")
	user := fakeShell(t, "bash", `printf 'banner\0NOISE=1\0'
echo 'Welcome back'
echo 'rc warning' >&2
export FROM_PROFILE=yes
cd /`)

	// Act
	env, err := loginEnvironment(user, noLoginSources(t), 2*time.Minute)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HOME=" + user.Home, "USER=harbor", "LOGNAME=harbor", "SHELL=" + user.Shell, "FROM_PROFILE=yes"} {
		if !slices.Contains(env, want) {
			t.Errorf("environment %q lacks %s", env, want)
		}
	}
	names := entryNames(env)
	for _, unwanted := range []string{"NOISE", "banner", "GOBLINS_PARENT_ONLY", "GOBLINS_TREE", "PWD", "OLDPWD", "SHLVL", "_"} {
		if slices.Contains(names, unwanted) {
			t.Errorf("environment %q holds %s", env, unwanted)
		}
	}
}

func TestLoginEnvironmentFailsAShellThatDoesNotPrint(t *testing.T) {
	// Arrange
	user := fakeShell(t, "zsh", "exec sleep 600")
	start := time.Now()

	// Act
	_, err := loginEnvironment(user, noLoginSources(t), 500*time.Millisecond)

	// Assert
	if err == nil {
		t.Fatal("a shell that never printed gave an environment")
	}
	for _, want := range []string{user.Shell, "within 500ms", "~/.zshrc"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("the hung shell held the spawn %s", took)
	}
}

func TestLoginEnvironmentFailsAShellThatExitsNonZero(t *testing.T) {
	// Arrange
	user := fakeShell(t, "bash", "echo 'bad line in profile' >&2\nexit 3")

	// Act
	_, err := loginEnvironment(user, noLoginSources(t), 2*time.Minute)

	// Assert
	if err == nil {
		t.Fatal("a shell that exited 3 gave an environment")
	}
	for _, want := range []string{user.Shell, "exited 3", "bad line in profile", "~/.bashrc"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestLoginEnvironmentFailsAShellThatPrintsNoEnvironment(t *testing.T) {
	// Arrange: the shell exits 0 before it runs the command.
	user := fakeShell(t, "fish", "printf 'A=1\\0'\nexit 0")

	// Act
	_, err := loginEnvironment(user, noLoginSources(t), 2*time.Minute)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "printed no environment") || !strings.Contains(err.Error(), "config.fish") {
		t.Fatalf("error = %v, want one saying the shell printed no environment and naming config.fish", err)
	}
}

func TestGoblinProgramStartsTheRealHarnessOnlyForTheUsersHome(t *testing.T) {
	// Arrange: a claude script first on PATH, outside the home.
	userHome := t.TempDir()
	root := filepath.Join(userHome, ".local", "share", "code-goblins")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	writeFileWithFolders(t, claude, "#!/bin/sh\nexit 0\n", 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(RealHarnessVariable, "")
	service := Service{HomeRoot: root}
	launch := harness.Launch{Args: []string{"--resume", "abc"}}

	// Act
	program, err := service.goblinProgram(harness.Claude, launch, []string{"HOME=" + userHome})
	_, otherErr := service.goblinProgram(harness.Claude, launch, []string{"HOME=" + t.TempDir()})

	// Assert
	if want := []string{claude, "--resume", "abc"}; err != nil || !slices.Equal(program, want) {
		t.Errorf("goblinProgram for the user's home = %q, %v; want %q", program, err, want)
	}
	if otherErr == nil || !strings.Contains(otherErr.Error(), "not the home the user's environment names") {
		t.Errorf("goblinProgram for another home: error = %v, want a refusal", otherErr)
	}
}

func TestNativeProgramStartsAScriptAsItself(t *testing.T) {
	// Arrange
	bin := t.TempDir()
	tool := filepath.Join(bin, "harbor-tool")
	writeFileWithFolders(t, tool, "#!/bin/sh\nexit 0\n", 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Act
	program, err := NativeProgram("harbor-tool", "--version")

	// Assert
	if want := []string{tool, "--version"}; err != nil || !slices.Equal(program, want) {
		t.Fatalf("NativeProgram = %q, %v; want %q", program, err, want)
	}
}

func TestUsersHomeIsTheHomeTheUsersEnvironmentNames(t *testing.T) {
	tests := []struct {
		userEnv []string
		want    string
	}{
		{[]string{"GOBLINS_HOME=/srv/goblins", "HOME=/home/harbor"}, "/srv/goblins"},
		{[]string{"XDG_DATA_HOME=/data/harbor", "HOME=/home/harbor"}, "/data/harbor/code-goblins"},
		{[]string{"XDG_DATA_HOME=relative", "HOME=/home/harbor"}, "/home/harbor/.local/share/code-goblins"},
		{[]string{"PATH=/usr/bin"}, ""},
	}
	t.Setenv("XDG_DATA_HOME", "/from/this/process")
	for _, test := range tests {
		if got := usersHome(test.userEnv); got != test.want {
			t.Errorf("usersHome(%q) = %q, want %q", test.userEnv, got, test.want)
		}
	}
}

func TestUserEnvironmentReadsThisUsersLogin(t *testing.T) {
	// Act
	env, err := UserEnvironment()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	names := entryNames(env)
	if !slices.Contains(names, "PATH") || !slices.Contains(names, "HOME") || slices.Contains(names, "GOBLINS_TREE") {
		t.Errorf("environment names %q, want PATH and HOME and no tree mark", names)
	}
}
