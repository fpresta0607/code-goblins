package connections

import (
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
// tools name. A plugin it cannot read, or a record it cannot read, is said
// once the others are read. A plugin whose manifest names it otherwise than
// its record gives both names, since a name its tools do not use presses
// nothing.
func pluginServerNames(root string) ([]string, error) {
	var problems []error
	// folders are the plugins' folders, each to the name its record gives it.
	folders := map[string]string{}
	installed, err := installedPlugins(root)
	if err != nil {
		problems = append(problems, err)
	}
	for id, installs := range installed {
		name, _, _ := strings.Cut(id, "@")
		for _, install := range installs {
			if install.InstallPath != "" {
				folders[install.InstallPath] = name
			}
		}
	}
	// Glob reports no error but a bad pattern, which this one is not.
	synced, _ := fs.Glob(os.DirFS(root), "synced/*/*/.claude-plugin/plugin.json")
	for _, manifest := range synced {
		folder := filepath.Join(root, filepath.FromSlash(path.Dir(path.Dir(manifest))))
		if _, isRecorded := folders[folder]; !isRecorded {
			folders[folder] = ""
		}
	}
	var names []string
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		name, servers, err := pluginServers(folder)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		plugins := []string{name}
		if record := folders[folder]; record != name {
			plugins = append(plugins, record)
		}
		plugins = slices.DeleteFunc(plugins, func(each string) bool { return each == "" })
		if len(plugins) == 0 && len(servers) > 0 {
			problems = append(problems, errors.New(folder+" declares servers under no plugin name"))
		}
		for _, plugin := range plugins {
			for _, server := range servers {
				names = append(names, "plugin:"+plugin+":"+server)
			}
		}
	}
	return names, errors.Join(problems...)
}

// pluginInstall is one install of a plugin that installed_plugins.json records.
type pluginInstall struct {
	InstallPath string `json:"installPath"`
}

// installedPlugins are the plugins installed_plugins.json under root records,
// by their ids, none when it is missing.
func installedPlugins(root string) (map[string][]pluginInstall, error) {
	data, err := readBounded(filepath.Join(root, "installed_plugins.json"), mcpConfigLimit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var installed struct {
		Plugins map[string][]pluginInstall `json:"plugins"`
	}
	if err := json.Unmarshal(data, &installed); err != nil {
		return nil, err
	}
	return installed.Plugins, nil
}

// pluginServers reads a plugin's folder for the name its manifest gives it and
// the servers it declares: those of its own .mcp.json and those its manifest's
// mcpServers holds itself or declares in a file it names from the folder, or
// in each of a list of such files and servers. A bundle, an .mcpb file, names
// its server inside its archive, which is not opened here, so it adds none and
// its server's row says on its own that its name could not be read.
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
	servers, err := pluginConfigNames(filepath.Join(folder, ".mcp.json"))
	if err != nil || len(manifest.Servers) == 0 {
		return manifest.Name, servers, err
	}
	var entries []json.RawMessage
	if json.Unmarshal(manifest.Servers, &entries) != nil {
		entries = []json.RawMessage{manifest.Servers}
	}
	for _, entry := range entries {
		var held map[string]skippedFields
		if json.Unmarshal(entry, &held) == nil {
			servers = append(servers, slices.Collect(maps.Keys(held))...)
			continue
		}
		var file string
		if err := json.Unmarshal(entry, &file); err != nil {
			return "", nil, err
		}
		if strings.EqualFold(filepath.Ext(file), ".mcpb") {
			continue
		}
		declared, err := pluginConfigNames(filepath.Join(folder, file))
		if err != nil {
			return "", nil, err
		}
		servers = append(servers, declared...)
	}
	return manifest.Name, servers, nil
}

// pluginConfigNames names the servers a plugin's MCP config file declares,
// under mcpServers or, as many plugins write it, at its top level. A missing
// file declares none.
func pluginConfigNames(path string) ([]string, error) {
	data, err := readBounded(path, mcpConfigLimit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	wrapped, isWrapped := config["mcpServers"]
	if !isWrapped {
		return slices.Collect(maps.Keys(config)), nil
	}
	var servers map[string]skippedFields
	if err := json.Unmarshal(wrapped, &servers); err != nil {
		return nil, err
	}
	return slices.Collect(maps.Keys(servers)), nil
}
