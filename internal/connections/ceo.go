package connections

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// claudeSettingsSource is where Claude Code keeps the servers its /mcp turned
// off, in words.
const claudeSettingsSource = "~/.claude.json"

var (
	toolNameOther = regexp.MustCompile(`[^A-Za-z0-9_-]`)
	underscores   = regexp.MustCompile(`_+`)
)

// CEOSession is where the CEO's own session is read (#3200): the harness it
// registered with, empty while no CEO is registered and running, the record of
// its conversation, empty until one is known, and the fleet's home it runs in.
type CEOSession struct {
	Harness    string
	Transcript string
	Home       string
}

// ReadCEO reads the CEO's own session from its records, starting nothing. For
// Claude Code it is the servers its session record says loaded, failed, wait
// for a sign-in or are still starting, read from byte offset from with
// session's carried forward, each named as its config names it, then those its
// Claude Code turned off for the home, then those turned on again that its
// record names only from its next turn, carried forward from prior's. A record
// it cannot read through, or settings it cannot read, leave what prior showed
// of them as it was. It returns what the pane shows, the session's servers by
// its record's own names for the next read to carry forward, and the offset to
// read from next.
func (e Environment) ReadCEO(where CEOSession, from int64, prior CEO, session []Item) (CEO, []Item, int64) {
	ceo := CEO{Harness: where.Harness}
	switch where.Harness {
	case "claude":
	case "codex":
		ceo.Note = "Codex does not record which servers loaded: it has the Codex user config's servers on the Account level."
		return ceo, nil, 0
	case "pi":
		ceo.Note = "Pi loads no MCP servers."
		return ceo, nil, 0
	default:
		ceo.Note = "Its harness does not record which servers loaded."
		return ceo, nil, 0
	}
	kept := Goblin{IsConfirmed: prior.IsConfirmed, Level: Level{Items: session}}
	read, offset, err := readSession(where.Transcript, from, kept)
	if err != nil {
		read, offset = sessionFrom(kept), from
	}
	session = nil
	if read.sawDelta {
		ceo.IsConfirmed = true
		session = read.items(LevelCEO)
	} else {
		ceo.Note = "Its session has not recorded its servers yet."
	}
	var problems []string
	settings, err := e.claudeSettings()
	project := settings.project(where.Home)
	var shownFromSettings []string
	if err != nil {
		problems = append(problems, "Claude's own settings could not be read.")
		project.Disabled = nil
		for _, item := range prior.Items {
			if item.Source == claudeSettingsSource {
				shownFromSettings = append(shownFromSettings, item.Name)
				if item.Group == GroupDisabled {
					project.Disabled = append(project.Disabled, item.Name)
				}
			}
		}
	}
	declared, err := mcpConfigNames(filepath.Join(where.Home, ".mcp.json"))
	if err != nil {
		problems = append(problems, "The home's .mcp.json could not be read.")
	}
	plugins, err := pluginServerNames(filepath.Join(e.UserHome, ".claude", "plugins"))
	if err != nil {
		problems = append(problems, "Claude Code's plugins could not be read.")
		// The names the last read gave stay, so a plugin's switch does not go
		// dim while one of its files cannot be read.
		for _, item := range prior.Items {
			if strings.HasPrefix(item.Name, "plugin:") {
				plugins = append(plugins, item.Name)
			}
		}
	}
	ceo.Error = strings.Join(problems, " ")
	names := configNames(slices.Concat(settings.Connectors, slices.Collect(maps.Keys(settings.Servers)), slices.Collect(maps.Keys(project.Servers)), project.Disabled, shownFromSettings, declared, plugins, recordNames(session)))
	ceo.Items = ceoItems(session, names, project.Disabled, prior.Items)
	return ceo, session, offset
}

// project is Claude Code's entry for the folder a session runs in, which it
// keys by the git repository that holds the folder, else by the folder.
func (settings claudeSettings) project(folder string) claudeProject {
	key := repositoryRoot(folder)
	for _, path := range slices.Sorted(maps.Keys(settings.Projects)) {
		if fsx.EqualPath(filepath.Clean(filepath.FromSlash(path)), key) {
			return settings.Projects[path]
		}
	}
	return claudeProject{}
}

