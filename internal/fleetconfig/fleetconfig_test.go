package fleetconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "fleet.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestReadRefusesAFileThatDoesNotMeanWhatItSays(t *testing.T) {
	for _, testCase := range []struct{ name, settings string }{
		{name: "null", settings: `null`},
		{name: "unknown key", settings: `{"maximum":4}`},
		{name: "two objects", settings: `{} {}`},
		// Goblin slots go by memory alone; a count of live goblins is no
		// setting, so a file that still sets one is refused, not obeyed.
		{name: "a live goblin count", settings: `{"max_live_goblins":128}`},
		{name: "a memory floor of 0", settings: `{"memory_floor_gb":0}`},
		{name: "a default answer wait under 0", settings: `{"default_answer_minutes":-1}`},
		{name: "a default answer wait that is no whole number", settings: `{"default_answer_minutes":2.5}`},
		{name: "a memory floor under 0", settings: `{"memory_floor_gb":-1}`},
		{name: "a memory floor that is no number", settings: `{"memory_floor_gb":"4"}`},
		{name: "a weekly floor under 0", settings: `{"weekly_floor_percent":{"claude":-1}}`},
		{name: "a weekly floor of the whole week", settings: `{"weekly_floor_percent":{"claude":100}}`},
		{name: "a weekly floor for a provider with no measured week", settings: `{"weekly_floor_percent":{"pi":0}}`},
		{name: "a weekly floor for a misspelt provider", settings: `{"weekly_floor_percent":{"Claude":0}}`},
		{name: "a weekly floor that is no number", settings: `{"weekly_floor_percent":{"claude":"0"}}`},
		{name: "a clean mark under 0", settings: `{"disk_clean_gb":-1}`},
		{name: "a tight caches cap of nothing", settings: `{"caches_tight_cap_gb":0}`},
		{name: "a goblin's folders size of nothing", settings: `{"goblin_disk_gb":0}`},
		{name: "a stale work age of 0 days", settings: `{"stale_work_days":0}`},
		{name: "a stale work age under 0 days", settings: `{"stale_work_days":-3}`},
		{name: "a stale work age that is no whole number", settings: `{"stale_work_days":1.5}`},
		{name: "a conversation retention of 0 days", settings: `{"conversation_days":0}`},
		{name: "a conversation retention under 0 days", settings: `{"conversation_days":-1}`},
		{name: "a Claude account name with capitals", settings: `{"claude_accounts":[{"name":"Two","folder":"relative"}]}`},
		{name: "a Claude account with no name", settings: `{"claude_accounts":[{"name":"","folder":"relative"}]}`},
		{name: "a Claude account folder that is no full path", settings: `{"claude_accounts":[{"name":"two","folder":"relative"}]}`},
		{name: "an OpenRouter cap of nothing", settings: `{"openrouter_cap":{"monthly_usd":0,"task_usd":0}}`},
		{name: "an OpenRouter cap with no task stop", settings: `{"openrouter_cap":{"monthly_usd":50}}`},
		{name: "an OpenRouter task stop past the monthly cap", settings: `{"openrouter_cap":{"monthly_usd":5,"task_usd":10}}`},
		{name: "a goblin connector that is no plugin server", settings: `{"claude_goblin_connectors":["mobbin"]}`},
		{name: "a goblin connector with no server part", settings: `{"claude_goblin_connectors":["plugin:mobbin"]}`},
		{name: "a processor line of nothing", settings: `{"resource_lines":{"processor_busy_percent":0}}`},
		{name: "a processor line past the whole processor", settings: `{"resource_lines":{"processor_busy_percent":101}}`},
		{name: "a memory line of nothing", settings: `{"resource_lines":{"memory_free_gb":0}}`},
		{name: "a file access line under 0", settings: `{"resource_lines":{"file_access_ms":-1}}`},
		{name: "a gate wait line of nothing", settings: `{"resource_lines":{"gate_wait_minutes":0}}`},
		{name: "a gate reply line of nothing", settings: `{"resource_lines":{"gate_reply_ms":0}}`},
		{name: "an unknown resource line", settings: `{"resource_lines":{"disk_queue":3}}`},
		{name: "a cloud task stall of nothing", settings: `{"cloud_places":{"stall_minutes":0}}`},
		{name: "a cloud task stall under 0", settings: `{"cloud_places":{"stall_minutes":-5}}`},
		{name: "an unknown cloud places setting", settings: `{"cloud_places":{"stall":10}}`},
		{name: "an unknown place budget setting", settings: `{"cloud_places":{"claude":{"most":2}}}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := writeSettings(t, testCase.settings)

			// Act
			_, err := Read(root)

			// Assert
			if err == nil {
				t.Fatalf("%s was read as settings", testCase.settings)
			}
		})
	}
}

func TestMemoryFloorIsFourGigabytesUnlessTheFileSetsIt(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           float64
	}{
		{name: "no file", want: 4},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, want: 4},
		{name: "a file that sets it", settings: `{"memory_floor_gb":6.5}`, want: 6.5},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.MemoryFloorGB != testCase.want {
				t.Fatalf("memory floor %v, err %v, want %v", settings.MemoryFloorGB, err, testCase.want)
			}
		})
	}
}

// A goblin's low-stakes question is answered with its own recommendation
// after 10 minutes unless the file sets another wait, and 0 turns it off
// (#3172).
func TestDefaultAnswerWaitIsTenMinutesUnlessTheFileSetsIt(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           int
	}{
		{name: "no file", want: 10},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, want: 10},
		{name: "a file that sets it", settings: `{"default_answer_minutes":25}`, want: 25},
		{name: "a file that turns it off", settings: `{"default_answer_minutes":0}`, want: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.DefaultAnswerMinutes != testCase.want {
				t.Fatalf("default answer wait %v, err %v, want %v", settings.DefaultAnswerMinutes, err, testCase.want)
			}
		})
	}
}

func TestReadWithoutAFileIsTheDefaults(t *testing.T) {
	settings, err := Read(t.TempDir())

	if err != nil || settings.DiskFloorGB != Defaults().DiskFloorGB {
		t.Fatalf("settings=%+v err=%v, want the defaults", settings, err)
	}
}

// A home that never set the clean mark or the tight caches cap cleans at once
// from 25 GB free, ten above the floor, and trims the caches to 10 GB there;
// a floor or a cap it set past either keeps that mark meaning what it says:
// cleaning starts no later than the floor, and the tight cap never trims less
// than the cap.
func TestCleanMarkAndTightCapFollowTheFloorAndTheCap(t *testing.T) {
	for _, testCase := range []struct {
		name, settings     string
		wantMark           float64
		wantCap, wantLoose float64
		wantGoblinDisk     float64
	}{
		{name: "the defaults", settings: `{}`, wantMark: 25, wantCap: 10, wantLoose: 20, wantGoblinDisk: 5},
		{name: "a floor above the clean mark", settings: `{"disk_floor_gb":30,"disk_wake_gb":10}`, wantMark: 30, wantCap: 10, wantLoose: 20, wantGoblinDisk: 5},
		{name: "a cap under the tight cap", settings: `{"caches_cap_gb":6}`, wantMark: 25, wantCap: 6, wantLoose: 6, wantGoblinDisk: 5},
		{name: "every mark set", settings: `{"disk_clean_gb":40,"caches_tight_cap_gb":3,"goblin_disk_gb":8}`, wantMark: 40, wantCap: 3, wantLoose: 20, wantGoblinDisk: 8},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := writeSettings(t, testCase.settings)

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if got := settings.CleanMark(); got != Bytes(testCase.wantMark) {
				t.Errorf("CleanMark() = %d, want %.0f GB", got, testCase.wantMark)
			}
			if got := settings.CachesCap(true); got != testCase.wantCap {
				t.Errorf("CachesCap(tight) = %v, want %v", got, testCase.wantCap)
			}
			if got := settings.CachesCap(false); got != testCase.wantLoose {
				t.Errorf("CachesCap(not tight) = %v, want %v", got, testCase.wantLoose)
			}
			if settings.GoblinDiskGB != testCase.wantGoblinDisk {
				t.Errorf("GoblinDiskGB = %v, want %v", settings.GoblinDiskGB, testCase.wantGoblinDisk)
			}
		})
	}
}

// The Overlord, 2026-10-09: "keep using claude until at 0". A home that never
// set a provider's floor keeps 5 percent of its week back, and one provider's
// floor leaves every other provider at its own.
func TestWeeklyFloorIsEachProvidersOwnWithFivePercentAsTheDefault(t *testing.T) {
	for _, testCase := range []struct {
		name, settings        string
		wantClaude, wantCodex float64
	}{
		{name: "no file", wantClaude: 5, wantCodex: 5},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, wantClaude: 5, wantCodex: 5},
		{name: "claude at 0", settings: `{"weekly_floor_percent":{"claude":0}}`, wantClaude: 0, wantCodex: 5},
		{name: "codex at 2.5", settings: `{"weekly_floor_percent":{"codex":2.5}}`, wantClaude: 5, wantCodex: 2.5},
		{name: "both set", settings: `{"weekly_floor_percent":{"claude":0,"codex":10}}`, wantClaude: 0, wantCodex: 10},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if claude, codex := settings.WeeklyFloor("claude"), settings.WeeklyFloor("codex"); claude != testCase.wantClaude || codex != testCase.wantCodex {
				t.Fatalf("floors claude=%v codex=%v, want claude=%v codex=%v", claude, codex, testCase.wantClaude, testCase.wantCodex)
			}
		})
	}
}

func TestSetWeeklyFloorKeepsEverySettingButTheOneItSets(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		wantDiskFloor  float64
		wantOwners     string
		wantCodex      float64
	}{
		{name: "no file", wantDiskFloor: 15, wantCodex: 5},
		{name: "other settings and codex's floor", settings: `{"disk_floor_gb":20,"github_owners":["my-org"],"weekly_floor_percent":{"codex":3}}`, wantDiskFloor: 20, wantOwners: "my-org", wantCodex: 3},
		{name: "claude's floor set before", settings: `{"weekly_floor_percent":{"claude":7}}`, wantDiskFloor: 15, wantCodex: 5},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			err := SetWeeklyFloor(root, "claude", 0)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			settings, err := Read(root)
			if err != nil {
				t.Fatal(err)
			}
			if settings.WeeklyFloor("claude") != 0 || settings.WeeklyFloor("codex") != testCase.wantCodex || settings.DiskFloorGB != testCase.wantDiskFloor || strings.Join(settings.GitHubOwners, ",") != testCase.wantOwners {
				t.Fatalf("after SetWeeklyFloor Read gave %+v", settings)
			}
		})
	}
}

func TestSetWeeklyFloorRefusesWhatReadWouldRefuseAndWritesNothing(t *testing.T) {
	for _, testCase := range []struct {
		name, provider string
		percent        float64
	}{
		{name: "under 0", provider: "claude", percent: -1},
		{name: "the whole week", provider: "claude", percent: 100},
		{name: "a provider with no measured week", provider: "pi", percent: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			const before = `{"disk_floor_gb":20}`
			root := writeSettings(t, before)

			// Act
			err := SetWeeklyFloor(root, testCase.provider, testCase.percent)

			// Assert
			data, readErr := os.ReadFile(filepath.Join(root, "config", "fleet.json"))
			if err == nil || readErr != nil || string(data) != before {
				t.Fatalf("err=%v, file %s (%v); want a refusal and the file untouched", err, data, readErr)
			}
		})
	}
}

func TestSetWeeklyFloorLeavesAFileReadRefusesAsItWas(t *testing.T) {
	const before = `{"max_live_goblins":128}`
	root := writeSettings(t, before)

	err := SetWeeklyFloor(root, "claude", 0)

	data, readErr := os.ReadFile(filepath.Join(root, "config", "fleet.json"))
	if err == nil || readErr != nil || string(data) != before {
		t.Fatalf("err=%v, file %s (%v); want a refusal and the file untouched", err, data, readErr)
	}
}

// The live home held {"max_live_goblins":128} when goblin slots went to
// memory alone, and Read refuses a key it does not know, so an upgrade that
// left it there would refuse every start. RetireKeys takes it out and keeps
// the rest; a file it cannot read as one object is left for Read to report.
func TestRetireKeysTakesOutOnlyRetiredSettings(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		isTaken        bool
		wantFloor      float64
	}{
		{name: "the count beside another setting", settings: `{"max_live_goblins":128,"disk_floor_gb":20}`, isTaken: true, wantFloor: 20},
		{name: "the count alone", settings: `{"max_live_goblins":128}`, isTaken: true, wantFloor: 15},
		{name: "no retired key", settings: `{"disk_floor_gb":20}`, wantFloor: 20},
		{name: "not one object", settings: `{} {}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := writeSettings(t, testCase.settings)
			path := filepath.Join(root, "config", "fleet.json")

			// Act
			said, err := RetireKeys(root)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !testCase.isTaken {
				if said != "" || string(data) != testCase.settings {
					t.Fatalf("said %q and left %s, want the file untouched", said, data)
				}
				return
			}
			if !strings.Contains(said, "max_live_goblins") || !strings.Contains(said, "memory") || strings.Contains(string(data), "max_live_goblins") {
				t.Fatalf("said %q and left %s, want the count taken out and named", said, data)
			}
			settings, err := Read(root)
			if err != nil || settings.DiskFloorGB != testCase.wantFloor {
				t.Fatalf("after RetireKeys Read gave %+v, %v; want disk_floor_gb %v", settings, err, testCase.wantFloor)
			}
		})
	}
}

