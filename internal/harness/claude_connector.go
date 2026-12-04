package harness

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// The states ClaudeConnectorState reports for a connector that is connected,
// needs a browser sign-in, or is not known to Claude.
const (
	ConnectorConnected    = "connected"
	ConnectorNeedsSignIn  = "needs sign-in"
	ConnectorNotFound     = "not found"
	connectorUnknown      = "unknown"
	connectorStateTimeout = 90 * time.Second
)

// ErrConnectorNotInstalled marks a plugin server that no user-scope plugin
// install in the Claude configuration defines.
var ErrConnectorNotInstalled = errors.New("connector is not installed")

// IsClaudePluginServer reports whether name is the name Claude registers a
// plugin's MCP server under: plugin:<plugin>:<server>, where neither part is
// empty or holds a colon or whitespace.
func IsClaudePluginServer(name string) bool {
	_, _, isPluginServer := splitClaudePluginServer(name)
	return isPluginServer
}

func splitClaudePluginServer(name string) (plugin, server string, isPluginServer bool) {
	rest, hasPrefix := strings.CutPrefix(name, "plugin:")
	if !hasPrefix {
		return "", "", false
	}
	plugin, server, hasServer := strings.Cut(rest, ":")
	if !hasServer || plugin == "" || server == "" {
		return "", "", false
	}
	for _, part := range []string{plugin, server} {
		if strings.ContainsFunc(part, func(character rune) bool { return character == ':' || unicode.IsSpace(character) }) {
			return "", "", false
		}
	}
	return plugin, server, true
}

// ClaudePluginConnector returns the entry, exactly as the plugin defines it,
// of the server a plugin:<plugin>:<server> name refers to, as the plugin is
// installed at user scope in the Claude configuration folder configDir. The
// plugin is the one its manifest names so, since Claude Code names a plugin's
// components by its manifest, or, when its manifest gives no name, the one
// its marketplace names so. Of several installs that define the server, the
// first in sorted <plugin>@<marketplace> order wins. It refuses an entry that
// is not a browser sign-in connector, which is a remote server with a url and
// no command, headers, bearer token variable or environment of its own, since
// Claude Code keeps that sign-in itself. A plugin that is not installed, or
// does not define the server, is ErrConnectorNotInstalled. Another plugin it
// cannot read is passed over, so it never hides this one, and is named with
// ErrConnectorNotInstalled, since it may be the one that defines the server.
func ClaudePluginConnector(configDir, name string) (json.RawMessage, error) {
	plugin, server, isPluginServer := splitClaudePluginServer(name)
	if !isPluginServer {
		return nil, fmt.Errorf("harness: %q is not a Claude plugin server name (plugin:<plugin>:<server>)", name)
	}
	installs, err := ClaudePluginInstalls(configDir)
	if err != nil {
		return nil, err
	}
	var unread []error
	for _, install := range installs {
		if install.Scope != "user" {
			continue
		}
		found, err := ReadClaudePlugin(install.InstallPath)
		if cmp.Or(found.Name, install.Plugin) != plugin {
			if err != nil {
				unread = append(unread, err)
			}
			continue
		}
		if entry, isDefined := found.Servers[server]; isDefined {
			return entry, checkBrowserSignIn(name, entry)
		}
		if err != nil {
			return nil, err
		}
	}
	notInstalled := fmt.Errorf("harness: Claude plugin server %s: %w", name, ErrConnectorNotInstalled)
	if len(unread) > 0 {
		return nil, fmt.Errorf("%w, unless a plugin that could not be read defines it: %w", notInstalled, errors.Join(unread...))
	}
	return nil, notInstalled
}

// ClaudePluginInstall is one install of a plugin that the installed_plugins.json
// of a Claude configuration records.
type ClaudePluginInstall struct {
	// Plugin is the plugin's name in its marketplace, its id before the @.
	Plugin string
	Scope  string
	// ProjectPath is the folder an install for one folder is for, which
	// Claude Code loads it in alone; it is empty for one it loads in every
	// folder.
	ProjectPath string
	InstallPath string
}

