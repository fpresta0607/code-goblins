package main

import "testing"

// A quit stops a WSL distribution only the fleet's wsl.exe ran in, so each
// wsl.exe is read for the distribution it runs a command or shell in. One
// that manages WSL runs in none.
func TestWSLDistributionIsTheOneAWSLCommandRunsIn(t *testing.T) {
	for _, c := range []struct {
		name             string
		arguments        []string
		named            string
		isInDistribution bool
	}{
		{name: "a shell in the default", arguments: []string{"wsl.exe"}, isInDistribution: true},
		{name: "a command in the default", arguments: []string{"wsl.exe", "bash", "-c", "make"}, isInDistribution: true},
		{name: "a command after --", arguments: []string{"wsl.exe", "--", "make", "-d", "Other"}, isInDistribution: true},
		{name: "a command after --exec", arguments: []string{"wsl.exe", "--exec", "make"}, isInDistribution: true},
		{name: "a named distribution", arguments: []string{"wsl.exe", "-d", "Debian", "--", "make"}, named: "Debian", isInDistribution: true},
		{name: "a distribution named in full", arguments: []string{"C:\\Windows\\System32\\wsl.exe", "--distribution", "Debian"}, named: "Debian", isInDistribution: true},
		{name: "a user and a folder before the distribution", arguments: []string{"wsl.exe", "-u", "root", "--cd", "/work", "-d", "Debian", "make"}, named: "Debian", isInDistribution: true},
		{name: "a user in the default", arguments: []string{"wsl.exe", "--user", "root", "make"}, isInDistribution: true},
		{name: "a list", arguments: []string{"wsl.exe", "--list", "--verbose"}},
		{name: "a terminate", arguments: []string{"wsl.exe", "--terminate", "Ubuntu"}},
		{name: "a distribution option with no name", arguments: []string{"wsl.exe", "-d"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Act
			named, isInDistribution := wslDistribution(c.arguments)

			// Assert
			if named != c.named || isInDistribution != c.isInDistribution {
				t.Errorf("wslDistribution(%q) = %q, %t, want %q, %t", c.arguments, named, isInDistribution, c.named, c.isInDistribution)
			}
		})
	}
}