func TestRetireKeysWithoutAFileWritesNone(t *testing.T) {
	root := t.TempDir()

	said, err := RetireKeys(root)

	if _, statErr := os.Stat(filepath.Join(root, "config", "fleet.json")); said != "" || err != nil || !os.IsNotExist(statErr) {
		t.Fatalf("said %q, err %v, file %v; want nothing said and no file", said, err, statErr)
	}
}

// Stream goblins are a private opt-in (#2374): a home that never names the
// setting starts every goblin in its terminal, and only one that turns it on
// starts Claude Code goblins on stream-json pipes.
func TestClaudeGoblinsOnStreamIsOffUnlessAHomeTurnsItOn(t *testing.T) {
	for _, testCase := range []struct {
		name, content string
		want          bool
	}{
		{"a home with settings of its own", `{"disk_floor_gb": 20}`, false},
		{"a home that turns it off", `{"claude_goblins_on_stream": false}`, false},
		{"a home that turns it on", `{"claude_goblins_on_stream": true}`, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := writeSettings(t, testCase.content)

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.ClaudeGoblinsOnStream != testCase.want {
				t.Errorf("ClaudeGoblinsOnStream = %v, %v; want %v", settings.ClaudeGoblinsOnStream, err, testCase.want)
			}
		})
	}
	if Defaults().ClaudeGoblinsOnStream {
		t.Error("the defaults start Claude Code goblins on stream-json pipes")
	}
}