// ClaudePluginInstalls are the installs the installed_plugins.json of the
// Claude configuration folder configDir records, in sorted id order, none when
// it is missing.
func ClaudePluginInstalls(configDir string) ([]ClaudePluginInstall, error) {
	installedPath := filepath.Join(configDir, "plugins", "installed_plugins.json")
	data, err := fsx.ReadFile(installedPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("harness: read %s: %w", installedPath, err)
	}
	var installed struct {
		Plugins map[string][]struct {
			Scope       string `json:"scope"`
			ProjectPath string `json:"projectPath"`
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(data, &installed); err != nil {
		return nil, fmt.Errorf("harness: %s is not valid JSON of installed plugins", installedPath)
	}
	var installs []ClaudePluginInstall
	for _, id := range slices.Sorted(maps.Keys(installed.Plugins)) {
		plugin, _, _ := strings.Cut(id, "@")
		for _, install := range installed.Plugins[id] {
			if install.InstallPath != "" {
				installs = append(installs, ClaudePluginInstall{Plugin: plugin, Scope: install.Scope, ProjectPath: install.ProjectPath, InstallPath: install.InstallPath})
			}
		}
	}
	return installs, nil
}

// ClaudePlugin is what the plugin in one folder brings Claude Code: the name
// its manifest gives it, which names its components, and its MCP servers,
// each by its name to its entry as the plugin defines it.
type ClaudePlugin struct {
	Name    string
	Servers map[string]json.RawMessage
}

// ReadClaudePlugin reads the plugin in folder as Claude Code loads it: the
// servers of its .mcp.json first, then each shape its manifest's mcpServers
// declares, in order, a server declared later replacing an earlier one of its
// name. A shape is the servers themselves, a path of a servers file inside the
// plugin, or a list of these. An MCP bundle, an .mcpb or .dxt archive, holds
// its servers inside it, which is not opened here, so it adds none. A
// .mcp.json it cannot read adds none either, as Claude Code passes over it:
// the plugin comes back with its other servers and that file's error.
func ReadClaudePlugin(folder string) (ClaudePlugin, error) {
	manifestPath := filepath.Join(folder, ".claude-plugin", "plugin.json")
	var manifest struct {
		Name       string          `json:"name"`
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	data, err := fsx.ReadFile(manifestPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return ClaudePlugin{}, fmt.Errorf("harness: read %s: %w", manifestPath, err)
	case json.Unmarshal(data, &manifest) != nil:
		return ClaudePlugin{}, fmt.Errorf("harness: %s is not valid JSON of a plugin", manifestPath)
	}
	plugin := ClaudePlugin{Name: manifest.Name, Servers: map[string]json.RawMessage{}}
	unread := addServersFile(plugin.Servers, filepath.Join(folder, ".mcp.json"), true)
	if len(manifest.MCPServers) > 0 && !bytes.Equal(manifest.MCPServers, []byte("null")) {
		if err := addServersShape(plugin.Servers, manifest.MCPServers, folder, manifestPath); err != nil {
			return ClaudePlugin{}, err
		}
	}
	return plugin, unread
}

// addServersShape adds to servers those of one shape of a manifest's
// mcpServers: a path of a servers file inside folder, a list of shapes, or
// the servers themselves.
func addServersShape(servers map[string]json.RawMessage, value json.RawMessage, folder, manifestPath string) error {
	switch bytes.TrimSpace(value)[0] {
	case '"':
		var relativePath string
		if err := json.Unmarshal(value, &relativePath); err != nil {
			return fmt.Errorf("harness: %s holds an unreadable mcpServers path", manifestPath)
		}
		cleaned := filepath.Clean(filepath.FromSlash(relativePath))
		if !filepath.IsLocal(cleaned) {
			return fmt.Errorf("harness: %s names a servers file outside its plugin", manifestPath)
		}
		if extension := strings.ToLower(filepath.Ext(cleaned)); extension == ".mcpb" || extension == ".dxt" {
			return nil
		}
		return addServersFile(servers, filepath.Join(folder, cleaned), false)
	case '[':
		var values []json.RawMessage
		if err := json.Unmarshal(value, &values); err != nil {
			return fmt.Errorf("harness: %s holds an unreadable mcpServers list", manifestPath)
		}
		for _, element := range values {
			if err := addServersShape(servers, element, folder, manifestPath); err != nil {
				return err
			}
		}
		return nil
	default:
		return addServersObject(servers, value, manifestPath)
	}
}

// addServersFile adds to servers those of a servers file. A file that is not
// there adds none when isOptional, and is an error otherwise.
func addServersFile(servers map[string]json.RawMessage, path string, isOptional bool) error {
	data, err := fsx.ReadFile(path)
	if isOptional && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("harness: read %s: %w", path, err)
	}
	return addServersObject(servers, data, path)
}

// addServersObject adds to servers those of an object that is either an
// object with an mcpServers key or the name to entry map itself. source names
// the file the object came from.
func addServersObject(servers map[string]json.RawMessage, data []byte, source string) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("harness: %s does not hold valid JSON MCP servers", source)
	}
	if nested, hasNested := object["mcpServers"]; hasNested {
		object = nil
		if err := json.Unmarshal(nested, &object); err != nil {
			return fmt.Errorf("harness: %s does not hold valid JSON MCP servers", source)
		}
	}
	maps.Copy(servers, object)
	return nil
}

