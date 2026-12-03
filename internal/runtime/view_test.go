package runtime

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/janitor"
	"github.com/fpresta0607/code-goblins/internal/layout"
	"github.com/fpresta0607/code-goblins/internal/services"
)

func render(t *testing.T, report Report) string {
	t.Helper()
	var out bytes.Buffer
	if err := RenderMarkdown(&out, report); err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	return out.String()
}

// The acceptance bar for this command is that its output is legible without a
// second command, so every section must be present and each must carry the
// fact the CEO came for.
func TestRenderMarkdownCarriesAllFiveSections(t *testing.T) {
	out := render(t, Build(systemPath(`C:\dev\code-goblins`), reportFixture()))

	for _, heading := range []string{
		"# Local Runtime",
		"## Containers",
		"### Volumes nothing references",
		"## Local servers",
		"## Machine headroom",
		"### Declared memory limits of running stacks",
		"## Deployed where",
		"## Local testing",
	} {
		if !strings.Contains(out, heading) {
			t.Errorf("output is missing %q", heading)
		}
	}

	for _, fact := range []string{
		// ownership, with its evidence beside it
		"goblin peak-inbox-connect",
		"project peakCraftsman",
		"unowned siqsermon-draft-flow",
		"Evidence:",
		// the restart loop, named with its count
		"RESTART LOOP",
		"1037 times",
		// the stale server verdict and who owns retiring it
		"safe - task peak-compute-to-supabase is finished; goblins reap retires it",
		"goblins reap",
		// headroom, including the footprint that starves the fleet
		"WSL virtual machine: 11.0 GB",
		// commit beside memory, and whether the next goblin fits in both
		"| commit (memory plus page file) | 40.0 GB | 6.0 GB (15%) |",
		"Dispatch: ready, 8.0 GB of memory and 6.0 GB of commit are free",
	} {
		if !strings.Contains(out, fact) {
			t.Errorf("output is missing %q", fact)
		}
	}
}

// A degraded source must be named at the top, before any section a reader
// could mistake for empty.
func TestRenderMarkdownPutsDegradedSourcesFirst(t *testing.T) {
	report := Build("", Inventory{Notes: []string{"CONTAINERS UNREADABLE: Docker is not running - start it"}})
	out := render(t, report)
	degraded := strings.Index(out, "## Degraded")
	containers := strings.Index(out, "## Containers")
	if degraded < 0 || containers < 0 || degraded > containers {
		t.Errorf("Degraded at %d, Containers at %d; want the warning first\n%s", degraded, containers, out)
	}
}

func TestRenderMarkdownOnAnEmptyReportSaysSoInEverySection(t *testing.T) {
	out := render(t, Build("", Inventory{}))
	for _, empty := range []string{
		"No containers found.",
		"None: every named volume is mounted by a container.",
		"No listening servers found.",
		"No stack is running.",
		"No project declares a deploy target.",
		"No project declares or implies a local stack.",
		"No local services are held. `goblins services up <project> --task <id>` starts a project's for a task.",
	} {
		if !strings.Contains(out, empty) {
			t.Errorf("output is missing %q\n%s", empty, out)
		}
	}
}

// A container label, a command line and a volume name are all somebody else's
// strings. A terminal escape in one must not reach the rendered report, and a
// pipe must not break the table it sits in.
func TestRenderMarkdownNeutralisesHostileValues(t *testing.T) {
	report := Build("", Inventory{
		Containers: []Container{{
			Name:  "evil\x1b[31mred",
			Image: "img|pipe",
			State: "running",
			Stack: "s",
		}},
	})
	out := render(t, report)
	if strings.Contains(out, "\x1b") {
		t.Error("an escape sequence reached the rendered output")
	}
	if !strings.Contains(out, `\u001B`) {
		t.Errorf("the control character was dropped rather than shown\n%s", out)
	}
	if !strings.Contains(out, `img\|pipe`) {
		t.Errorf("a pipe was left unescaped inside a table cell\n%s", out)
	}
}