// repositoryRoot is the nearest folder at or above folder that holds a .git,
// else folder itself.
func repositoryRoot(folder string) string {
	folder = filepath.Clean(folder)
	for dir := folder; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return folder
		}
	}
}

// mcpConfigNames names the MCP servers an MCP config file, as a folder's
// .mcp.json, declares, reading past each server's own fields. A missing file
// declares none.
func mcpConfigNames(path string) ([]string, error) {
	data, err := readBounded(path, mcpConfigLimit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config struct {
		Servers map[string]skippedFields `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	return slices.Collect(maps.Keys(config.Servers)), nil
}

// toolName is the name Claude Code gives a server in its tools' names: each
// character other than a letter, a digit, _ or - as _, and for one of the
// account's claude.ai connectors each run of _ as one, with none at the ends.
func toolName(name string) string {
	normalized := toolNameOther.ReplaceAllString(name, "_")
	if strings.HasPrefix(name, "claude.ai ") {
		normalized = strings.Trim(underscores.ReplaceAllString(normalized, "_"), "_")
	}
	return normalized
}

// configNames are server names as the CEO's config gives them, by the name
// Claude Code gives each in its tools' names. A tool name two of them share
// names neither, so a server read from its tools is pressed only by a name
// its config holds.
func configNames(names []string) map[string]string {
	byToolName := map[string]string{}
	shared := map[string]bool{}
	for _, name := range names {
		if !validName(name) {
			continue
		}
		key := toolName(name)
		if known, isKnown := byToolName[key]; isKnown && known != name {
			shared[key] = true
		}
		byToolName[key] = name
	}
	for key := range shared {
		delete(byToolName, key)
	}
	return byToolName
}

// fromTools is whether a session's row was read from its tools' names, which
// name a server as its tools do rather than as its config does.
func fromTools(item Item) bool {
	return item.Group == GroupLoaded && item.Status == StatusVerified || item.Group == GroupNeedsSignIn && len(item.Tools) > 0
}

// recordNames are the servers a session's record names as its config does:
// those that failed, are still starting or wait for a sign-in by name.
func recordNames(session []Item) []string {
	var names []string
	for _, item := range session {
		if !fromTools(item) {
			names = append(names, item.Name)
		}
	}
	return names
}

// ceoItems are the CEO's servers as its pane lists them, each once by the name
// its config gives it: those its session holds, then those its Claude Code
// turned off for the home, then those turned on again that its record does not
// name yet, carried forward from shown while its config names them, since its
// record names a server by its config's name only then. A row's Grant is what
// a press on it types after /mcp: disable or enable, or nothing for a server
// read from its tools whose config name could not be read.
func ceoItems(session []Item, names map[string]string, disabled []string, shown []Item) []Item {
	isOff := map[string]bool{}
	for _, name := range disabled {
		if validName(name) && name != chromeServer {
			isOff[name] = true
		}
	}
	listed := map[string]bool{}
	var items []Item
	for _, item := range session {
		press := "disable"
		if fromTools(item) {
			if named, isNamed := names[item.Name]; isNamed {
				item.Name = named
			} else {
				press = ""
			}
		}
		if item.Name == chromeServer || isOff[item.Name] || listed[item.Name] {
			continue
		}
		listed[item.Name] = true
		kind, _, _ := strings.Cut(item.ID, ":")
		item.ID, item.Grant = kind+":"+item.Name, press
		items = append(items, item)
	}
	for _, name := range slices.Sorted(maps.Keys(isOff)) {
		items = append(items, Item{ID: "disabled:" + name, Level: LevelCEO, Group: GroupDisabled, Kind: "mcp", Name: name, Status: StatusDisabled, Detail: "Its Claude Code turned it off for the CEO's home.", Source: claudeSettingsSource, Grant: "enable"})
		listed[name] = true
	}
	for _, item := range shown {
		if (item.Group == GroupDisabled || strings.HasPrefix(item.ID, "on:")) && !listed[item.Name] && names[toolName(item.Name)] == item.Name {
			items = append(items, Item{ID: "on:" + item.Name, Level: LevelCEO, Group: GroupLoaded, Kind: "mcp", Name: item.Name, Status: StatusNotChecked, Detail: "Turned on again. Its session's record names it from its next turn.", Source: claudeSettingsSource, Grant: "disable"})
			listed[item.Name] = true
		}
	}
	return items
}
