// Package fleetconfig reads the fleet's machine settings, config/fleet.json in
// the home: whether the board looks for a newer release, the free memory and
// the free disk under which no goblin or gate starts, the lower mark at which
// the CEO is woken and the higher one under which the janitor frees what is
// safe at once, how large the shared caches may grow, and a goblin's folders
// before it is told to clear what it can rebuild, which temporary folders the janitor
// treats as the fleet's leaks, the GitHub organizations whose pull requests
// the fleet watches as its own, the part of each provider's weekly allowance
// the fleet keeps back, the Claude accounts goblins run on, the browser
// sign-in connectors every Claude goblin is given, and the lines of the
// supervisor's watch of the machine. How many
// goblins run is no setting:
// memory alone decides it. A missing file is the defaults; a file that does
// not mean what it says is refused rather than half read.
package fleetconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
)

// Settings are config/fleet.json.
type Settings struct {
	// MemoryFloorGB is the free memory, in gigabytes, the fleet keeps: no
	// goblin starts or resumes, and no gate turn begins, once memory or commit
	// reads under it.
	MemoryFloorGB float64 `json:"memory_floor_gb"`
	// DiskFloorGB is the free disk, in gigabytes, under which spawn, Start,
	// Resume and gate test runs are refused.
	DiskFloorGB float64 `json:"disk_floor_gb"`
	// DiskWakeGB is the lower mark under which the CEO is woken.
	DiskWakeGB float64 `json:"disk_wake_gb"`
	// DiskCleanGB is the free disk, in gigabytes, under which the janitor
	// frees what is safe at once; see CleanMark.
	DiskCleanGB float64 `json:"disk_clean_gb"`
	// CachesCapGB is the size, in gigabytes, the home's caches folder is
	// trimmed back under.
	CachesCapGB float64 `json:"caches_cap_gb"`
	// CachesTightCapGB is the size, in gigabytes, the caches folder is
	// trimmed back under while free disk is under the clean mark; see
	// CachesCap.
	CachesTightCapGB float64 `json:"caches_tight_cap_gb"`
	// GoblinDiskGB is the size, in gigabytes, of a task's worktrees or of its
	// scratch folder past which its live goblin is told, once, to clear what
	// it can rebuild.
	GoblinDiskGB float64 `json:"goblin_disk_gb"`
	// TempPatterns name the folders the fleet's tests and tools leave behind
	// in the machine's temporary folder, scratch\.tmp and the gate's tmp, as
	// filepath.Match patterns.
	TempPatterns []string `json:"temp_patterns"`
	// CheckForUpdates lets the board look for a newer release of Code
	// Goblins when it starts and every few hours; false turns the look off.
	CheckForUpdates bool `json:"check_for_updates"`
	// GitHubOwners name the GitHub organizations, and any account besides
	// the one gh works as, whose repositories the fleet owns: a teammate's
	// pull request there is watched as the fleet's own are, and goblins issue
	// file files a root issue only there.
	GitHubOwners []string `json:"github_owners"`
	// WeeklyFloorPercent is, by provider, the percent of its weekly
	// allowance the fleet keeps back: once that little is left, its goblins
	// pause and none starts until the week resets. A provider it does not
	// name keeps DefaultWeeklyFloorPercent back; read it with WeeklyFloor.
	WeeklyFloorPercent map[string]float64 `json:"weekly_floor_percent"`
	// ClaudeGoblinsOnStream starts each Claude Code goblin as claude -p on
	// stream-json pipes rather than in a terminal, where its start proves
	// the session runs on the owner's sign-in with his hooks, skills and
	// CLAUDE.md; any other start stays in the terminal. It is off unless a
	// home sets it, and no release turns it on (#2374).
	ClaudeGoblinsOnStream bool `json:"claude_goblins_on_stream"`
	// StaleWorkDays is the days a paused task or a held backlog row may go
	// without activity before the work review calls it stale.
	StaleWorkDays int `json:"stale_work_days"`
	// ConversationDays is the days nothing may be written in a harness's
	// conversations held in a working folder of the fleet's before the
	// janitor removes them, once no live or paused task holds that folder.
	ConversationDays int `json:"conversation_days"`
	// DefaultAnswerMinutes is how long a goblin's low-stakes question waits
	// for the CEO before the supervisor answers it with the goblin's own
	// recommended option (#3172). 0 turns it off.
	DefaultAnswerMinutes int `json:"default_answer_minutes"`
	// ClaudeAccounts are the Claude accounts goblins run on, each signed in
	// to a Claude Code folder of its own, each with its own week, which
	// keeps the claude floor back (#3032). A home that names none runs every
	// Claude goblin on the sign-in its environment names.
	ClaudeAccounts []ClaudeAccount `json:"claude_accounts"`
	// OpenRouterCap is the dollars goblins may spend over OpenRouter, which
	// the routing table's last resort lane runs on once every Claude account
	// is at its floor (#3033). Nil keeps that lane off: the amount is the
	// Overlord's to set.
	OpenRouterCap *OpenRouterCap `json:"openrouter_cap"`
	// ClaudeGoblinConnectors name the browser sign-in connectors every
	// Claude Code goblin is given with no brief naming them, by the names
	// Claude Code gives a plugin's server, plugin:<plugin>:<server> (#3204).
	// One reaches a goblin only while it is signed in on this PC, and an
	// empty list gives none.
	ClaudeGoblinConnectors []string `json:"claude_goblin_connectors"`
	// ResourceLines are the lines the supervisor's watch of the machine holds
	// each measure to (#3214). A key it leaves out keeps its default.
	ResourceLines ResourceLines `json:"resource_lines"`
	// CloudPlaces are the settings of the supervisor's watch of tasks at
	// cloud places (#3400). A key it leaves out keeps its default.
	CloudPlaces CloudPlaces `json:"cloud_places"`
}