func TestRenderJSONRoundTripsTheTypedReport(t *testing.T) {
	report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
	var out bytes.Buffer
	if err := RenderJSON(&out, report); err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	var back Report
	if err := json.Unmarshal(out.Bytes(), &back); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if back.Schema != Schema || back.Home != report.Home {
		t.Errorf("schema/home = %q/%q, want %q/%q", back.Schema, back.Home, Schema, report.Home)
	}
	if back.Dispatch != report.Dispatch || back.Headroom.CommitAvailable != report.Headroom.CommitAvailable {
		t.Errorf("dispatch/commit = %+v/%d, want %+v/%d", back.Dispatch, back.Headroom.CommitAvailable, report.Dispatch, report.Headroom.CommitAvailable)
	}
	if len(back.Stacks) != len(report.Stacks) || len(back.Servers) != len(report.Servers) {
		t.Errorf("stacks/servers = %d/%d, want %d/%d", len(back.Stacks), len(back.Servers), len(report.Stacks), len(report.Servers))
	}
	// The Markdown projection truncates a long working directory; the JSON one
	// must not, or the full value is lost.
	for index, server := range report.Servers {
		if back.Servers[index].WorkDir != server.WorkDir {
			t.Errorf("server %d work dir = %q, want the whole %q", index, back.Servers[index].WorkDir, server.WorkDir)
		}
	}
}

func TestTruncateKeepsShortValuesWhole(t *testing.T) {
	if got := Truncate("short", 40); got != "short" {
		t.Errorf("Truncate = %q, want it untouched", got)
	}
	if got := Truncate("abcdefghij", 8); got != "abcde..." {
		t.Errorf("Truncate = %q, want %q", got, "abcde...")
	}
}

// The local services section names each stack goblins services holds, who holds
// it, what goblins started of it and the memory it was measured to take, so the
// CEO sees a stack's cost before dispatching beside it.
func TestRenderMarkdownShowsEachLocalServicesStackWithItsHoldersAndMemory(t *testing.T) {
	at := time.Date(2026, 10, 8, 14, 2, 0, 0, time.UTC)
	report := Build("", Inventory{Services: services.Record{
		Engine: services.Engine{StartedByCEO: true, Since: at},
		Stacks: map[string]services.Stack{
			"PrecisionDocs-AI": {
				Project: "PrecisionDocs-AI", Owned: true, Since: at,
				Holders: []services.Hold{{Task: "pd-a", Since: at}, {Task: "pd-b", Since: at}},
				Cost:    services.Cost{Bytes: 2560 << 20, MeasuredAt: at},
			},
			"siqsermon":     {Project: "siqsermon", Started: []string{"redis"}, Holders: []services.Hold{{Task: "sermon-a", Since: at}}, Since: at},
			"peakCraftsman": {Project: "peakCraftsman", Cost: services.Cost{Bytes: 1 << 30, MeasuredAt: at}},
		},
	}})
	out := render(t, report)
	for _, want := range []string{
		"## Local services",
		"| Project | State | Held by | goblins started | Memory |",
		"| PrecisionDocs-AI | up since 2026-10-08T14:02:00Z | pd-a, pd-b | the whole stack | 2.5 GB, measured 2026-10-08T14:02:00Z |",
		"| peakCraftsman | down | nobody | - | 1.0 GB, measured 2026-10-08T14:02:00Z |",
		"| siqsermon | up since 2026-10-08T14:02:00Z | sermon-a | redis | not measured yet |",
		"goblins started the Docker engine at 2026-10-08T14:02:00Z for these stacks, and stops it once none of them runs.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q\n%s", want, out)
		}
	}
	containers, local := strings.Index(out, "## Containers"), strings.Index(out, "## Local services")
	if containers < 0 || local < containers {
		t.Errorf("Local services at %d, Containers at %d; want it right after the containers it runs as", local, containers)
	}
}

