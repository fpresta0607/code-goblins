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

	"github.com/fpresta0607/code-goblins/internal/harness"
)

// pluginServerNames are the MCP servers Claude Code's plugins bring, each as
// its config names it, plugin:<plugin>:<server> (#3344): those of each plugin
// of the Claude configuration folder configDir that installed_plugins.json
// records or that was synced from a claude.ai account, read as Claude Code
// loads a plugin, whether each is on or not. A plugin is named by its
// manifest, as Claude Code names its components, or by its record when its
// manifest gives no name. A plugin it cannot read, or a record it cannot
// read, is said once the others are read.
func pluginServerNames(configDir string) ([]string, error) {
	var problems []error
	// folders are the plugins' folders, each to the name its record gives it.
	folders := map[string]string{}
	installs, err := harness.ClaudePluginInstalls(configDir)
	if err != nil {
		problems = append(problems, err)
	}
	for _, install := range installs {
		folders[install.InstallPath] = install.Plugin
	}
	plugins := filepath.Join(configDir, "plugins")
	// Glob reports no error but a bad pattern, which this one is not.
	synced, _ := fs.Glob(os.DirFS(plugins), "synced/*/*/.claude-plugin/plugin.json")
	for _, manifest := range synced {
		folder := filepath.Join(plugins, filepath.FromSlash(path.Dir(path.Dir(manifest))))
		if _, isRecorded := folders[folder]; !isRecorded {
			folders[folder] = ""
		}
	}
	var names []string
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		plugin, err := harness.ReadClaudePlugin(folder)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		name := cmp.Or(plugin.Name, folders[folder])
		if name == "" && len(plugin.Servers) > 0 {
			problems = append(problems, errors.New(folder+" declares servers under no plugin name"))
			continue
		}
		for _, server := range slices.Sorted(maps.Keys(plugin.Servers)) {
			names = append(names, "plugin:"+name+":"+server)
		}
	}
	return names, errors.Join(problems...)
}