func TestEveryClaudeGoblinIsGivenMobbinUnlessTheFileSaysOtherwise(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           []string
	}{
		{name: "no file", want: []string{"plugin:mobbin:mobbin"}},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, want: []string{"plugin:mobbin:mobbin"}},
		{name: "a file that names others", settings: `{"claude_goblin_connectors":["plugin:figma:figma","plugin:mobbin:mobbin"]}`, want: []string{"plugin:figma:figma", "plugin:mobbin:mobbin"}},
		{name: "a file that names none", settings: `{"claude_goblin_connectors":[]}`, want: []string{}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || strings.Join(settings.ClaudeGoblinConnectors, ",") != strings.Join(testCase.want, ",") {
				t.Fatalf("goblin connectors %q, err %v, want %q", settings.ClaudeGoblinConnectors, err, testCase.want)
			}
		})
	}
}

func TestStaleWorkDaysIsSevenUnlessTheFileSetsIt(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           int
	}{
		{name: "no file", want: 7},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, want: 7},
		{name: "a file that sets it", settings: `{"stale_work_days":14}`, want: 14},
		{name: "a file that sets the least", settings: `{"stale_work_days":1}`, want: 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.StaleWorkDays != testCase.want {
				t.Fatalf("stale work days %v, err %v, want %v", settings.StaleWorkDays, err, testCase.want)
			}
		})
	}
}

