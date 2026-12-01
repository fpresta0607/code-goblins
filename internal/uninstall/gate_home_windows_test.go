package uninstall

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/installbase"
)

// gateStops answers every command with 0, which says no virtual disk is
// attached and no startup task is there, and records each stop of
// no-mistakes' daemon: the NM_HOME it named, and whether the gate's database
// was still there for the daemon to let go of.
type gateStops struct {
	program, database string
	stops             []gateStop
}

type gateStop struct {
	home         string
	isDatabaseOn bool
}

func (g *gateStops) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	if request.Name == g.program && strings.Join(request.Args, " ") == "daemon stop" {
		stop := gateStop{}
		for _, entry := range request.Env {
			if value, ok := strings.CutPrefix(entry, "NM_HOME="); ok {
				stop.home = value
			}
		}
		stop.isDatabaseOn, _ = there(g.database)
		g.stops = append(g.stops, stop)
	}
	return execx.Result{Stdout: []byte("0")}, nil
}

// gateHomeMachine is a machine whose Dev Drive folder holds a goblin's
// worktree and the gate's home: named by the user's NM_HOME, or, linked,
// reached from no-mistakes' default home in the profile through a junction
// as a move by hand left it. The uninstall's own NM_HOME names another
// folder, as a terminal started before the move carries. It returns the
// machine, the Dev Drive folder, the gate's home there, and the home
// no-mistakes knows.
func gateHomeMachine(t *testing.T, isNoMistakesTheInstalls, isLinked bool) (Machine, string, string, string) {
	t.Helper()
	m := testMachine(t)
	t.Setenv(installbase.UserEnvFileVariable, filepath.Join(t.TempDir(), "user-env.json"))
	t.Setenv("NM_HOME", filepath.Join(t.TempDir(), "the uninstall's own"))
	m.Install.Env = installbase.NewEnvStore(nil)
	folder := filepath.Join(t.TempDir(), "CodeGoblins")
	gate := filepath.Join(folder, "no-mistakes")
	write(t, filepath.Join(folder, "worktrees", "goblin", "README.md"), "x")
	write(t, filepath.Join(gate, "state.sqlite"), "x")
	write(t, filepath.Join(gate, "repos", "code-goblins.git", "HEAD"), "ref: refs/heads/main")
	write(t, filepath.Join(gate, "config.yaml"), "x")
	known := gate
	if isLinked {
		known = filepath.Join(m.Profile, ".no-mistakes")
		if err := os.MkdirAll(known, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(known, "repos"), filepath.Join(gate, "repos")).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
	} else if err := m.Install.Env.Set("NM_HOME", gate); err != nil {
		t.Fatal(err)
	}
	if err := home.WriteDevDriveConfig(m.Home.Root, home.DevDriveConfig{Root: folder}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(m.LocalAppData, "no-mistakes", "no-mistakes.exe"), "x")
	var fetched Fetched
	if isNoMistakesTheInstalls {
		fetched.Tools = []FetchedTool{{Name: "no-mistakes", Kind: "release"}}
	}
	record, _ := json.Marshal(fetched)
	write(t, filepath.Join(m.Home.State, FetchedFile), string(record))
	return m, folder, gate, known
}

// gateHomePlan is the plan of the Dev Drive and the tools, the groups that
// hold the gate's home and no-mistakes, in the order a whole plan runs them.
func gateHomePlan(m Machine, choices Choices) Plan {
	plan := Plan{Home: m.Home.Root, aside: new(string), finders: []finder{
		{GroupDevDrive, func(ctx context.Context) ([]Item, error) { return m.devDrive(ctx, choices) }},
		{GroupTools, func(ctx context.Context) ([]Item, error) { return m.tools(ctx, choices) }},
	}}
	for _, f := range plan.finders {
		items, _ := f.find(context.Background())
		plan.Items = append(plan.Items, items...)
	}
	return plan
}