// CloudPlaces are the settings of the watch of tasks at cloud places.
type CloudPlaces struct {
	// StallMinutes is how long a cloud task may stay queued, or its pull
	// request's failed checks stand unmoved, before the CEO is woken.
	StallMinutes int `json:"stall_minutes"`
	// Claude is the budget of Claude Code cloud sessions per Claude account,
	// since a session shares its account's week with that account's goblins.
	Claude PlaceBudget `json:"claude"`
	// Codex is the budget of Codex cloud tasks.
	Codex PlaceBudget `json:"codex"`
	// GitHubRunner is the budget of runner runs across every repository of
	// the home, since GitHub Free's 20 concurrent jobs are shared by all of
	// them and by CI.
	GitHubRunner PlaceBudget `json:"github_runner"`
}

// PlaceBudget is how much one cloud place takes at once.
type PlaceBudget struct {
	// MostRunning is how many tasks may be starting or working at the place
	// together, and a start never takes it past that.
	MostRunning int `json:"most_running"`
}

// ResourceLines are the lines of the supervisor's watch of the machine: a
// measure past its line on two samples in a row wakes the CEO once and shows
// on the board, and back on its side on two samples in a row wakes him once
// more.
type ResourceLines struct {
	// ProcessorBusyPercent is the share of the performance cores busy, in
	// percent, at or over which the processors are past their line.
	ProcessorBusyPercent float64 `json:"processor_busy_percent"`
	// MemoryFreeGB is the free memory or commit, in gigabytes, under which
	// memory is past its line.
	MemoryFreeGB float64 `json:"memory_free_gb"`
	// FileAccessMS is how long, in milliseconds, one look at a folder of the
	// fleet's may take before file access on its drive is past its line.
	FileAccessMS float64 `json:"file_access_ms"`
	// GateWaitMinutes is how long a run may wait in the machine's heavy line
	// before the line's wait is past its line.
	GateWaitMinutes float64 `json:"gate_wait_minutes"`
	// GateReplyMS is how long, in milliseconds, the gate daemon may take to
	// answer a health call before its reply is past its line.
	GateReplyMS float64 `json:"gate_reply_ms"`
}

// OpenRouterCap is what goblins may spend over OpenRouter: MonthlyUSD in a
// calendar month as the key's own spend reads it, past which the last resort
// lane is refused, and TaskUSD in one goblin's session, past which it is
// told to stop at a safe point and ask.
type OpenRouterCap struct {
	MonthlyUSD float64 `json:"monthly_usd"`
	TaskUSD    float64 `json:"task_usd"`
}

// ClaudeAccount is one Claude account goblins run on.
type ClaudeAccount struct {
	// Name is the fleet's name for it: lowercase letters, digits and dashes.
	Name string `json:"name"`
	// Folder is the Claude Code folder it is signed in to, which its goblins
	// start with as their CLAUDE_CONFIG_DIR.
	Folder string `json:"folder"`
}

// ClaudeAccount is the account named name.
func (s Settings) ClaudeAccount(name string) (ClaudeAccount, bool) {
	for _, account := range s.ClaudeAccounts {
		if account.Name == name {
			return account, true
		}
	}
	return ClaudeAccount{}, false
}

// AccountName is the form of a Claude account's name.
var AccountName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)