func TestAddClaudeAccountKeepsEverySettingAndAddsItLast(t *testing.T) {
	// Arrange
	one, two := t.TempDir(), t.TempDir()
	before, err := json.Marshal(map[string]any{"disk_floor_gb": 20, "claude_accounts": []ClaudeAccount{{Name: "one", Folder: one}}})
	if err != nil {
		t.Fatal(err)
	}
	root := writeSettings(t, string(before))

	// Act
	err = AddClaudeAccount(root, ClaudeAccount{Name: "two", Folder: two})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	settings, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if settings.DiskFloorGB != 20 || len(settings.ClaudeAccounts) != 2 || settings.ClaudeAccounts[0].Name != "one" || settings.ClaudeAccounts[1] != (ClaudeAccount{Name: "two", Folder: two}) {
		t.Fatalf("after AddClaudeAccount Read gave %+v", settings)
	}
	if account, found := settings.ClaudeAccount("two"); !found || account.Folder != two {
		t.Fatalf("ClaudeAccount(two) = %+v, %v", account, found)
	}
}

func TestAddClaudeAccountRefusesASharedNameOrFolderAndWritesNothing(t *testing.T) {
	one := t.TempDir()
	for _, testCase := range []struct {
		name    string
		account ClaudeAccount
	}{
		{name: "the same name", account: ClaudeAccount{Name: "one", Folder: t.TempDir()}},
		{name: "the same folder", account: ClaudeAccount{Name: "two", Folder: one}},
		{name: "the same folder with a trailing separator", account: ClaudeAccount{Name: "two", Folder: one + string(filepath.Separator)}},
		{name: "a folder that is no full path", account: ClaudeAccount{Name: "two", Folder: "two"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			before, err := json.Marshal(map[string]any{"claude_accounts": []ClaudeAccount{{Name: "one", Folder: one}}})
			if err != nil {
				t.Fatal(err)
			}
			root := writeSettings(t, string(before))

			// Act
			err = AddClaudeAccount(root, testCase.account)

			// Assert
			data, readErr := os.ReadFile(filepath.Join(root, "config", "fleet.json"))
			if err == nil || readErr != nil || string(data) != string(before) {
				t.Fatalf("err=%v, file %s (%v); want a refusal and the file untouched", err, data, readErr)
			}
		})
	}
}