// checkBrowserSignIn refuses an entry that is not a remote server whose
// sign-in Claude Code stores itself.
func checkBrowserSignIn(name string, entry json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(entry, &fields); err != nil {
		return fmt.Errorf("harness: Claude plugin server %s is not a browser sign-in connector: its entry is not an object", name)
	}
	var command, url string
	if raw, has := fields["command"]; has {
		_ = json.Unmarshal(raw, &command)
	}
	if raw, has := fields["url"]; has {
		_ = json.Unmarshal(raw, &url)
	}
	var reason string
	switch {
	case command != "":
		reason = "it starts a command"
	case url == "":
		reason = "it has no url"
	default:
		for _, key := range []string{"headers", "headersHelper", "bearerTokenEnvVar", "env"} {
			if _, has := fields[key]; has {
				reason = "it sets " + key
				break
			}
		}
	}
	if reason != "" {
		return fmt.Errorf("harness: Claude plugin server %s is not a browser sign-in connector: %s", name, reason)
	}
	return nil
}

// ClaudeConnectorState asks Claude Code (claude mcp get) for the connection
// state of the MCP server name, run in dir with env, and reads only its
// Status line. It returns ConnectorConnected, ConnectorNeedsSignIn,
// ConnectorNotFound when Claude exits with an error and no Status line, the
// status words in lower case for any other status, or "unknown" when there
// are none. The run is cut off after 90 seconds. Claude's output is never
// returned or put in an error.
func ClaudeConnectorState(ctx context.Context, runner execx.Runner, dir string, env []string, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, connectorStateTimeout)
	defer cancel()
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Env: env, Name: "claude", Args: []string{"mcp", "get", name}, KillTree: true})
	if err != nil {
		return "", fmt.Errorf("harness: ask Claude for the state of %s: %w", name, err)
	}
	words, hasStatus := connectorStatusWords(result.Stdout)
	if !hasStatus {
		words, hasStatus = connectorStatusWords(result.Stderr)
	}
	switch {
	case !hasStatus && result.ExitCode != 0:
		return ConnectorNotFound, nil
	case words == "":
		return connectorUnknown, nil
	case strings.EqualFold(words, "connected"):
		return ConnectorConnected, nil
	case strings.Contains(strings.ToLower(words), "authentication"):
		return ConnectorNeedsSignIn, nil
	}
	return strings.ToLower(words), nil
}

// connectorStatusWords returns the words of the Status line of output with
// the symbol Claude puts before them removed.
func connectorStatusWords(output []byte) (string, bool) {
	for _, line := range strings.Split(string(output), "\n") {
		if status, isStatus := strings.CutPrefix(strings.TrimSpace(line), "Status:"); isStatus {
			words := strings.TrimLeftFunc(status, func(character rune) bool {
				return !unicode.IsLetter(character) && !unicode.IsDigit(character)
			})
			return strings.TrimSpace(words), true
		}
	}
	return "", false
}
