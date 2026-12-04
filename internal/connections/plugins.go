package connections

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
)

// pluginServerNames are the MCP servers Claude Code's plugins bring a session
// in the folder home, each as its config names it, plugin:<plugin>:<server>
// (#3344): those of each plugin of the Claude configuration folder configDir
// that installed_plugins.json records for every folder or for home alone, or
// that was synced from a claude.ai account, read as Claude Code loads a
// plugin, whether each is on or not. A plugin is named by its manifest, as
// Claude Code names its components, or by its record when its manifest gives
// no name. What it cannot read of a plugin or of the record is said once the
// rest is read.
func pluginServerNames(configDir, home string) ([]string, error) {
	var problems []error
	// plugins are the plugins' folders by fsx.PathKey, so a folder the record
	// and the synced plugins spell otherwise is read once, each with the name
	// its record gives it.
	type plugin struct{ folder, name string }
	plugins := map[string]plugin{}
	installs, err := harness.ClaudePluginInstalls(configDir)
	if err != nil {
		problems = append(problems, err)
	}
	for _, install := range installs {
		if install.ProjectPath != "" && !fsx.EqualPath(filepath.Clean(install.ProjectPath), filepath.Clean(home)) {
			continue
		}
		folder := filepath.Clean(install.InstallPath)
		plugins[fsx.PathKey(folder)] = plugin{folder, install.Plugin}
	}
	root := filepath.Join(configDir, "plugins")
	// Glob reports no error but a bad pattern, which this one is not.
	synced, _ := fs.Glob(os.DirFS(root), "synced/*/*/.claude-plugin/plugin.json")
	for _, manifest := range synced {
		folder := filepath.Join(root, filepath.FromSlash(path.Dir(path.Dir(manifest))))
		if _, isRecorded := plugins[fsx.PathKey(folder)]; !isRecorded {
			plugins[fsx.PathKey(folder)] = plugin{folder: folder}
		}
	}
	var names []string
	for _, key := range slices.Sorted(maps.Keys(plugins)) {
		folder := plugins[key].folder
		// A plugin read in part, as one whose own .mcp.json it cannot read,
		// still names the servers it read.
		found, err := harness.ReadClaudePlugin(folder)
		if err != nil {
			problems = append(problems, err)
		}
		name := cmp.Or(found.Name, plugins[key].name)
		if name == "" && len(found.Servers) > 0 {
			problems = append(problems, errors.New(folder+" declares servers under no plugin name"))
			continue
		}
		for _, server := range slices.Sorted(maps.Keys(found.Servers)) {
			names = append(names, "plugin:"+name+":"+server)
		}
	}
	return names, errors.Join(problems...)
}
