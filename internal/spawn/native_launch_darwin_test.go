package spawn

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// noLoginSources is a login with no temporary folder of its own.
func noLoginSources(t *testing.T) loginSources {
	t.Helper()
	return loginSources{}
}

func TestParseUserRecordReadsNameHomeAndShell(t *testing.T) {
	// Oracle: dscacheutil(1) prints a record as name: value lines, and a
	// blank line between records.
	harbor := "name: harbor\npassword: ********\nuid: 501\ngid: 20\ndir: /Users/harbor\nshell: /bin/zsh\ngecos: Harbor\n\n"
	tests := []struct {
		name    string
		record  string
		want    account
		isValid bool
	}{
		{"a record", harbor, account{Name: "harbor", Home: "/Users/harbor", Shell: "/bin/zsh"}, true},
		{"the first of two records", harbor + "name: other\ndir: /Users/other\nshell: /bin/bash\n", account{Name: "harbor", Home: "/Users/harbor", Shell: "/bin/zsh"}, true},
		{"no shell", "name: harbor\ndir: /Users/harbor\n", account{}, false},
		{"a relative home", "name: harbor\ndir: harbor\nshell: /bin/zsh\n", account{}, false},
		{"no name", "dir: /Users/harbor\nshell: /bin/zsh\n", account{}, false},
		{"nothing", "", account{}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got, err := parseUserRecord(test.record)

			// Assert
			if (err == nil) != test.isValid || got != test.want {
				t.Errorf("parseUserRecord(%q) = %+v, %v; want %+v, valid %t", test.record, got, err, test.want, test.isValid)
			}
		})
	}
}

