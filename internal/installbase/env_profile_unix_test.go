//go:build !windows

package installbase

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// profileStore is a store in a user folder of the test's own, whose .profile
// holds a line of the user's.
func profileStore(t *testing.T) (profileEnvStore, string) {
	t.Helper()
	user := t.TempDir()
	if err := os.WriteFile(filepath.Join(user, ".profile"), []byte("export EDITOR=vi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return newProfileEnvStore(filepath.Join(user, ".config", "code-goblins"), user, "/bin/sh"), user
}

// zsh reads .zprofile and never .profile, so a user whose login shell is zsh
// gets the line in a .zprofile the store makes.
func TestAZshUserGetsTheLineInAZprofile(t *testing.T) {
	// Arrange
	user := t.TempDir()
	store := newProfileEnvStore(filepath.Join(user, ".config", "code-goblins"), user, "/usr/bin/zsh")

	// Act
	err := store.Set(HomeVariable, "/srv/home")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if zprofile, _ := os.ReadFile(filepath.Join(user, ".zprofile")); !strings.Contains(string(zprofile), profileMark) {
		t.Errorf(".zprofile lacks the line that runs the script:\n%s", zprofile)
	}
}

// loginShell is what a login shell started in user sees of name, and its
// PATH, starting from a PATH of /usr/bin.
func loginShell(t *testing.T, user, name string) (string, string) {
	t.Helper()
	command := exec.Command("sh", "-c", `. "$HOME/.profile"; printf '%s\n%s' "$`+name+`" "$PATH"`)
	command.Env = []string{"HOME=" + user, "PATH=/usr/bin"}
	output, err := command.Output()
	if err != nil {
		t.Fatalf("a login shell reading %s/.profile: %v", user, err)
	}
	value, path, _ := strings.Cut(string(output), "\n")
	return value, path
}

// A shell started after a broadcast has the variables, PATH's entries before
// the PATH it had, however a value is quoted.
func TestALoginShellHasTheVariablesTheStoreBroadcast(t *testing.T) {
	// Arrange
	store, user := profileStore(t)
	home := filepath.Join(user, "it's a home")
	if err := store.Set(HomeVariable, home); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("PATH", filepath.Join(home, "bin")); err != nil {
		t.Fatal(err)
	}

	// Act
	err := store.Broadcast()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	value, path := loginShell(t, user, HomeVariable)
	if value != home || path != filepath.Join(home, "bin")+":/usr/bin" {
		t.Errorf("a login shell has %s=%q and PATH=%q, want %q and the home's bin before /usr/bin", HomeVariable, value, path, home)
	}
	if profile, _ := os.ReadFile(filepath.Join(user, ".profile")); !strings.HasPrefix(string(profile), "export EDITOR=vi\n") {
		t.Errorf("the user's own lines are gone from .profile:\n%s", profile)
	}
}

// A PATH the uninstall emptied, or one with an empty entry, puts no empty
// entry on the shell's PATH, which would run programs from whatever folder
// the shell is in.
func TestAPATHWithEmptyEntriesPutsNoFolderOnTheShellsPATH(t *testing.T) {
	for _, test := range []struct {
		name, value, want string
	}{
		{"emptied", "", "/usr/bin"},
		{"with an empty entry", "::/opt/tools:", "/opt/tools:/usr/bin"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, user := profileStore(t)
			if err := store.Set(HomeVariable, "/srv/home"); err != nil {
				t.Fatal(err)
			}
			if err := store.Set("PATH", test.value); err != nil {
				t.Fatal(err)
			}

			// Act
			err := store.Broadcast()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if _, path := loginShell(t, user, HomeVariable); path != test.want {
				t.Errorf("a login shell has PATH=%q, want %q", path, test.want)
			}
		})
	}
}

// A variable set, as goblins serve sets the projects root, reaches a shell
// started after it without a broadcast, which only an install makes.
func TestAVariableSetReachesTheNextShellWithoutABroadcast(t *testing.T) {
	// Arrange
	store, user := profileStore(t)

	// Act
	err := store.Set("GOBLINS_PROJECTS_ROOT", "/srv/projects")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := loginShell(t, user, "GOBLINS_PROJECTS_ROOT"); value != "/srv/projects" {
		t.Errorf("a login shell has GOBLINS_PROJECTS_ROOT=%q, want /srv/projects", value)
	}
}

// A .bash_profile that runs .profile, as many do, runs the script twice, and
// PATH still holds each of its entries once.
func TestAScriptRunTwiceAddsEachPATHEntryOnce(t *testing.T) {
	// Arrange
	store, user := profileStore(t)
	if err := os.WriteFile(filepath.Join(user, ".bash_profile"), []byte(". \"$HOME/.profile\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("PATH", "/srv/home/bin:/srv/tools"); err != nil {
		t.Fatal(err)
	}

	// Act
	err := store.Broadcast()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("sh", "-c", `. "$HOME/.bash_profile"; printf '%s' "$PATH"`)
	command.Env = []string{"HOME=" + user, "PATH=/usr/bin"}
	path, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(path) != "/srv/home/bin:/srv/tools:/usr/bin" {
		t.Errorf("PATH = %q, want each entry once before /usr/bin", path)
	}
}

func TestBroadcastingAgainAddsNoSecondLine(t *testing.T) {
	// Arrange
	store, user := profileStore(t)
	if err := store.Set(HomeVariable, "/srv/home"); err != nil {
		t.Fatal(err)
	}
	if err := store.Broadcast(); err != nil {
		t.Fatal(err)
	}

	// Act
	err := store.Broadcast()

	// Assert
	profile, _ := os.ReadFile(filepath.Join(user, ".profile"))
	if err != nil || strings.Count(string(profile), profileMark) != 1 {
		t.Errorf("after two broadcasts (%v) .profile is:\n%s", err, profile)
	}
}

// Once no variable is kept, or only a PATH the uninstall emptied, the script
// and its lines go and the user's own lines stay; a profile the user's shell
// reads in place of .profile gets the line too, and one that is not there is
// not made.
func TestAStoreWithNoVariablesLeftTakesItsLinesOut(t *testing.T) {
	for _, test := range []struct {
		name  string
		empty func(profileEnvStore) error
	}{
		{"the last unset", func(store profileEnvStore) error { return store.Unset("PATH") }},
		{"PATH emptied", func(store profileEnvStore) error { return store.Set("PATH", "") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, user := profileStore(t)
			bashProfile := filepath.Join(user, ".bash_profile")
			if err := os.WriteFile(bashProfile, []byte("# mine\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := store.Set(HomeVariable, "/srv/home"); err != nil {
				t.Fatal(err)
			}
			if err := store.Set("PATH", "/srv/home/bin"); err != nil {
				t.Fatal(err)
			}
			if err := store.Broadcast(); err != nil {
				t.Fatal(err)
			}
			if bash, _ := os.ReadFile(bashProfile); !strings.Contains(string(bash), profileMark) {
				t.Fatalf(".bash_profile, which bash reads in place of .profile, lacks the line:\n%s", bash)
			}
			if _, err := os.Stat(filepath.Join(user, ".zprofile")); !os.IsNotExist(err) {
				t.Fatalf("a .zprofile the user did not have was made: %v", err)
			}

			// Act
			if err := store.Unset(HomeVariable); err != nil {
				t.Fatal(err)
			}
			if err := test.empty(store); err != nil {
				t.Fatal(err)
			}
			err := store.Broadcast()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			profile, _ := os.ReadFile(filepath.Join(user, ".profile"))
			bash, _ := os.ReadFile(bashProfile)
			if string(profile) != "export EDITOR=vi\n" || string(bash) != "# mine\n" {
				t.Errorf("after the last variable went, .profile is %q and .bash_profile %q, want the user's own lines alone", profile, bash)
			}
			if _, err := os.Stat(store.script); !os.IsNotExist(err) {
				t.Errorf("the script is still there: %v", err)
			}
		})
	}
}
