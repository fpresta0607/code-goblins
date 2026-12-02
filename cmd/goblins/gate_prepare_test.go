package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

func TestGatePrepareConfiguredCommandReadiesFrontendBeforeTest(t *testing.T) {
	wantCommand := []string{"npm", "ci"}
	if runtime.GOOS == "windows" {
		wantCommand = []string{"cmd.exe", "/d", "/c", "npm", "ci"}
	}
	// Arrange
	data, err := os.ReadFile(filepath.Join(repoRootFromCmdCEO(t), ".no-mistakes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Commands struct {
			Prepare string `yaml:"prepare"`
		} `yaml:"commands"`
	}
	if err := yaml.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	dir := testStepModule(t, map[string]string{
		".gitignore":                 "frontend/node_modules/\n",
		"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
		"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
	}, map[string]string{"frontend/board.ts": "changed\n"})
	t.Chdir(dir)
	runtime := standIn()
	installs := 0
	runtime.prepareRun = func(_ context.Context, command []string, where string, _ []string, _, _ io.Writer) (int, error) {
		installs++
		if !slices.Equal(command, wantCommand) || fsx.LongPath(where) != fsx.LongPath(filepath.Join(dir, "frontend")) {
			t.Fatalf("installer = %q in %s", command, where)
		}
		return 0, os.MkdirAll(filepath.Join(where, "node_modules"), 0o755)
	}
	var stdout, stderr bytes.Buffer

	// Act: consume the configured native preparation command, before Test.
	command := strings.Fields(config.Commands.Prepare)
	if len(command) < 2 || command[0] != "goblins" {
		t.Fatalf("first Test would receive no prepared dependencies: prepare=%q", config.Commands.Prepare)
	}
	exit := runWithRuntime(command[1:], &stdout, &stderr, runtime)

	// Assert: the first Test boundary has its own dependencies without repair.
	_, readyErr := os.Stat(filepath.Join(dir, "frontend", "node_modules"))
	if exit != 0 || installs != 1 || readyErr != nil {
		t.Fatalf("first Test prerequisites: exit=%d installs=%d ready=%v stdout=%s stderr=%s", exit, installs, readyErr, &stdout, &stderr)
	}
}

