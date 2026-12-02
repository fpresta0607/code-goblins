package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
)

func TestOpenRouterCapSetsSaysAndTakesOutTheCapKeepingEveryOtherSetting(t *testing.T) {
	// Arrange
	asTheCEO(t)
	h := testHome(t)
	writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"disk_floor_gb":20}`)
	run := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if exit := runWithRuntime(append([]string{"openrouter-cap"}, args...), &stdout, &stderr, testCommandRuntimeForHome(h)); exit != 0 {
			t.Fatalf("openrouter-cap %v: exit %d, stderr %q", args, exit, stderr.String())
		}
		return stdout.String()
	}

	// Act
	before := run()
	set := run("20", "2.5")
	settings, err := fleetconfig.Read(h.Root)
	said := run()
	off := run("off")
	after, afterErr := fleetconfig.Read(h.Root)

	// Assert
	if !strings.HasPrefix(before, "OpenRouter: off, no cap set") {
		t.Errorf("before = %q, want the lane off", before)
	}
	if !strings.HasPrefix(set, "OpenRouter: $20.00 a month and $2.50 a task, set in ") || !strings.HasPrefix(said, "OpenRouter: $20.00 a month and $2.50 a task") {
		t.Errorf("set = %q, said = %q, want the cap", set, said)
	}
	if err != nil || settings.OpenRouterCap == nil || *settings.OpenRouterCap != (fleetconfig.OpenRouterCap{MonthlyUSD: 20, TaskUSD: 2.5}) || settings.DiskFloorGB != 20 {
		t.Errorf("settings = %+v, %v; want the cap set and the disk floor kept", settings, err)
	}
	if !strings.HasPrefix(off, "OpenRouter: off, its cap taken out") || afterErr != nil || after.OpenRouterCap != nil || after.DiskFloorGB != 20 {
		t.Errorf("off = %q, settings = %+v, %v; want the cap out and the disk floor kept", off, after, afterErr)
	}
}

func TestOpenRouterCapRefusesWhatIsNoCapAndWritesNothing(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		isGoblin  bool
		wantExit  int
		wantError string
	}{
		{name: "a goblin", args: []string{"20", "2"}, isGoblin: true, wantExit: 2, wantError: "the Overlord's setting"},
		{name: "not a number", args: []string{"twenty", "2"}, wantExit: 2, wantError: "are not both dollar amounts"},
		{name: "a task over the month", args: []string{"2", "20"}, wantExit: 1, wantError: "task_usd no more than monthly_usd"},
		{name: "nothing to spend", args: []string{"0", "0"}, wantExit: 1, wantError: "must be more than 0"},
		{name: "one amount", args: []string{"20"}, wantExit: 2, wantError: openRouterCapUsage},
		{name: "too many", args: []string{"20", "2", "1"}, wantExit: 2, wantError: openRouterCapUsage},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			if test.isGoblin {
				t.Setenv(harness.RoleVariable, harness.RoleGoblin)
			}
			h := testHome(t)
			path := filepath.Join(h.Root, "config", "fleet.json")
			const before = `{"disk_floor_gb":20}`
			writeTestFile(t, path, before)
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(append([]string{"openrouter-cap"}, test.args...), &stdout, &stderr, testCommandRuntimeForHome(h))

			// Assert
			data, err := os.ReadFile(path)
			if exit != test.wantExit || !strings.Contains(stderr.String(), test.wantError) || err != nil || string(data) != before {
				t.Fatalf("exit %d, stderr %q, file %q; want exit %d naming %q and the file unchanged", exit, stderr.String(), data, test.wantExit, test.wantError)
			}
		})
	}
}