func TestSeedEnvironmentIsTheAccountLaunchdsPathAndTheTemporaryFolder(t *testing.T) {
	// Arrange: a folder of locales holding en_US.UTF-8 and en_GB.UTF-8 only,
	// as /usr/share/locale holds no en_DE, zh-Hans_CN or en.
	user := account{Name: "harbor", Home: "/Users/harbor", Shell: "/bin/zsh"}
	locales := t.TempDir()
	for _, locale := range []string{"en_US.UTF-8", "en_GB.UTF-8"} {
		if err := os.Mkdir(filepath.Join(locales, locale), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name    string
		sources loginSources
		want    []string
	}{
		{"with a temporary folder", loginSources{TempDir: "/var/folders/xy/abc/T/"}, []string{"HOME=/Users/harbor", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "TMPDIR=/var/folders/xy/abc/T/", "USER=harbor"}},
		{"with a locale", loginSources{Locale: "en_US", LocaleFolder: locales}, []string{"HOME=/Users/harbor", "LANG=en_US.UTF-8", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
		{"with a locale's modifiers", loginSources{Locale: "en_GB@currency=EUR", LocaleFolder: locales}, []string{"HOME=/Users/harbor", "LANG=en_GB.UTF-8", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
		{"with a language and region macOS has no locale for", loginSources{Locale: "en_DE", LocaleFolder: locales}, []string{"HOME=/Users/harbor", "LC_CTYPE=UTF-8", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
		{"with a script's locale", loginSources{Locale: "zh-Hans_CN", LocaleFolder: locales}, []string{"HOME=/Users/harbor", "LC_CTYPE=UTF-8", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
		{"with a language alone", loginSources{Locale: "en", LocaleFolder: locales}, []string{"HOME=/Users/harbor", "LC_CTYPE=UTF-8", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
		{"with an agent socket", loginSources{AgentSocket: "/private/tmp/com.apple.launchd.abc/Listeners"}, []string{"HOME=/Users/harbor", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "SSH_AUTH_SOCK=/private/tmp/com.apple.launchd.abc/Listeners", "USER=harbor"}},
		{"without any", loginSources{}, []string{"HOME=/Users/harbor", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			env, err := seedEnvironment(user, test.sources, time.Minute)

			// Assert
			if err != nil || !slices.Equal(env, test.want) {
				t.Errorf("seedEnvironment = %q, %v; want %q", env, err, test.want)
			}
		})
	}
}

func TestSeedEnvironmentFailsAFolderOfLocalesItCannotRead(t *testing.T) {
	// Arrange: a file where the folder of locales should be.
	locales := filepath.Join(t.TempDir(), "locale")
	writeFileWithFolders(t, locales, "", 0o644)
	user := account{Name: "harbor", Home: "/Users/harbor", Shell: "/bin/zsh"}

	// Act
	env, err := seedEnvironment(user, loginSources{Locale: "en_US", LocaleFolder: locales}, time.Minute)

	// Assert
	if err == nil {
		t.Fatalf("seedEnvironment = %q with no folder of locales, want an error", env)
	}
}

// standInCommands puts on PATH, alone, a getconf, defaults and launchctl,
// each of which prints what its body does when handed the arguments the
// login reads it with, and exits 2 otherwise, and is that PATH's folder.
func standInCommands(t *testing.T, getconf, defaults, launchctl string) string {
	t.Helper()
	bin := t.TempDir()
	for _, command := range []struct{ name, args, body string }{
		{"getconf", "DARWIN_USER_TEMP_DIR", getconf},
		{"defaults", "read -g AppleLocale", defaults},
		{"launchctl", "getenv SSH_AUTH_SOCK", launchctl},
	} {
		script := "#!/bin/sh\n[ \"$*\" = \"" + command.args + "\" ] || exit 2\n" + command.body + "\n"
		writeFileWithFolders(t, filepath.Join(bin, command.name), script, 0o755)
	}
	t.Setenv("PATH", bin)
	return bin
}

func TestReadLoginSourcesReadsTheTemporaryFolderLocaleAndAgentSocket(t *testing.T) {
	// Oracle: getconf prints the folder with a newline, defaults(1) prints a
	// preference and exits 1 for one never set, and launchctl getenv prints a
	// variable launchd holds and nothing for one it does not.
	tests := []struct {
		name                         string
		getconf, defaults, launchctl string
		want                         loginSources
	}{
		{"all three", "echo /var/folders/xy/abc/T/", "echo en_GB@currency=EUR", "echo /private/tmp/com.apple.launchd.abc/Listeners", loginSources{TempDir: "/var/folders/xy/abc/T/", Locale: "en_GB@currency=EUR", LocaleFolder: "/usr/share/locale", AgentSocket: "/private/tmp/com.apple.launchd.abc/Listeners"}},
		{"no locale and no agent", "echo /var/folders/xy/abc/T/", "echo 'does not exist' >&2; exit 1", "", loginSources{TempDir: "/var/folders/xy/abc/T/", LocaleFolder: "/usr/share/locale"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			standInCommands(t, test.getconf, test.defaults, test.launchctl)

			// Act
			got, err := readLoginSources(context.Background())

			// Assert
			if err != nil || got != test.want {
				t.Errorf("readLoginSources = %+v, %v; want %+v", got, err, test.want)
			}
		})
	}
}

func TestReadLoginSourcesFailsWithoutATemporaryFolder(t *testing.T) {
	// Arrange
	standInCommands(t, "exit 1", "echo en_US", "")

	// Act
	_, err := readLoginSources(context.Background())

	// Assert
	if err == nil {
		t.Fatal("a getconf that failed gave login sources")
	}
}

func TestUserEnvironmentIsThisUsersAccountTemporaryFolderLocaleAndAgent(t *testing.T) {
	// Arrange: the oracles are getpwuid through Directory Services, not
	// dscacheutil, the temporary folder launchd gave this test's process, and
	// the locale and agent socket stand-ins for defaults and launchctl print,
	// with en_US.UTF-8 a locale every Mac has. dscacheutil and getconf are
	// the real ones.
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	temp := os.Getenv("TMPDIR")
	if temp == "" {
		t.Fatal("this test's process has no TMPDIR from launchd")
	}
	socket := "/private/tmp/com.apple.launchd.harbor/Listeners"
	bin := standInCommands(t, `exec /usr/bin/getconf "$@"`, "echo en_US@rg=gbzzzz", "echo "+socket)
	writeFileWithFolders(t, filepath.Join(bin, "dscacheutil"), "#!/bin/sh\nexec /usr/bin/dscacheutil \"$@\"\n", 0o755)

	// Act
	env, err := UserEnvironment()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HOME=" + current.HomeDir, "USER=" + current.Username, "LOGNAME=" + current.Username, "TMPDIR=" + temp, "LANG=en_US.UTF-8", "SSH_AUTH_SOCK=" + socket} {
		if !slices.Contains(env, want) {
			t.Errorf("environment %q lacks %s", env, want)
		}
	}
}

func TestUserEnvironmentTakesTheLocaleFromTheUsersPreferenceAlone(t *testing.T) {
	// The runner's own bash profile exports LANG, so this login's shell reads
	// no profile: what it prints of the locale is only what the seed gave it.
	// Oracle: /usr/share/locale on every Mac holds en_US.UTF-8 and no en_DE.
	tests := []struct {
		name, locale string
		want         []string
	}{
		{"a locale macOS has", "en_US@rg=gbzzzz", []string{"LANG=en_US.UTF-8"}},
		{"a language and region macOS has no locale for", "en_DE", []string{"LC_CTYPE=UTF-8"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			login := fakeShell(t, "zsh", "")
			bin := standInCommands(t, "echo /var/folders/xy/abc/T/", "echo "+test.locale, "")
			record := "name: " + login.Name + "\ndir: " + login.Home + "\nshell: " + login.Shell + "\n"
			writeFileWithFolders(t, filepath.Join(bin, "dscacheutil"), "#!/bin/sh\nprintf '%s' '"+record+"'\n", 0o755)

			// Act
			env, err := UserEnvironment()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var locale []string
			for _, entry := range env {
				if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_") {
					locale = append(locale, entry)
				}
			}
			if !slices.Equal(locale, test.want) {
				t.Errorf("the locale of environment %q is %q, want %q", env, locale, test.want)
			}
		})
	}
}