func TestGatePrepareInstallsOnlyForFrontendChanges(t *testing.T) {
	wantCommand := []string{"npm", "ci"}
	if runtime.GOOS == "windows" {
		wantCommand = []string{"cmd.exe", "/d", "/c", "npm", "ci"}
	}
	for _, test := range []struct {
		name, file, content string
		wantInstalls        int
	}{
		{"frontend", "frontend/src/board.ts", "export const board = 2\n", 1},
		{"lock", "frontend/package-lock.json", `{"lockfileVersion":3,"packages":{}}`, 1},
		{"existing dependencies", "frontend/src/board.ts", "export const board = 2\n", 1},
		{"go", "a/a.go", "package a\nfunc A() int { return 2 }\n", 0},
		{"documentation", "README.md", "changed\n", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, map[string]string{
				".gitignore":                 "frontend/node_modules/\n",
				"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
				"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
				"frontend/src/board.ts":      "export const board = 1\n",
			}, map[string]string{test.file: test.content})
			t.Chdir(dir)
			if test.name == "existing dependencies" {
				if err := os.MkdirAll(filepath.Join(dir, "frontend", "node_modules"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			runtime := standIn()
			installs := 0
			runtime.prepareRun = func(_ context.Context, command []string, where string, env []string, _, _ io.Writer) (int, error) {
				installs++
				if !slices.Equal(command, wantCommand) || fsx.LongPath(where) != fsx.LongPath(filepath.Join(dir, "frontend")) {
					t.Fatalf("installer = %q in %s", command, where)
				}
				for _, value := range env {
					if strings.HasPrefix(value, "GOBLINS_HOME=") || strings.HasPrefix(value, "GOBLINS_STATE_OVERRIDE=") {
						t.Fatalf("installer inherited fleet environment: %s", value)
					}
				}
				return 0, os.MkdirAll(filepath.Join(where, "node_modules"), 0o755)
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

			// Assert
			if exit != 0 || installs != test.wantInstalls {
				t.Fatalf("exit=%d installs=%d, want 0/%d; stdout=%s stderr=%s", exit, installs, test.wantInstalls, &stdout, &stderr)
			}
			_, err := os.Stat(filepath.Join(dir, "frontend", "node_modules"))
			if (err == nil) != (test.wantInstalls == 1) {
				t.Fatalf("own dependencies ready=%v, want %v", err == nil, test.wantInstalls == 1)
			}
		})
	}
}

// Preparation decides from the changed files alone, so a package lister that
// cannot answer in time fails no Test step before any test runs (#2198): go
// list ./... in a cold gate worktree on a loaded machine outran the plan's
// limit, and preparation needed none of what it lists.
func TestGatePrepareDecidesWithoutListingPackages(t *testing.T) {
	for _, test := range []struct {
		name, file, content string
		wantInstalls        int
	}{
		{"frontend", "frontend/src/board.ts", "export const board = 2\n", 1},
		{"go", "a/a.go", "package a\n\nfunc A() int { return 2 }\n", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, map[string]string{
				"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
				"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
				"frontend/src/board.ts":      "export const board = 1\n",
			}, map[string]string{test.file: test.content})
			t.Chdir(dir)
			lister := filepath.Join(t.TempDir(), "stalled go")
			if err := os.MkdirAll(lister, 0o755); err != nil {
				t.Fatal(err)
			}
			name, script := "go", "#!/bin/sh\necho \"go $*: context deadline exceeded\" >&2\nexit 1\n"
			if runtime.GOOS == "windows" {
				name, script = "go.cmd", "@echo go %*: context deadline exceeded 1>&2\r\n@exit /b 1\r\n"
			}
			if err := os.WriteFile(filepath.Join(lister, name), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", lister+string(os.PathListSeparator)+os.Getenv("PATH"))
			runtime := standIn()
			installs := 0
			runtime.prepareRun = func(context.Context, []string, string, []string, io.Writer, io.Writer) (int, error) {
				installs++
				return 0, nil
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

			// Assert
			if exit != 0 || installs != test.wantInstalls {
				t.Fatalf("exit=%d installs=%d, want 0/%d; stdout=%s stderr=%s", exit, installs, test.wantInstalls, &stdout, &stderr)
			}
		})
	}
}

// A gate's preparation installs only once the machine has the memory, never
// short of it (#2367): a locked install short of memory failed an approved
// run's Test step before any test ran. Its light turn waits until free memory
// covers the 1 GiB its install is expected to use (#3064).
func TestGatePrepareWaitsForMemoryBeforeItInstalls(t *testing.T) {
	// Arrange
	dir := testStepModule(t, map[string]string{
		".gitignore":                 "frontend/node_modules/\n",
		"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
		"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
	}, map[string]string{"frontend/board.ts": "changed\n"})
	t.Chdir(dir)
	var readings atomic.Int32
	runtime := standIn()
	runtime.availableMemory = func() (supervisor.Memory, error) {
		if readings.Add(1) <= 2 {
			return supervisor.Memory{Available: 512 << 20, CommitAvailable: 16 << 30}, nil
		}
		return supervisor.Memory{Available: 16 << 30, CommitAvailable: 16 << 30}, nil
	}
	var stdout, stderr bytes.Buffer
	saidBeforeInstall := ""
	runtime.prepareRun = func(context.Context, []string, string, []string, io.Writer, io.Writer) (int, error) {
		saidBeforeInstall = stdout.String()
		return 0, nil
	}

	// Act
	exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

	// Assert
	waited := "goblins gate prepare: waiting for its turn (0s so far): a light run waits beside the line for memory: 0.5 GB of memory is available"
	took := "goblins gate prepare: took its turn after "
	if exit != 0 || !strings.Contains(saidBeforeInstall, waited) || !strings.Contains(saidBeforeInstall, took) {
		t.Fatalf("exit=%d; said before the install %q, want %q and then %q; stderr=%s", exit, saidBeforeInstall, waited, took, &stderr)
	}
}

// A preparation that can take no turn installs nothing and fails, as
// docs/commands/gate/prepare.md says, rather than install short of memory.
func TestGatePrepareInstallsNothingWhenItCanTakeNoTurn(t *testing.T) {
	for _, test := range []struct {
		name            string
		availableMemory func() (supervisor.Memory, error)
	}{
		{"memory unreadable", func() (supervisor.Memory, error) { return supervisor.Memory{}, errors.New("memory unavailable") }},
		{"memory for the install never free within the wait", func() (supervisor.Memory, error) {
			return supervisor.Memory{Available: 512 << 20, CommitAvailable: 16 << 30}, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, map[string]string{
				".gitignore":                 "frontend/node_modules/\n",
				"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
				"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
			}, map[string]string{"frontend/board.ts": "changed\n"})
			t.Chdir(dir)
			runtime := standIn()
			runtime.availableMemory = test.availableMemory
			runtime.gateWaitLimit = 20 * time.Millisecond
			installs := 0
			runtime.prepareRun = func(context.Context, []string, string, []string, io.Writer, io.Writer) (int, error) {
				installs++
				return 0, nil
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

			// Assert
			if exit != 1 || installs != 0 || !strings.Contains(stderr.String(), "goblins gate prepare: this run takes no turn: ") {
				t.Fatalf("exit=%d installs=%d, want 1 and no install with the reason; stdout=%s stderr=%s", exit, installs, &stdout, &stderr)
			}
		})
	}
}

func TestGatePreparePropagatesLockedInstallerFailures(t *testing.T) {
	wantCommand := []string{"npm", "ci"}
	if runtime.GOOS == "windows" {
		wantCommand = []string{"cmd.exe", "/d", "/c", "npm", "ci"}
	}
	for _, test := range []struct {
		name string
		exit int
		err  error
	}{
		{"invalid lock", 1, nil},
		{"missing lock", 1, nil},
		{"missing tooling", -1, errors.New("npm not found")},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			base := map[string]string{"frontend/package-lock.json": "invalid\n"}
			if test.name == "missing lock" {
				delete(base, "frontend/package-lock.json")
			}
			dir := testStepModule(t, base, map[string]string{"frontend/board.ts": "changed\n"})
			t.Chdir(dir)
			runtime := standIn()
			installs := 0
			runtime.prepareRun = func(_ context.Context, command []string, _ string, _ []string, _, stderr io.Writer) (int, error) {
				installs++
				if !slices.Equal(command, wantCommand) {
					t.Fatalf("unlocked install: %q", command)
				}
				io.WriteString(stderr, "locked install refused\n")
				return test.exit, test.err
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

			// Assert
			if exit == 0 || installs != 1 || !strings.Contains(stderr.String(), "locked install refused") {
				t.Fatalf("exit=%d installs=%d stdout=%s stderr=%s", exit, installs, &stdout, &stderr)
			}
		})
	}
}

func TestGatePrepareRunsWindowsNpmShim(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows npm.cmd launch regression")
	}
	for _, test := range []struct {
		name          string
		installerExit string
		wantExit      int
	}{
		{"success", "0", 0},
		{"installer failure", "7", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := testStepModule(t, map[string]string{
				".gitignore":                 "frontend/node_modules/\n",
				"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
				"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
			}, map[string]string{"frontend/board.ts": "changed\n"})
			t.Chdir(dir)
			installerDir := filepath.Join(t.TempDir(), "npm shim")
			if err := os.MkdirAll(installerDir, 0o755); err != nil {
				t.Fatal(err)
			}
			installer := "@echo off\r\nif not \"%*\"==\"ci\" exit /b 91\r\nif not exist package-lock.json exit /b 92\r\nif defined GOBLINS_HOME exit /b 93\r\nif defined GOBLINS_STATE_OVERRIDE exit /b 94\r\nmkdir node_modules\r\necho locked installer ran\r\nexit /b " + test.installerExit + "\r\n"
			if err := os.WriteFile(filepath.Join(installerDir, "npm.cmd"), []byte(installer), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", installerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GOBLINS_HOME", filepath.Join(dir, "fleet"))
			t.Setenv("GOBLINS_STATE_OVERRIDE", filepath.Join(dir, "fleet", "state"))
			var stdout, stderr bytes.Buffer

			exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, defaultCommandRuntime())

			if exit != test.wantExit || !strings.Contains(stdout.String(), "locked installer ran") {
				t.Fatalf("exit=%d, want %d; stdout=%s stderr=%s", exit, test.wantExit, &stdout, &stderr)
			}
			if _, err := os.Stat(filepath.Join(dir, "frontend", "node_modules")); err != nil {
				t.Fatalf("own dependencies not prepared: %v", err)
			}
			if test.wantExit != 0 && !strings.Contains(stderr.String(), "exit 7") {
				t.Fatalf("installer failure not propagated: %s", &stderr)
			}
		})
	}
}