// CleanMark is the free disk, in bytes, under which the janitor frees what is
// safe at once: disk_clean_gb, or the floor when that is higher, so cleaning
// starts no later than starts stop.
func (s Settings) CleanMark() uint64 {
	return Bytes(max(s.DiskCleanGB, s.DiskFloorGB))
}

// CachesCap is the size, in gigabytes, the caches are trimmed back under:
// caches_cap_gb, and while free disk is under the clean mark
// caches_tight_cap_gb, or caches_cap_gb when that is lower.
func (s Settings) CachesCap(isTight bool) float64 {
	if isTight {
		return min(s.CachesTightCapGB, s.CachesCapGB)
	}
	return s.CachesCapGB
}

// DefaultWeeklyFloorPercent is the part of a provider's week a home that never
// set its floor keeps back.
const DefaultWeeklyFloorPercent = 5

// WeeklyFloorProviders are the providers whose week the fleet measures, the
// only ones a floor can be set for.
var WeeklyFloorProviders = []string{"claude", "codex"}

// WeeklyFloor is the percent of provider's weekly allowance the fleet keeps
// back. At 0 it keeps none: goblins run on the week until the provider itself
// refuses. provider may name one of its accounts as quota.Allowance does,
// claude:<account>, which keeps claude's floor.
func (s Settings) WeeklyFloor(provider string) float64 {
	provider, _, _ = strings.Cut(provider, ":")
	if floor, isSet := s.WeeklyFloorPercent[provider]; isSet {
		return floor
	}
	return DefaultWeeklyFloorPercent
}

// Defaults are the settings a home with no config/fleet.json runs under.
func Defaults() Settings {
	return Settings{
		MemoryFloorGB:    4,
		DiskFloorGB:      15,
		DiskWakeGB:       10,
		DiskCleanGB:      25,
		CachesCapGB:      20,
		CachesTightCapGB: 10,
		GoblinDiskGB:     5,
		// The leaks the CEO removed by hand on 2026-10-02: Go test homes,
		// Go's own build folders, goblins fixtures, Playwright and Chrome
		// profiles, audit runs and PrecisionDocs test homes.
		TempPatterns:     []string{"Test*", "go-build*", "ceo-*", "playwright*", "scoped_dir*", "fallow-audit*", "pd-*"},
		CheckForUpdates:  true,
		StaleWorkDays:    7,
		ConversationDays: 7,
		// Most questions a goblin parks on end with the CEO choosing the
		// option the goblin recommended, so ten minutes of the CEO's silence
		// buys nothing more on a low-stakes one.
		DefaultAnswerMinutes: 10,
		// The Overlord, 2026-12-03: "Make sure all goblins inherit mobbin
		// plugin".
		ClaudeGoblinConnectors: []string{"plugin:mobbin:mobbin"},
		// A look at a folder takes about 0.1 ms and a health call to the gate
		// daemon about 30 ms on the Overlord's PC (2026-12-02), and no-mistakes
		// gives up on a health reply after 250 ms; the line's aging limit puts a
		// goblin's own turn first after 20 minutes; and memory_free_gb sits 2 GB
		// over the memory floor, room for a start and its settling.
		ResourceLines: ResourceLines{ProcessorBusyPercent: 90, MemoryFreeGB: 6, FileAccessMS: 1000, GateWaitMinutes: 30, GateReplyMS: 1000},
		CloudPlaces:   CloudPlaces{StallMinutes: 45, Claude: PlaceBudget{MostRunning: 2}, Codex: PlaceBudget{MostRunning: 2}, GitHubRunner: PlaceBudget{MostRunning: 4}},
	}
}

// retiredKeys are settings an older build read and this one does not, with
// why. Read refuses a key it does not know, so an install or an update takes
// these out of a home's file, never leaving every read, and with it every
// start, refusing a setting the Overlord's home was given before.
var retiredKeys = []struct{ key, why string }{
	{"max_live_goblins", "goblin slots go by memory alone"},
}

// RetireKeys takes out of root's config/fleet.json the keys this build no
// longer reads, keeps every other key as it was, and says what it took out,
// or nothing when there was nothing to take. A missing file, and one that is
// not one JSON object, is left for Read to report.
func RetireKeys(root string) (string, error) {
	path := filepath.Join(root, "config", "fleet.json")
	data, err := fsx.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(data, &settings); err != nil || settings == nil {
		return "", nil
	}
	var taken []string
	for _, retired := range retiredKeys {
		if _, found := settings[retired.key]; found {
			delete(settings, retired.key)
			taken = append(taken, retired.key+" ("+retired.why+")")
		}
	}
	if len(taken) == 0 {
		return "", nil
	}
	kept, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	if err := fsx.AtomicWriteFile(path, append(kept, '\n')); err != nil {
		return "", fmt.Errorf("take retired settings out of %s: %w", path, err)
	}
	return "took " + strings.Join(taken, ", ") + " out of " + path + ", since this build no longer reads it", nil
}

