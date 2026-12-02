package spawn

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// noLoginSources is a login with no files to read and no user manager.
func noLoginSources(t *testing.T) loginSources {
	t.Helper()
	dir := t.TempDir()
	return loginSources{EnvironmentFile: filepath.Join(dir, "environment"), LocaleFile: filepath.Join(dir, "locale"), RuntimeDir: dir}
}

// managerLogin is a login whose environment file sets PATH to a folder
// holding a systemctl that runs body, before the system's own folders, and
// whose runtime folder holds the user manager's socket.
func managerLogin(t *testing.T, body string) loginSources {
	t.Helper()
	sources := noLoginSources(t)
	bin := filepath.Join(sources.RuntimeDir, "bin")
	writeFileWithFolders(t, filepath.Join(bin, "systemctl"), "#!/bin/sh\n"+body+"\n", 0o755)
	writeFileWithFolders(t, filepath.Join(sources.RuntimeDir, "systemd", "private"), "", 0o644)
	writeFileWithFolders(t, sources.EnvironmentFile, "PATH="+bin+":/usr/bin:/bin\n", 0o644)
	return sources
}

func TestParseEnvironmentFileReadsLinesAsPamEnvDoes(t *testing.T) {
	// Oracle: pam_env.conf(5) on /etc/environment: KEY=VAL lines, export
	// allowed, comments skipped, no expansion.
	tests := []struct {
		line string
		want map[string]string
	}{
		{"LANG=en_US.UTF-8", map[string]string{"LANG": "en_US.UTF-8"}},
		{"   ", map[string]string{}},
		{"# LANG=C", map[string]string{}},
		{"  #LANG=C", map[string]string{}},
		{"export http_proxy=http://proxy.example:3128", map[string]string{"http_proxy": "http://proxy.example:3128"}},
		{"NO_EQUALS", map[string]string{}},
		{"=value", map[string]string{}},
		{"BAD-NAME=1", map[string]string{}},
		{`DOUBLE="two words"`, map[string]string{"DOUBLE": "two words"}},
		{"SINGLE='one'", map[string]string{"SINGLE": "one"}},
		{`UNMATCHED="open`, map[string]string{"UNMATCHED": `"open`}},
		{`MIXED="a'`, map[string]string{"MIXED": `"a'`}},
		{`INNER=a"b"`, map[string]string{"INNER": `a"b"`}},
		{"LITERAL=$HOME/bin", map[string]string{"LITERAL": "$HOME/bin"}},
		{"EMPTY=", map[string]string{"EMPTY": ""}},
	}
	for _, test := range tests {
		// Arrange
		got := map[string]string{}

		// Act
		parseEnvironmentFile(test.line+"\n", got)

		// Assert
		if !maps.Equal(got, test.want) {
			t.Errorf("parseEnvironmentFile(%q) = %q, want %q", test.line, got, test.want)
		}
	}
}

func TestParseManagerEnvironmentDecodesDollarQuotes(t *testing.T) {
	// Oracle: bash's $'...' quoting, which systemctl show-environment writes
	// for a value with special characters.
	tests := []struct {
		line, want string
	}{
		{"PLAIN=/usr/bin", "/usr/bin"},
		{`SPACED=$'two words'`, "two words"},
		{`NEWLINE=$'a\nb'`, "a\nb"},
		{`TAB=$'a\tb'`, "a\tb"},
		{`QUOTE=$'it\'s'`, "it's"},
		{`BACKSLASH=$'C:\\path'`, `C:\path`},
		{`OCTAL=$'caf\303\251'`, "café"},
		{`DOLLAR=$'$HOME'`, "$HOME"},
		{`UNKNOWN=$'a\qb'`, `a\qb`},
	}
	for _, test := range tests {
		// Arrange
		got := map[string]string{}
		name, _, _ := strings.Cut(test.line, "=")

		// Act
		parseManagerEnvironment(test.line+"\n", got)

		// Assert
		if got[name] != test.want || len(got) != 1 {
			t.Errorf("parseManagerEnvironment(%q) = %q, want %s=%q", test.line, got, name, test.want)
		}
	}
}

func TestSeedEnvironmentWithoutFilesOrManagerIsThePasswdEntryAndSystemPath(t *testing.T) {
	// Arrange
	user := account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/bash"}

	// Act
	env, err := seedEnvironment(user, noLoginSources(t), 2*time.Minute)

	// Assert
	want := []string{"HOME=/home/harbor", "LOGNAME=harbor", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "SHELL=/bin/bash", "USER=harbor"}
	if err != nil || !slices.Equal(env, want) {
		t.Fatalf("seedEnvironment = %q, %v; want %q", env, err, want)
	}
}