func TestGatePrepareRefusesAnUnreadablePlanWithoutInstalling(t *testing.T) {
	// Arrange
	t.Chdir(t.TempDir())
	runtime := standIn()
	installs := 0
	runtime.prepareRun = func(context.Context, []string, string, []string, io.Writer, io.Writer) (int, error) {
		installs++
		return 0, nil
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

	// Assert
	if exit != 2 || installs != 0 || !strings.Contains(stderr.String(), "goblins gate prepare:") {
		t.Fatalf("exit=%d installs=%d stdout=%s stderr=%s", exit, installs, &stdout, &stderr)
	}
}

// npmOnPath puts a stand-in npm first on PATH whose ci adds a line to npm-runs
// in its folder, makes node_modules and says the locked installer ran. Given
// seconds, its first ci, as from a cold cache, first runs that long.
func npmOnPath(t *testing.T, seconds int) {
	t.Helper()
	bin := t.TempDir()
	name, script := "npm", "#!/bin/sh\n[ \"$*\" = ci ] || exit 91\necho run >> npm-runs\n"
	if seconds > 0 {
		script += fmt.Sprintf("if [ ! -e cold-started ]; then : > cold-started; sleep %d; fi\n", seconds)
	}
	script += "mkdir -p node_modules\necho locked installer ran\n"
	if runtime.GOOS == "windows" {
		name, script = "npm.cmd", "@echo off\r\nif not \"%*\"==\"ci\" exit /b 91\r\necho run>>npm-runs\r\n"
		if seconds > 0 {
			script += fmt.Sprintf("if exist cold-started goto install\r\necho.>cold-started\r\nping -n %d 127.0.0.1 >nul\r\n:install\r\n", seconds+1)
		}
		script += "if not exist node_modules mkdir node_modules\r\necho locked installer ran\r\nexit /b 0\r\n"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// npmRuns is how many times the stand-in npm ran its ci in the frontend of dir.
func npmRuns(dir string) int {
	data, _ := os.ReadFile(filepath.Join(dir, "frontend", "npm-runs"))
	return strings.Count(string(data), "run")
}

// preparationTurn is the turn goblins gate prepare holds in the line slots
// keeps, or none when it holds no turn there.
func preparationTurn(t *testing.T, slots string) verify.Standing {
	t.Helper()
	holding, _, err := verify.Line(slots)
	if err != nil {
		t.Errorf("line: %v", err)
	}
	index := slices.IndexFunc(holding, func(run verify.Standing) bool { return strings.HasPrefix(run.Who, "preparation at ") })
	if index < 0 {
		return verify.Standing{}
	}
	return holding[index]
}

// A locked install from a warm cache takes seconds, so it takes a light turn
// beside a long run that holds the line and does not wait behind it (#3064):
// in the gate's Test step logs a warm install of 2.5 to 12 s waited up to 50
// minutes for its turn. That turn expects the install to use 1 GiB and is
// bounded at a minute, as docs/commands/gate/prepare.md says.
func TestGatePrepareInstallsBesideALongRunThatHoldsTheLine(t *testing.T) {
	// Arrange
	dir := testStepModule(t, map[string]string{
		".gitignore":                 "frontend/node_modules/\n",
		"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
		"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
	}, map[string]string{"frontend/board.ts": "changed\n"})
	t.Chdir(dir)
	npmOnPath(t, 0)
	slots := filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots")
	holdHeavyTurn(t, slots)
	runtime := standIn()
	run := runtime.prepareRun
	var turn verify.Standing
	runtime.prepareRun = func(ctx context.Context, command []string, where string, env []string, stdout, stderr io.Writer) (int, error) {
		turn = preparationTurn(t, slots)
		return run(ctx, command, where, env, stdout, stderr)
	}
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)

	// Act
	go func() { exited <- runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime) }()

	// Assert
	select {
	case exit := <-exited:
		if _, err := os.Stat(filepath.Join(dir, "frontend", "node_modules")); exit != 0 || npmRuns(dir) != 1 || err != nil {
			t.Fatalf("exit=%d runs=%d dependencies=%v, want 0, one run and node_modules; stdout=%s stderr=%s", exit, npmRuns(dir), err, stdout.String(), stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("the install had not run 30 s after it asked for its turn, behind the long run that holds the line; stdout=%s", stdout.String())
	}
	if !turn.IsLight || turn.Estimate != 1<<30 || turn.Budget != time.Minute {
		t.Fatalf("the install ran in turn %+v; want a light turn expected to use 1 GiB and bounded at a minute", turn)
	}
}

// A locked install that outlives its light turn's bound, as one from a cold
// cache does, is ended there with everything it started and runs again at
// once in a full turn in the line, whose end is the preparation's (#3064). The
// time it reports holds both runs and leaves out the wait for the full turn
// behind a long run that holds the line.
func TestGatePrepareRunsAgainInAFullTurnAnInstallThatOutlivesItsLightBound(t *testing.T) {
	// Arrange
	dir := testStepModule(t, map[string]string{
		".gitignore":                 "frontend/node_modules/\n",
		"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
		"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
	}, map[string]string{"frontend/board.ts": "changed\n"})
	t.Chdir(dir)
	npmOnPath(t, 60)
	slots := filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots")
	holder := holdHeavyTurn(t, slots)
	const held = 3 * time.Second
	runtime := standIn()
	runtime.prepareLight = lightInstall{Memory: 768 << 20, Limit: 2 * time.Second}
	run := runtime.prepareRun
	var turns []verify.Standing
	runtime.prepareRun = func(ctx context.Context, command []string, where string, env []string, stdout, stderr io.Writer) (int, error) {
		turns = append(turns, preparationTurn(t, slots))
		exit, err := run(ctx, command, where, env, stdout, stderr)
		if len(turns) == 1 {
			// stall-accepted: the timer sets only the least time the holder keeps the line; a later release lengthens the full turn's wait, which raises took and leaves the reported install time alone.
			time.AfterFunc(held, func() { holder.Release() })
		}
		return exit, err
	}
	var stdout, stderr bytes.Buffer
	start := time.Now()

	// Act
	exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

	// Assert
	took := time.Since(start)
	rerun := "goblins gate prepare: the light install outlived its bound of 2s, so it runs again in a full turn"
	_, err := os.Stat(filepath.Join(dir, "frontend", "node_modules"))
	if exit != 0 || npmRuns(dir) != 2 || err != nil || !strings.Contains(stdout.String(), rerun) || took >= 45*time.Second {
		t.Fatalf("exit=%d runs=%d dependencies=%v after %s, want 0, two runs, node_modules and %q well within the cold install's 60 s; stdout=%s stderr=%s", exit, npmRuns(dir), err, took, rerun, &stdout, &stderr)
	}
	if len(turns) != 2 || !turns[0].IsLight || turns[0].Estimate != 768<<20 || turns[0].Budget != 2*time.Second || turns[1].Who == "" || turns[1].IsLight {
		t.Fatalf("the runs held turns %+v; want a light turn expected to use 768 MiB and bounded at 2s, then a full turn in the line", turns)
	}
	_, figure, _ := strings.Cut(stdout.String(), "goblins gate prepare: locked install finished in ")
	figure, _, _ = strings.Cut(figure, "\n")
	installed, err := time.ParseDuration(strings.TrimSpace(figure))
	if err != nil || installed < 2*time.Second || installed+held > took {
		t.Fatalf("reported install time %q (%v) after %s; want both runs, at least the 2s bound, and not the %s the full turn waited behind the long run", figure, err, took, held)
	}
}

// A locked install that outlives its light bound and then can take no full
// turn installs no more and fails, as docs/commands/gate/prepare.md says,
// rather than run again with no turn.
func TestGatePrepareFailsWhenTheRerunOfAnOutlivedInstallCanTakeNoTurn(t *testing.T) {
	// Arrange
	dir := testStepModule(t, map[string]string{
		".gitignore":                 "frontend/node_modules/\n",
		"frontend/package.json":      `{"name":"board","version":"1.0.0"}`,
		"frontend/package-lock.json": `{"name":"board","lockfileVersion":3,"packages":{}}`,
	}, map[string]string{"frontend/board.ts": "changed\n"})
	t.Chdir(dir)
	runtime := standIn()
	runtime.prepareLight = lightInstall{Memory: 1 << 30, Limit: 100 * time.Millisecond}
	runtime.gateWaitLimit = 500 * time.Millisecond
	var isInstalled atomic.Bool
	runtime.availableMemory = func() (supervisor.Memory, error) {
		if isInstalled.Load() {
			return supervisor.Memory{Available: 512 << 20, CommitAvailable: 16 << 30}, nil
		}
		return plenty()
	}
	installs := 0
	runtime.prepareRun = func(ctx context.Context, _ []string, _ string, _ []string, _, _ io.Writer) (int, error) {
		installs++
		isInstalled.Store(true)
		if installs > 1 {
			return 0, nil
		}
		<-ctx.Done()
		return 1, ctx.Err()
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"gate", "prepare"}, &stdout, &stderr, runtime)

	// Assert
	noTurn := "goblins gate prepare: this run takes no turn"
	if exit != 1 || installs != 1 || !strings.Contains(stderr.String(), noTurn) {
		t.Fatalf("exit=%d installs=%d stderr=%q; want 1, the one ended install and %q", exit, installs, stderr.String(), noTurn)
	}
}