// githubLogin is a GitHub account or organization name.
var githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// gigabyte is a GiB, the unit the meter and the floors are read in.
const gigabyte = 1 << 30

// Bytes is gigabytes as a byte count.
func Bytes(gigabytes float64) uint64 {
	return uint64(gigabytes * gigabyte)
}

// Read reads root's config/fleet.json over the defaults: a key it holds
// replaces the default and a key it leaves out keeps it.
func Read(root string) (Settings, error) {
	data, err := fsx.ReadFile(filepath.Join(root, "config", "fleet.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	return parse(data)
}

// parse reads data, config/fleet.json's content, over the defaults, refusing
// a file that does not mean what it says.
func parse(data []byte) (Settings, error) {
	settings := Defaults()
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return Settings{}, errors.New("config/fleet.json must contain one JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		return Settings{}, fmt.Errorf("config/fleet.json: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Settings{}, errors.New("config/fleet.json must contain one JSON object")
	}
	if !(settings.MemoryFloorGB > 0) {
		return Settings{}, errors.New("memory_floor_gb must be more than 0")
	}
	if settings.DiskWakeGB < 0 || settings.DiskFloorGB < settings.DiskWakeGB {
		return Settings{}, errors.New("disk_wake_gb must be at least 0 and no more than disk_floor_gb")
	}
	if settings.DiskCleanGB < 0 {
		return Settings{}, errors.New("disk_clean_gb must be at least 0")
	}
	if settings.CachesCapGB <= 0 || settings.CachesTightCapGB <= 0 {
		return Settings{}, errors.New("caches_cap_gb and caches_tight_cap_gb must be more than 0")
	}
	if settings.GoblinDiskGB <= 0 {
		return Settings{}, errors.New("goblin_disk_gb must be more than 0")
	}
	if settings.StaleWorkDays < 1 {
		return Settings{}, errors.New("stale_work_days must be at least 1")
	}
	if settings.ConversationDays < 1 {
		return Settings{}, errors.New("conversation_days must be at least 1")
	}
	if settings.DefaultAnswerMinutes < 0 {
		return Settings{}, errors.New("default_answer_minutes must be at least 0, and 0 turns it off")
	}
	if lines := settings.ResourceLines; !(lines.ProcessorBusyPercent > 0 && lines.ProcessorBusyPercent <= 100) || !(lines.MemoryFreeGB > 0) || !(lines.FileAccessMS > 0) || !(lines.GateWaitMinutes > 0) || !(lines.GateReplyMS > 0) {
		return Settings{}, errors.New("resource_lines: processor_busy_percent must be more than 0 and at most 100, and memory_free_gb, file_access_ms, gate_wait_minutes and gate_reply_ms more than 0")
	}
	if settings.CloudPlaces.StallMinutes < 1 {
		return Settings{}, errors.New("cloud_places: stall_minutes must be at least 1")
	}
	for _, budget := range []struct {
		name  string
		place PlaceBudget
	}{{"claude", settings.CloudPlaces.Claude}, {"codex", settings.CloudPlaces.Codex}, {"github_runner", settings.CloudPlaces.GitHubRunner}} {
		if budget.place.MostRunning < 1 {
			return Settings{}, fmt.Errorf("cloud_places: %s: most_running must be at least 1", budget.name)
		}
	}
	for _, pattern := range settings.TempPatterns {
		if _, err := filepath.Match(pattern, ""); err != nil || pattern == "" || pattern == "*" || filepath.Base(pattern) != pattern {
			return Settings{}, fmt.Errorf("temp_patterns: %q is not a folder-name pattern narrower than *", pattern)
		}
	}
	for _, owner := range settings.GitHubOwners {
		if !githubLogin.MatchString(owner) {
			return Settings{}, fmt.Errorf("github_owners: %q is not a GitHub account or organization name", owner)
		}
	}
	for i, account := range settings.ClaudeAccounts {
		if !AccountName.MatchString(account.Name) {
			return Settings{}, fmt.Errorf("claude_accounts: %q is not an account name of lowercase letters, digits and dashes, at most 24", account.Name)
		}
		if !filepath.IsAbs(account.Folder) {
			return Settings{}, fmt.Errorf("claude_accounts: %s's folder %q is not a full path", account.Name, account.Folder)
		}
		for _, earlier := range settings.ClaudeAccounts[:i] {
			if earlier.Name == account.Name || fsx.EqualPath(filepath.Clean(earlier.Folder), filepath.Clean(account.Folder)) {
				return Settings{}, fmt.Errorf("claude_accounts: %s and %s share a name or a folder, and each account needs its own", earlier.Name, account.Name)
			}
		}
	}
	for _, connector := range settings.ClaudeGoblinConnectors {
		if !harness.IsClaudePluginServer(connector) {
			return Settings{}, fmt.Errorf("claude_goblin_connectors: %q is not a plugin's server named as Claude Code names it, plugin:<plugin>:<server>", connector)
		}
	}
	if limit := settings.OpenRouterCap; limit != nil && !(limit.MonthlyUSD > 0 && limit.TaskUSD > 0 && limit.TaskUSD <= limit.MonthlyUSD) {
		return Settings{}, fmt.Errorf("openrouter_cap: monthly_usd and task_usd must be more than 0, and task_usd no more than monthly_usd, not %v and %v", limit.MonthlyUSD, limit.TaskUSD)
	}
	for provider, floor := range settings.WeeklyFloorPercent {
		if !slices.Contains(WeeklyFloorProviders, provider) {
			return Settings{}, fmt.Errorf("weekly_floor_percent: %q is not a provider whose week the fleet measures, which are %s", provider, strings.Join(WeeklyFloorProviders, " and "))
		}
		if !(floor >= 0 && floor < 100) {
			return Settings{}, fmt.Errorf("weekly_floor_percent: %s's floor must be at least 0 and under 100 percent, not %v", provider, floor)
		}
	}
	return settings, nil
}

// SetWeeklyFloor sets provider's weekly floor in root's config/fleet.json to
// percent and keeps every other key as it was, writing the file when the home
// has none. It refuses, writing nothing, what Read would refuse after it.
func SetWeeklyFloor(root, provider string, percent float64) error {
	return change(root, func(settings map[string]json.RawMessage) error {
		floors := map[string]float64{}
		if kept, isSet := settings["weekly_floor_percent"]; isSet {
			if err := json.Unmarshal(kept, &floors); err != nil {
				return fmt.Errorf("config/fleet.json: weekly_floor_percent: %w", err)
			}
		}
		floors[provider] = percent
		var err error
		settings["weekly_floor_percent"], err = json.Marshal(floors)
		return err
	})
}

// AddClaudeAccount adds account to the Claude accounts in root's
// config/fleet.json and keeps every other key as it was, writing the file
// when the home has none. It refuses, writing nothing, what Read would refuse
// after it, such as a name or a folder another account has.
func AddClaudeAccount(root string, account ClaudeAccount) error {
	return change(root, func(settings map[string]json.RawMessage) error {
		var accounts []ClaudeAccount
		if kept, isSet := settings["claude_accounts"]; isSet {
			if err := json.Unmarshal(kept, &accounts); err != nil {
				return fmt.Errorf("config/fleet.json: claude_accounts: %w", err)
			}
		}
		var err error
		settings["claude_accounts"], err = json.Marshal(append(accounts, account))
		return err
	})
}

// SetOpenRouterCap sets the OpenRouter cap in root's config/fleet.json, or
// takes it out for nil, which turns the last resort lane off, and keeps every
// other key as it was. It refuses, writing nothing, what Read would refuse
// after it.
func SetOpenRouterCap(root string, limit *OpenRouterCap) error {
	return change(root, func(settings map[string]json.RawMessage) error {
		if limit == nil {
			delete(settings, "openrouter_cap")
			return nil
		}
		var err error
		settings["openrouter_cap"], err = json.Marshal(limit)
		return err
	})
}

// change applies edit to the keys of root's config/fleet.json, an empty
// object when the home has none, and writes the file, keeping every key edit
// leaves alone. It writes nothing when the file before or after the edit is
// one Read would refuse.
func change(root string, edit func(settings map[string]json.RawMessage) error) error {
	path := filepath.Join(root, "config", "fleet.json")
	data, err := fsx.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte("{}"), nil
	}
	if err != nil {
		return err
	}
	if _, err := parse(data); err != nil {
		return err
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(data, &settings); err != nil {
		return fmt.Errorf("config/fleet.json: %w", err)
	}
	if err := edit(settings); err != nil {
		return err
	}
	changed, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	changed = append(changed, '\n')
	if _, err := parse(changed); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, changed)
}