func TestSeedEnvironmentFailsAFileItCannotRead(t *testing.T) {
	// Arrange: a folder where the environment file should be.
	sources := noLoginSources(t)
	if err := os.Mkdir(sources.EnvironmentFile, 0o755); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := seedEnvironment(account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/bash"}, sources, 2*time.Minute)

	// Assert
	if err == nil || !strings.Contains(err.Error(), sources.EnvironmentFile) {
		t.Fatalf("error = %v, want one naming %s", err, sources.EnvironmentFile)
	}
}

func TestLoginEnvironmentStartsFromTheLocaleAndEnvironmentFiles(t *testing.T) {
	// Arrange
	user := fakeShell(t, "bash", "")
	sources := noLoginSources(t)
	writeFileWithFolders(t, sources.EnvironmentFile, "# proxy for the office\nhttps_proxy=\"http://proxy.example:3128\"\n", 0o644)
	writeFileWithFolders(t, sources.LocaleFile, "LANG=en_US.UTF-8\n", 0o644)

	// Act
	env, err := loginEnvironment(user, sources, 2*time.Minute)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LANG=en_US.UTF-8", "https_proxy=http://proxy.example:3128"} {
		if !slices.Contains(env, want) {
			t.Errorf("environment %q lacks %s", env, want)
		}
	}
}

func TestLoginEnvironmentTakesEachSourceOverTheOneBefore(t *testing.T) {
	// Arrange
	user := fakeShell(t, "bash", "export ORDER_SHELL=shell")
	sources := managerLogin(t, `[ "$1 $2" = "--user show-environment" ] || exit 9
printf 'ORDER_MANAGER=manager\nORDER_SHELL=manager\nHOME=/elsewhere\nMANAGER_RUNTIME=%s\n' "$XDG_RUNTIME_DIR"`)
	pathLine, err := os.ReadFile(sources.EnvironmentFile)
	if err != nil {
		t.Fatal(err)
	}
	writeFileWithFolders(t, sources.EnvironmentFile, string(pathLine)+"ORDER_FILE=environment\nORDER_LOCALE=environment\nORDER_MANAGER=environment\nORDER_SHELL=environment\n", 0o644)
	writeFileWithFolders(t, sources.LocaleFile, "ORDER_LOCALE=locale\nORDER_MANAGER=locale\nORDER_SHELL=locale\n", 0o644)

	// Act
	env, err := loginEnvironment(user, sources, 2*time.Minute)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ORDER_FILE=environment", "ORDER_LOCALE=locale", "ORDER_MANAGER=manager", "ORDER_SHELL=shell", "HOME=" + user.Home, "MANAGER_RUNTIME=" + sources.RuntimeDir, strings.TrimSpace(string(pathLine))} {
		if !slices.Contains(env, want) {
			t.Errorf("environment %q lacks %s", env, want)
		}
	}
}

func TestSeedEnvironmentHasNoUserManagerWithoutSystemctlOrItsSocket(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, sources loginSources)
	}{
		{"no systemctl on PATH", func(t *testing.T, sources loginSources) {
			writeFileWithFolders(t, sources.EnvironmentFile, "PATH="+t.TempDir()+"\n", 0o644)
		}},
		{"no manager socket", func(t *testing.T, sources loginSources) {
			if err := os.Remove(filepath.Join(sources.RuntimeDir, "systemd", "private")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			sources := managerLogin(t, "printf 'FROM_MANAGER=1\\n'")
			test.arrange(t, sources)

			// Act
			env, err := seedEnvironment(account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/bash"}, sources, 2*time.Minute)

			// Assert
			if err != nil || slices.Contains(entryNames(env), "FROM_MANAGER") {
				t.Fatalf("seedEnvironment = %q, %v; want no error and nothing from the manager", env, err)
			}
		})
	}
}

func TestSeedEnvironmentFailsASystemctlThatDoesNotPrint(t *testing.T) {
	// Arrange
	sources := managerLogin(t, "exec sleep 600")
	start := time.Now()

	// Act
	_, err := seedEnvironment(account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/bash"}, sources, 500*time.Millisecond)

	// Assert
	if err == nil {
		t.Fatal("a systemctl that never printed gave an environment")
	}
	for _, want := range []string{"systemctl --user show-environment", "within 500ms"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("the hung systemctl held the spawn %s", took)
	}
}

func TestSeedEnvironmentFailsASystemctlThatExitsNonZero(t *testing.T) {
	// Arrange
	sources := managerLogin(t, "echo 'Failed to connect to bus' >&2\nexit 1")

	// Act
	_, err := seedEnvironment(account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/bash"}, sources, 2*time.Minute)

	// Assert
	if err == nil {
		t.Fatal("a systemctl that exited 1 gave an environment")
	}
	for _, want := range []string{"systemctl --user show-environment", "exited 1", "Failed to connect to bus"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestParsePasswdReadsHomeAndShell(t *testing.T) {
	tests := []struct {
		entry   string
		want    account
		isValid bool
	}{
		{"harbor:x:1000:1000:Harbor,,,:/home/harbor:/bin/zsh\n", account{Name: "harbor", Home: "/home/harbor", Shell: "/bin/zsh"}, true},
		{"harbor:x:1000:1000::/home/harbor:", account{}, false},
		{"harbor:x:1000:1000::relative:/bin/sh", account{}, false},
		{":x:1000:1000::/home/harbor:/bin/sh", account{}, false},
		{"", account{}, false},
	}
	for _, test := range tests {
		got, err := parsePasswd(test.entry)
		if (err == nil) != test.isValid || got != test.want {
			t.Errorf("parsePasswd(%q) = %+v, %v; want %+v, valid %t", test.entry, got, err, test.want, test.isValid)
		}
	}
}