func TestSetOpenRouterCapSetsAndTakesOutTheCapKeepingEveryOtherSetting(t *testing.T) {
	// Arrange
	root := writeSettings(t, `{"disk_floor_gb":20}`)

	// Act
	setErr := SetOpenRouterCap(root, &OpenRouterCap{MonthlyUSD: 50, TaskUSD: 5})
	set, readErr := Read(root)
	offErr := SetOpenRouterCap(root, nil)
	off, offReadErr := Read(root)

	// Assert
	if err := errors.Join(setErr, readErr, offErr, offReadErr); err != nil {
		t.Fatal(err)
	}
	if set.OpenRouterCap == nil || *set.OpenRouterCap != (OpenRouterCap{MonthlyUSD: 50, TaskUSD: 5}) || set.DiskFloorGB != 20 {
		t.Fatalf("set gave %+v, want the cap and the disk floor kept", set)
	}
	if off.OpenRouterCap != nil || off.DiskFloorGB != 20 {
		t.Fatalf("off gave %+v, want no cap and the disk floor kept", off)
	}
}

func TestConversationDaysIsSevenUnlessTheFileSetsIt(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           int
	}{
		{name: "no file", want: 7},
		{name: "a file without the setting", settings: `{"disk_floor_gb":20}`, want: 7},
		{name: "a file that sets it", settings: `{"conversation_days":30}`, want: 30},
		{name: "a file that sets the least", settings: `{"conversation_days":1}`, want: 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.ConversationDays != testCase.want {
				t.Fatalf("conversation days %v, err %v, want %v", settings.ConversationDays, err, testCase.want)
			}
		})
	}
}

// Each line of the watch of the machine has its default, and a file that sets
// one line keeps the default of every other.
func TestResourceLinesKeepTheirDefaultsUnlessTheFileSetsThem(t *testing.T) {
	defaults := ResourceLines{ProcessorBusyPercent: 90, MemoryFreeGB: 6, FileAccessMS: 1000, GateWaitMinutes: 30, GateReplyMS: 1000}
	setOne := defaults
	setOne.FileAccessMS = 250
	for _, testCase := range []struct {
		name, settings string
		want           ResourceLines
	}{
		{name: "no file", want: defaults},
		{name: "a file without them", settings: `{"disk_floor_gb":20}`, want: defaults},
		{name: "a file that sets one", settings: `{"resource_lines":{"file_access_ms":250}}`, want: setOne},
		{name: "a file that sets all", settings: `{"resource_lines":{"processor_busy_percent":100,"memory_free_gb":8,"file_access_ms":500,"gate_wait_minutes":45,"gate_reply_ms":2000}}`, want: ResourceLines{ProcessorBusyPercent: 100, MemoryFreeGB: 8, FileAccessMS: 500, GateWaitMinutes: 45, GateReplyMS: 2000}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.ResourceLines != testCase.want {
				t.Fatalf("resource lines %+v, err %v, want %+v", settings.ResourceLines, err, testCase.want)
			}
		})
	}
}

// A cloud task's stall is 45 minutes unless the file sets it, and a file that
// names cloud_places without it keeps the default.
func TestCloudPlacesStallMinutesIs45UnlessTheFileSetsIt(t *testing.T) {
	for _, testCase := range []struct {
		name, settings string
		want           int
	}{
		{name: "no file", want: 45},
		{name: "a file without cloud_places", settings: `{"disk_floor_gb":20}`, want: 45},
		{name: "a file with cloud_places and no stall", settings: `{"cloud_places":{}}`, want: 45},
		{name: "a file that sets it", settings: `{"cloud_places":{"stall_minutes":20}}`, want: 20},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			if err != nil || settings.CloudPlaces.StallMinutes != testCase.want {
				t.Fatalf("stall minutes %d, err %v, want %d", settings.CloudPlaces.StallMinutes, err, testCase.want)
			}
		})
	}
}

