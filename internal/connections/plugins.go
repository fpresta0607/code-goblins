package connections

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// pluginServerNames are the MCP servers Claude Code's plugins bring, each as
// its config names it, plugin:<plugin>:<server> (#3344): those of each plugin
// under root, its plugins folder, that installed_plugins.json records or that
// was synced from a claude.ai account. Each is read for names only, whether it
// is on or not, since a name serves only to press a server its session's
// tools name. A plugin it cannot read is said once the others are read.
func pluginServerNames(root string) ([]string, error) {
	// folders are the plugins' folders, each to the name its record gives it.
	folders := map[string]string{}
	data, err := readBounded(filepath.Join(root, "installed_plugins.json"), mcpConfigLimit)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		var installed struct {
			Plugins map[string][]struct {
				InstallPath string `json:"installPath"`
			} `json:"plugins"`
		}
		if err := json.Unmarshal(data, &installed); err != nil {
			return nil, err
		}
		for id, installs := range installed.Plugins {
			name, _, _ := strings.Cut(id, "@")
			for _, install := range installs {
				if install.InstallPath != "" {
					folders[install.InstallPath] = name
				}
			}
		}
	}
	// Glob reports no error but a bad pattern, which this one is not.
	synced, _ := fs.Glob(os.DirFS(root), "synced/*/*/.claude-plugin/plugin.json")
	for _, manifest := range synced {
		folders[filepath.Join(root, filepath.FromSlash(path.Dir(path.Dir(manifest))))] = ""
	}
	var names []string
	var problems []error
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		name, servers, err := pluginServers(folder)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if name = cmp.Or(name, folders[folder]); name == "" {
			continue
		}
		for _, server := range servers {
			names = append(names, "plugin:"+name+":"+server)
		}
	}
	return names, errors.Join(problems...)
}

// pluginServers reads a plugin's folder for the name its manifest gives it and
// the servers it declares: those of its own .mcp.json and those its manifest's
// mcpServers holds itself or declares in a file, or in each of a list of
// files, it names from the folder.
func pluginServers(folder string) (string, []string, error) {
	var manifest struct {
		Name    string          `json:"name"`
		Servers json.RawMessage `json:"mcpServers"`
	}
	data, err := readBounded(filepath.Join(folder, ".claude-plugin", "plugin.json"), mcpConfigLimit)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return "", nil, err
	default:
		if err := json.Unmarshal(data, &manifest); err != nil {
			return "", nil, err
		}
	}
	servers, err := mcpConfigNames(filepath.Join(folder, ".mcp.json"))
	if err != nil || len(manifest.Servers) == 0 {
		return manifest.Name, servers, err
	}
	var held map[string]skippedFields
	if json.Unmarshal(manifest.Servers, &held) == nil {
		return manifest.Name, append(servers, slices.Collect(maps.Keys(held))...), nil
	}
	var files []string
	if json.Unmarshal(manifest.Servers, &files) != nil {
		var file string
		if err := json.Unmarshal(manifest.Servers, &file); err != nil {
			return "", nil, err
		}
		files = []string{file}
	}
	for _, file := range files {
		declared, err := mcpConfigNames(filepath.Join(folder, file))
		if err != nil {
			return "", nil, err
		}
		servers = append(servers, declared...)
	}
	return manifest.Name, servers, nil
}