// A stack already running when goblins came is shared and never stopped by a
// release, and the report says so rather than naming nothing goblins started.
func TestRenderMarkdownSaysASharedStackIsNotCEOsToStop(t *testing.T) {
	report := Build("", Inventory{Services: services.Record{Stacks: map[string]services.Stack{
		"PrecisionDocs-AI": {Project: "PrecisionDocs-AI", Holders: []services.Hold{{Task: "pd-a"}}},
	}}})
	if out := render(t, report); !strings.Contains(out, "| PrecisionDocs-AI | up | pd-a | nothing, it was already running | not measured yet |") {
		t.Errorf("output does not name the shared stack as already running\n%s", out)
	}
}

// The verification store, which is outside the home, has its own row after
// the home in all, naming its folder, so its size is never taken for the
// home's: a store whose folder could not be named reads as not measured,
// never as nothing, and one read in part says so apart from the home.
func TestRenderMarkdownShowsTheVerificationStoreApartFromTheHome(t *testing.T) {
	store := systemPath(`C:\Users\o\AppData\Local\goblins\verify`)
	for name, row := range map[string]struct {
		folder      string
		incomplete  []string
		wantRow     string
		wantNote    string
		notWantNote string
	}{
		"a store read whole": {
			folder:      store,
			wantRow:     "| the verification store at " + store + " | 3.0 GB |",
			notWantNote: "could not be read",
		},
		"a store whose folder could not be named": {
			incomplete:  []string{"verification"},
			wantRow:     "| the verification store | not measured, as its folder could not be named |",
			notWantNote: "could not be read",
		},
		"a store read in part": {
			folder:      store,
			incomplete:  []string{"verification"},
			wantRow:     "| the verification store at " + store + " | 3.0 GB |",
			wantNote:    "Some of the verification store could not be read, so it holds at least the size shown.",
			notWantNote: "and the home in all, hold at least",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
			report.Storage.Verification = 3 << 30
			report.Storage.VerificationStore = row.folder
			report.Storage.Incomplete = row.incomplete

			// Act
			out := render(t, report)

			// Assert
			if home, at := strings.Index(out, "| the home in all |"), strings.Index(out, row.wantRow); home < 0 || at < home {
				t.Errorf("output is missing %q after the home in all\n%s", row.wantRow, out)
			}
			if row.wantNote != "" && !strings.Contains(out, row.wantNote) {
				t.Errorf("output is missing %q\n%s", row.wantNote, out)
			}
			if strings.Contains(out, row.notWantNote) {
				t.Errorf("output says %q, which this store does not call for\n%s", row.notWantNote, out)
			}
		})
	}
}

// A bucket the janitor could not read whole is named under the table, so its
// size reads as at least what is shown, and a home read whole says nothing.
func TestRenderMarkdownNamesTheBucketsReadOnlyInPart(t *testing.T) {
	// Arrange
	partial := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
	partial.Storage.Incomplete = []string{"state", `caches\go-build`}
	whole := Build(systemPath(`C:\dev\code-goblins`), reportFixture())

	// Act
	out, wholeOut := render(t, partial), render(t, whole)

	// Assert
	want := `Some entries could not be read, so these buckets, and the home in all, hold at least the size shown: state, caches\go-build.`
	if !strings.Contains(out, want) {
		t.Errorf("output is missing %q\n%s", want, out)
	}
	if strings.Contains(wholeOut, "could not be read, so these buckets") {
		t.Errorf("a home read whole names buckets read in part\n%s", wholeOut)
	}
}

