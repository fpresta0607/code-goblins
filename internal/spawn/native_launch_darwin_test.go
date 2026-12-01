package spawn

import (
	"slices"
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
	// Arrange
	user := account{Name: "harbor", Home: "/Users/harbor", Shell: "/bin/zsh"}
	tests := []struct {
		name    string
		sources loginSources
		want    []string
	}{
		{"with a temporary folder", loginSources{TempDir: "/var/folders/xy/abc/T/"}, []string{"HOME=/Users/harbor", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "TMPDIR=/var/folders/xy/abc/T/", "USER=harbor"}},
		{"without one", loginSources{}, []string{"HOME=/Users/harbor", "LOGNAME=harbor", "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/zsh", "USER=harbor"}},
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