// The gate's home in the Dev Drive folder stays with no-mistakes: an
// uninstall that keeps the tools, or that removes them while no-mistakes is
// the person's own, removes the rest of the folder, keeps the gate's
// database, repositories and config, leaves NM_HOME naming them, and says
// so. One that removes no-mistakes stops its daemon first, with the NM_HOME
// that names the gate's home rather than the uninstall's own, then removes
// that home and unsets NM_HOME.
func TestTheGatesHomeInTheDevDriveFolderGoesOnlyWithNoMistakes(t *testing.T) {
	for name, test := range map[string]struct {
		choices                           Choices
		isNoMistakesTheInstalls, isLinked bool
		isGateGoing                       bool
	}{
		"the tools stay":                         {isNoMistakesTheInstalls: true},
		"the tools go but no-mistakes is theirs": {choices: Choices{RemoveTools: true}},
		"the tools go with no-mistakes":          {choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isGateGoing: true},
		"a linked home, the tools stay":          {isNoMistakesTheInstalls: true, isLinked: true},
		"a linked home, the tools go":            {choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isLinked: true, isGateGoing: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			m, folder, gate, known := gateHomeMachine(t, test.isNoMistakesTheInstalls, test.isLinked)
			runner := &gateStops{program: filepath.Join(m.LocalAppData, "no-mistakes", "no-mistakes.exe"), database: filepath.Join(gate, "state.sqlite")}
			m.Commands = runner
			plan := gateHomePlan(m, test.choices)
			var summary bytes.Buffer
			plan.WriteSummary(&summary)

			// Act
			outcome := plan.Run(context.Background(), func(Group, []Item, []Left, bool) {})

			// Assert
			if len(outcome.Left) > 0 {
				t.Fatalf("left %+v, want nothing", outcome.Left)
			}
			if isThere, _ := there(filepath.Join(folder, "worktrees")); isThere {
				t.Errorf("the goblin's worktree in the Dev Drive folder is still there")
			}
			named, isNamed, err := m.Install.Env.Get("NM_HOME")
			if err != nil {
				t.Fatal(err)
			}
			if !test.isGateGoing {
				for _, file := range []string{"state.sqlite", filepath.Join("repos", "code-goblins.git", "HEAD"), "config.yaml"} {
					if isThere, _ := there(filepath.Join(gate, file)); !isThere {
						t.Errorf("the gate's %s is gone with no-mistakes staying", file)
					}
				}
				if want := !test.isLinked; isNamed != want || (isNamed && named != gate) {
					t.Errorf("the user's NM_HOME = %q (set %v), want it to name %s still: %v", named, isNamed, gate, want)
				}
				if len(runner.stops) > 0 {
					t.Errorf("stopped the daemon of no-mistakes, which stays: %+v", runner.stops)
				}
				if want := "It leaves no-mistakes's home " + gate + ", since no-mistakes stays."; !strings.Contains(summary.String(), want) {
					t.Errorf("the summary says\n%s\nwant it to say %q", summary.String(), want)
				}
				return
			}
			if isThere, _ := there(gate); isThere {
				t.Errorf("the gate's home %s is still there with no-mistakes gone", gate)
			}
			if isNamed {
				t.Errorf("the user's NM_HOME = %q, want it unset with no-mistakes gone", named)
			}
			if len(runner.stops) == 0 || !runner.stops[0].isDatabaseOn {
				t.Fatalf("daemon stops %+v, want the first while the gate's database was there", runner.stops)
			}
			for _, stop := range runner.stops {
				if stop.home != known {
					t.Errorf("the daemon was stopped with NM_HOME %q, want %s, the home no-mistakes knows", stop.home, known)
				}
			}
		})
	}
}

// A Dev Drive Code Goblins made that holds the gate's home stays while
// no-mistakes does, with its startup task, which attaches it at every boot,
// and goes as administrator once no-mistakes goes. The drive is read by the
// path NM_HOME names, so a drive a restart left detached is judged alike.
func TestADevDriveCodeGoblinsMadeStaysWhileItHoldsTheGatesHome(t *testing.T) {
	for name, test := range map[string]struct {
		choices Choices
		want    string
	}{
		"the tools stay": {want: "leave no-mistakes's home Q:\\CodeGoblins\\no-mistakes, since no-mistakes stays\nleave the Dev Drive Q:, since it holds no-mistakes's home"},
		"the tools go":   {choices: Choices{RemoveTools: true}, want: "remove the Dev Drive Q:\nremove its startup task, Code Goblins Dev Drive, with the script it runs and the result it writes\nremove its folder, once nothing else is in it"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			m := testMachine(t)
			m.Commands = &recordingRunner{out: "0"}
			t.Setenv(installbase.UserEnvFileVariable, filepath.Join(t.TempDir(), "user-env.json"))
			m.Install.Env = installbase.NewEnvStore(nil)
			if err := m.Install.Env.Set("NM_HOME", `Q:\CodeGoblins\no-mistakes`); err != nil {
				t.Fatal(err)
			}
			if err := home.WriteDevDriveConfig(m.Home.Root, home.DevDriveConfig{Root: `Q:\CodeGoblins`, VHD: `C:\DevDrives\CodeGoblins.vhdx`}); err != nil {
				t.Fatal(err)
			}
			record, _ := json.Marshal(Fetched{Tools: []FetchedTool{{Name: "no-mistakes", Kind: "release"}}})
			write(t, filepath.Join(m.Home.State, FetchedFile), string(record))

			// Act
			items, err := m.devDrive(context.Background(), test.choices)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if got := whats(items); got != test.want {
				t.Errorf("found\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}
