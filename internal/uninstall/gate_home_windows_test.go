package uninstall

import (
	"bytes"
	"context"
	"encoding/json"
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

// The layouts of the gate's home a gateHomeMachine has.
const (
	// layoutNamed is a gate home in the Dev Drive folder the user's NM_HOME
	// names, as goblins install places it.
	layoutNamed = "named"
	// layoutLinked is no-mistakes' default home in the profile reaching its
	// place in the Dev Drive folder through a junction, as a move by hand
	// left it.
	layoutLinked = "linked"
	// layoutJunctionHome is no-mistakes' default home in the profile that is
	// itself a junction to another folder in the Dev Drive folder.
	layoutJunctionHome = "junction home"
	// layoutJunctionEntry is no-mistakes' default home in the profile with
	// an entry that is a junction to another folder in the Dev Drive folder.
	layoutJunctionEntry = "junction entry"
)

// gateHomeMachine is a machine whose Dev Drive folder holds a goblin's
// worktree and the gate's files, in layout. The uninstall's own NM_HOME
// names another folder, as a terminal started before the move carries. It
// returns the machine, the Dev Drive folder, the folder there that holds the
// gate's files, the place there the gate's home reaches, and the home
// no-mistakes knows.
func gateHomeMachine(t *testing.T, layout string, isNoMistakesTheInstalls, isHomeRecorded bool) (Machine, string, string, string, string) {
	t.Helper()
	m := testMachine(t)
	t.Setenv(installbase.UserEnvFileVariable, filepath.Join(t.TempDir(), "user-env.json"))
	t.Setenv("NM_HOME", filepath.Join(t.TempDir(), "the uninstall's own"))
	m.Install.Env = installbase.NewEnvStore(nil)
	folder := filepath.Join(t.TempDir(), "CodeGoblins")
	gate := filepath.Join(folder, map[string]string{layoutJunctionHome: "nm", layoutJunctionEntry: "gate-worktrees"}[layout])
	if gate == folder {
		gate = filepath.Join(folder, "no-mistakes")
	}
	write(t, filepath.Join(folder, "worktrees", "goblin", "README.md"), "x")
	write(t, filepath.Join(gate, "state.sqlite"), "x")
	write(t, filepath.Join(gate, "repos", "code-goblins.git", "HEAD"), "ref: refs/heads/main")
	write(t, filepath.Join(gate, "config.yaml"), "x")
	known, reached := filepath.Join(m.Profile, ".no-mistakes"), gate
	junction := func(link, target string) {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
	}
	switch layout {
	case layoutNamed:
		known = gate
		if err := m.Install.Env.Set("NM_HOME", gate); err != nil {
			t.Fatal(err)
		}
	case layoutLinked:
		write(t, filepath.Join(known, "config.yaml"), "x")
		reached = filepath.Join(gate, "repos")
		junction(filepath.Join(known, "repos"), reached)
	case layoutJunctionHome:
		junction(known, gate)
	case layoutJunctionEntry:
		write(t, filepath.Join(known, "state.sqlite"), "x")
		junction(filepath.Join(known, "worktrees"), gate)
	}
	if err := home.WriteDevDriveConfig(m.Home.Root, home.DevDriveConfig{Root: folder}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(m.LocalAppData, "no-mistakes", "no-mistakes.exe"), "x")
	var fetched Fetched
	if isNoMistakesTheInstalls {
		fetched.Tools = []FetchedTool{{Name: "no-mistakes", Kind: "release"}}
	}
	if isHomeRecorded {
		fetched.Places = []string{known}
	}
	record, _ := json.Marshal(fetched)
	write(t, filepath.Join(m.Home.State, FetchedFile), string(record))
	return m, folder, gate, reached, known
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
// the person's own, even one whose install recorded that home as a place it
// made, removes the rest of the folder, keeps the gate's database,
// repositories and config and every place in the folder the home reaches,
// leaves NM_HOME naming them, and says so. One that removes no-mistakes stops
// its daemon first, with the NM_HOME that names the gate's home rather than
// the uninstall's own, then removes that home and unsets NM_HOME. Either way
// the Dev Drive's line says it removed the Code Goblins folder, the last
// thing it removes.
func TestTheGatesHomeInTheDevDriveFolderGoesOnlyWithNoMistakes(t *testing.T) {
	for name, test := range map[string]struct {
		layout                                  string
		choices                                 Choices
		isNoMistakesTheInstalls, isHomeRecorded bool
		isGateGoing                             bool
	}{
		"the tools stay":                                                           {layout: layoutNamed, isNoMistakesTheInstalls: true},
		"the tools go but no-mistakes is theirs":                                   {layout: layoutNamed, choices: Choices{RemoveTools: true}},
		"the tools go but no-mistakes is theirs, its home recorded":                {layout: layoutNamed, choices: Choices{RemoveTools: true}, isHomeRecorded: true},
		"the tools go with no-mistakes":                                            {layout: layoutNamed, choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isGateGoing: true},
		"a linked home, the tools stay":                                            {layout: layoutLinked, isNoMistakesTheInstalls: true},
		"a linked home, the tools go but no-mistakes is theirs, its home recorded": {layout: layoutLinked, choices: Choices{RemoveTools: true}, isHomeRecorded: true},
		"a linked home, the tools go":                                              {layout: layoutLinked, choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isGateGoing: true},
		"a home that is a junction elsewhere, the tools stay":                      {layout: layoutJunctionHome, isNoMistakesTheInstalls: true},
		"a home that is a junction elsewhere, the tools go":                        {layout: layoutJunctionHome, choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isGateGoing: true},
		"a home with a junction elsewhere, the tools stay":                         {layout: layoutJunctionEntry, isNoMistakesTheInstalls: true},
		"a home with a junction elsewhere, the tools go":                           {layout: layoutJunctionEntry, choices: Choices{RemoveTools: true}, isNoMistakesTheInstalls: true, isGateGoing: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			m, folder, gate, reached, known := gateHomeMachine(t, test.layout, test.isNoMistakesTheInstalls, test.isHomeRecorded)
			runner := &gateStops{program: filepath.Join(m.LocalAppData, "no-mistakes", "no-mistakes.exe"), database: filepath.Join(gate, "state.sqlite")}
			m.Commands = runner
			plan := gateHomePlan(m, test.choices)
			var summary bytes.Buffer
			plan.WriteSummary(&summary)
			devDriveDone := ""

			// Act
			outcome := plan.Run(context.Background(), func(group Group, done []Item, _ []Left, _ bool) {
				if group == GroupDevDrive && len(done) > 0 {
					devDriveDone = plan.GroupDone(group, done)
				}
			})

			// Assert
			if len(outcome.Left) > 0 {
				t.Fatalf("left %+v, want nothing", outcome.Left)
			}
			if isThere, _ := there(filepath.Join(folder, "worktrees")); isThere {
				t.Errorf("the goblin's worktree in the Dev Drive folder is still there")
			}
			if want := "Removed the Code Goblins folder on your Dev Drive " + filepath.VolumeName(folder); !strings.HasPrefix(devDriveDone, want) {
				t.Errorf("the Dev Drive's line says %q, want it to start %q", devDriveDone, want)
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
				if isThere, _ := there(known); !isThere {
					t.Errorf("the home no-mistakes knows, %s, is gone with no-mistakes staying", known)
				}
				if want := test.layout == layoutNamed; isNamed != want || (isNamed && named != gate) {
					t.Errorf("the user's NM_HOME = %q (set %v), want it to name %s still: %v", named, isNamed, gate, want)
				}
				if len(runner.stops) > 0 {
					t.Errorf("stopped the daemon of no-mistakes, which stays: %+v", runner.stops)
				}
				if want := "It leaves no-mistakes's home " + reached + ", since no-mistakes stays."; !strings.Contains(summary.String(), want) {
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
			if want := "  Tools it installed       no-mistakes\n"; !strings.Contains(summary.String(), want) {
				t.Errorf("the summary says\n%s\nwant its tools to be %q, no-mistakes alone", summary.String(), want)
			}
		})
	}
}

// The person's choice reaches the Dev Drive's part of the whole plan:
// removing the tools removes the no-mistakes the install fetched with its
// home on the Dev Drive, and keeping them leaves both.
func TestTheWholePlanRemovesTheGatesHomeOnlyWhenTheToolsGo(t *testing.T) {
	for name, test := range map[string]struct {
		choices Choices
		want    Action
	}{
		"the tools stay": {want: Leave},
		"the tools go":   {choices: Choices{RemoveTools: true}, want: Remove},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			m, _, gate, _, _ := gateHomeMachine(t, layoutNamed, true, false)
			m.Processes = func(context.Context) ([]Running, error) { return nil, nil }
			m.Vault = &fakeVault{}

			// Act
			plan, err := NewPlan(context.Background(), m, test.choices)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var actions []Action
			for _, item := range plan.Items {
				if item.Group == GroupDevDrive && item.Where == gate {
					actions = append(actions, item.Action)
				}
			}
			if len(actions) != 1 || actions[0] != test.want {
				t.Errorf("the plan's Dev Drive part does %v with the gate's home %s, want %s", actions, gate, test.want)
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