// What the janitor's last sweep noted, as a cache trim it left for the next
// one, is said under its summary, since nothing else shows it.
func TestRenderMarkdownSaysWhatTheJanitorNoted(t *testing.T) {
	// Arrange
	report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
	report.Janitor = &janitor.Record{Time: time.Date(2026, 10, 14, 6, 0, 0, 0, time.UTC), Notes: []string{"the caches hold 21.0 GB, over their 20 GB cap, and are not trimmed, as the sweep took no turn in the machine's heavy line: goblins gate test (pid 4242) holds the machine's heavy line"}}

	// Act
	out := render(t, report)

	// Assert
	if want := "- note: the caches hold 21.0 GB, over their 20 GB cap, and are not trimmed, as the sweep took no turn in the machine's heavy line: goblins gate test (pid 4242) holds the machine's heavy line"; !strings.Contains(out, want) {
		t.Errorf("output is missing %q\n%s", want, out)
	}
}

// The home's last filing pass is shown beside the janitor's line, with how
// many folders wait, so a filing that stopped is seen the same day: on one
// home it stopped for a month while 992 finished folders waited and nothing
// said so.
func TestRenderMarkdownSaysWhenTheHomesDataWasLastFiled(t *testing.T) {
	cases := []struct {
		name   string
		filing *layout.Record
		want   []string
	}{
		{
			name: "never filed",
			want: []string{"The home's data has not been filed yet; the supervisor files a laid-out home's data every ten minutes."},
		},
		{
			name:   "filed with folders waiting",
			filing: &layout.Record{Time: time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC), Filed: 100, Waiting: 892},
			want:   []string{"The home's data was last filed at 2026-11-12T06:00:00Z: 100 folder(s) filed, 892 finished or stale folder(s) wait for a later pass."},
		},
		{
			name:   "could not file",
			filing: &layout.Record{Time: time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC), Waiting: 1, Error: "file g1: access denied"},
			want: []string{
				"The home's data was last filed at 2026-11-12T06:00:00Z: 0 folder(s) filed, 1 finished or stale folder(s) wait for a later pass.",
				"- could not file: file g1: access denied",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
			report.Filing = c.filing

			// Act
			out := render(t, report)

			// Assert
			for _, line := range c.want {
				if !strings.Contains(out, line) {
					t.Errorf("output is missing %q\n%s", line, out)
				}
			}
		})
	}
}

// The gate's home is named beside the home's buckets with what the janitor
// last measured there, since walking it takes minutes, and a home the
// janitor has not measured says so rather than showing nothing.
func TestRenderMarkdownShowsTheGateHomeTheJanitorMeasured(t *testing.T) {
	cases := []struct {
		name    string
		janitor *janitor.Record
		want    string
	}{
		{
			name:    "measured",
			janitor: &janitor.Record{Time: time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC), Gate: &janitor.GateHome{Folders: []string{systemPath(`C:\Users\o\.no-mistakes`), systemPath(`D:\DevDrive\no-mistakes`)}, Bytes: 55 << 30}},
			want:    systemPath(`| the gate's home at C:\Users\o\.no-mistakes and D:\DevDrive\no-mistakes, as the janitor measured it at 2026-11-12T06:00:00Z | 55.0 GB |`),
		},
		{
			name:    "never measured",
			janitor: &janitor.Record{Time: time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC)},
			want:    "| the gate's home | not measured yet; the janitor's hourly sweep measures it |",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
			report.Janitor = c.janitor

			// Act
			out := render(t, report)

			// Assert
			if !strings.Contains(out, c.want) {
				t.Errorf("output is missing %q\n%s", c.want, out)
			}
		})
	}
}