func TestReadNamesCloudPlacesStallMinutesWhenItIsUnder1(t *testing.T) {
	// Arrange
	root := writeSettings(t, `{"cloud_places":{"stall_minutes":0}}`)

	// Act
	_, err := Read(root)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "cloud_places: stall_minutes") {
		t.Fatalf("err %v, want one naming cloud_places: stall_minutes", err)
	}
}

// A place's budget is 2 Claude sessions per account, 2 Codex tasks and 4
// runner runs for the whole home unless the file sets it, and a file that
// sets one budget, or only stall_minutes, keeps the others' defaults.
func TestCloudPlacesBudgetsAre2And2And4UnlessTheFileSetsThem(t *testing.T) {
	for name, testCase := range map[string]struct {
		settings                                     string
		wantClaude, wantCodex, wantRunner, wantStall int
	}{
		"no file":                             {wantClaude: 2, wantCodex: 2, wantRunner: 4, wantStall: 45},
		"a file without cloud_places":         {settings: `{"disk_floor_gb":20}`, wantClaude: 2, wantCodex: 2, wantRunner: 4, wantStall: 45},
		"cloud_places with only the stall":    {settings: `{"cloud_places":{"stall_minutes":20}}`, wantClaude: 2, wantCodex: 2, wantRunner: 4, wantStall: 20},
		"cloud_places with only Claude's":     {settings: `{"cloud_places":{"claude":{"most_running":5}}}`, wantClaude: 5, wantCodex: 2, wantRunner: 4, wantStall: 45},
		"cloud_places with only the runner's": {settings: `{"cloud_places":{"github_runner":{"most_running":10}}}`, wantClaude: 2, wantCodex: 2, wantRunner: 10, wantStall: 45},
		"a budget object that sets nothing":   {settings: `{"cloud_places":{"codex":{}}}`, wantClaude: 2, wantCodex: 2, wantRunner: 4, wantStall: 45},
		"every budget set":                    {settings: `{"cloud_places":{"stall_minutes":30,"claude":{"most_running":1},"codex":{"most_running":3},"github_runner":{"most_running":6}}}`, wantClaude: 1, wantCodex: 3, wantRunner: 6, wantStall: 30},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			root := t.TempDir()
			if testCase.settings != "" {
				root = writeSettings(t, testCase.settings)
			}

			// Act
			settings, err := Read(root)

			// Assert
			places := settings.CloudPlaces
			if err != nil || places.Claude.MostRunning != testCase.wantClaude || places.Codex.MostRunning != testCase.wantCodex || places.GitHubRunner.MostRunning != testCase.wantRunner || places.StallMinutes != testCase.wantStall {
				t.Fatalf("budgets claude %d, codex %d, runner %d, stall %d, err %v, want %d, %d, %d, %d", places.Claude.MostRunning, places.Codex.MostRunning, places.GitHubRunner.MostRunning, places.StallMinutes, err, testCase.wantClaude, testCase.wantCodex, testCase.wantRunner, testCase.wantStall)
			}
		})
	}
}

func TestReadNamesTheCloudPlaceWhoseBudgetIsUnder1(t *testing.T) {
	for name, testCase := range map[string]struct {
		settings, want string
	}{
		"Claude's of nothing":     {`{"cloud_places":{"claude":{"most_running":0}}}`, "cloud_places: claude: most_running must be at least 1"},
		"Claude's under 0":        {`{"cloud_places":{"claude":{"most_running":-1}}}`, "cloud_places: claude: most_running must be at least 1"},
		"Codex's of nothing":      {`{"cloud_places":{"codex":{"most_running":0}}}`, "cloud_places: codex: most_running must be at least 1"},
		"the runner's of nothing": {`{"cloud_places":{"github_runner":{"most_running":0}}}`, "cloud_places: github_runner: most_running must be at least 1"},
		"the runner's under 0":    {`{"cloud_places":{"github_runner":{"most_running":-4}}}`, "cloud_places: github_runner: most_running must be at least 1"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			root := writeSettings(t, testCase.settings)

			// Act
			_, err := Read(root)

			// Assert
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("err %v, want one naming %q", err, testCase.want)
			}
		})
	}
}