// The janitor's record names every bucket outside the home with its size:
// each part of the gate's home, each harness's data folder with the fleet's
// conversations among it, and what the sweep freed by kind (#3025).
func TestRenderMarkdownNamesTheGateHomesPartsTheHarnessesDataAndWhatWasFreed(t *testing.T) {
	// Arrange
	report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
	report.Janitor = &janitor.Record{
		Time: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC),
		Gate: &janitor.GateHome{Folders: []string{systemPath(`C:\Users\o\.no-mistakes`)}, Bytes: 30 << 30, Parts: map[string]int64{"tmp": 18 << 30, "repos": 12 << 30}},
		Buckets: janitor.Buckets{Harnesses: map[string]janitor.HarnessData{
			"claude": {Folder: systemPath(`C:\Users\o\.claude`), Bytes: 2 << 30, Conversations: 1 << 30},
		}},
		Removed: []janitor.Item{
			{Kind: "conversation", Bytes: 3 << 30},
			{Kind: "conversation", Bytes: 1 << 30},
			{Kind: "gate-move", Bytes: 16 << 30},
		},
	}

	// Act
	out := render(t, report)

	// Assert
	for _, line := range []string{
		"| the gate's home: tmp | 18.0 GB |",
		"| the gate's home: repos | 12.0 GB |",
		systemPath(`| claude's data at C:\Users\o\.claude, as the janitor measured it at 2026-12-01T06:00:00Z | 2.0 GB |`),
		"| claude's conversations held in the fleet's working folders | 1.0 GB |",
		"- freed from conversation: 4.0 GB",
		"- freed from gate-move: 16.0 GB",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("output is missing %q\n%s", line, out)
		}
	}
}

// A harness's data folder the janitor could not read all of holds at least
// the size it shows, as the gate's home does, and one read whole is shown as
// it is.
func TestRenderMarkdownSaysAHarnessesDataPartlyReadHoldsAtLeastItsSize(t *testing.T) {
	const note = "Some of pi's data could not be read, so it, and the fleet's conversations among it, hold at least the size shown."
	for name, isIncomplete := range map[string]bool{"partly read": true, "read whole": false} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
			report.Janitor = &janitor.Record{
				Time: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC),
				Buckets: janitor.Buckets{Harnesses: map[string]janitor.HarnessData{
					"pi": {Folder: systemPath(`C:\Users\o\.pi\agent`), Bytes: 1 << 30, Conversations: 1 << 29, IsIncomplete: isIncomplete},
				}},
			}

			// Act
			out := render(t, report)

			// Assert
			if hasNote := strings.Contains(out, note); hasNote != isIncomplete {
				t.Errorf("note shown = %v, want %v\n%s", hasNote, isIncomplete, out)
			}
		})
	}
}

// The janitor's sweep of processes is read here: what it ended as a
// terminal's own, and each process it left for the CEO with its pid, when it
// started, the memory of its tree and its command.
func TestRenderMarkdownNamesTheProcessesTheJanitorEndedAndLeft(t *testing.T) {
	// Arrange
	started := time.Date(2026, 10, 9, 14, 20, 0, 0, time.UTC)
	report := Build(systemPath(`C:\dev\code-goblins`), reportFixture())
	report.Janitor = &janitor.Record{Time: started.Add(time.Hour), Processes: janitor.ProcessSweep{
		Ended:   []janitor.ProcessItem{{PID: 18656, Started: started, Name: "node.exe", Owner: "cg-machine-resources", Memory: 11 << 20, Why: "its terminal cg-machine-resources is gone"}},
		Left:    []janitor.ProcessItem{{PID: 20872, Started: started, Name: "node.exe", Memory: 2560 << 20, Command: "node chrome-devtools-axi-bridge.js", Why: "a browser bridge nothing ties to an owner"}},
		Watched: []janitor.Watched{{PID: 7, Started: started, Since: started}},
	}}

	// Act
	out := render(t, report)

	// Assert
	for _, line := range []string{
		"It ended 1 process(es) proven a terminal's own, left 1 it could not prove, and watches 1 detached tree(s) of running terminals for an idle hour.",
		"- ended: pid 18656 node.exe of cg-machine-resources, 11.0 MB (its terminal cg-machine-resources is gone)",
		"- left: pid 20872 node.exe, started 2026-10-09T14:20:00Z, 2.5 GB, node chrome-devtools-axi-bridge.js (a browser bridge nothing ties to an owner)",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("output is missing %q", line)
		}
	}
}
