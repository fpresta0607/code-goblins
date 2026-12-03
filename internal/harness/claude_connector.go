package harness

import (
	"bytes"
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
// installed at user scope in the Claude configuration folder configDir. Of
// several installs of the plugin, the first in sorted <plugin>@<marketplace>
// order that defines the server wins. It refuses an entry that is not a
// browser sign-in connector, which is a remote server with a url and no
// command, headers, bearer token variable or environment of its own, since
// Claude Code keeps that sign-in itself. A plugin that is not installed, or
// does not define the server, is ErrConnectorNotInstalled.
func ClaudePluginConnector(configDir, name string) (json.RawMessage, error) {
	plugin, server, isPluginServer := splitClaudePluginServer(name)
	if !isPluginServer {
		return nil, fmt.Errorf("harness: %q is not a Claude plugin server name (plugin:<plugin>:<server>)", name)
	}
	installedPath := filepath.Join(configDir, "plugins", "installed_plugins.json")
	data, err := fsx.ReadFile(installedPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("harness: Claude plugin server %s: %w", name, ErrConnectorNotInstalled)
	}
	if err != nil {
		return nil, fmt.Errorf("harness: read %s: %w", installedPath, err)
	}
	var installed struct {
		Plugins map[string][]struct {
			Scope       string `json:"scope"`
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(data, &installed); err != nil {
		return nil, fmt.Errorf("harness: %s is not valid JSON of installed plugins", installedPath)
	}
	for _, key := range slices.Sorted(maps.Keys(installed.Plugins)) {
		if pluginName, _, _ := strings.Cut(key, "@"); pluginName != plugin {
			continue
		}
		for _, install := range installed.Plugins[key] {
			if install.Scope != "user" || install.InstallPath == "" {
				continue
			}
			entry, err := pluginServerEntry(install.InstallPath, server)
			if err != nil {
				return nil, err
			}
			if entry != nil {
				return entry, checkBrowserSignIn(name, entry)
			}
		}
	}
	return nil, fmt.Errorf("harness: Claude plugin server %s: %w", name, ErrConnectorNotInstalled)
}

// pluginServerEntry finds the entry of server among the servers the plugin
// installed at installPath defines, or nil when it defines none by that name.
func pluginServerEntry(installPath, server string) (json.RawMessage, error) {
	manifestPath := filepath.Join(installPath, ".claude-plugin", "plugin.json")
	data, err := fsx.ReadFile(manifestPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("harness: read %s: %w", manifestPath, err)
	}
	var manifest struct {
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	if err == nil {
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("harness: %s is not valid JSON of a plugin", manifestPath)
		}
	}
	if len(manifest.MCPServers) == 0 || bytes.Equal(manifest.MCPServers, []byte("null")) {
		return serverEntryInFile(filepath.Join(installPath, ".mcp.json"), server, true)
	}
	return serverEntryIn(manifest.MCPServers, installPath, manifestPath, server)
}

// serverEntryIn resolves an mcpServers value of a plugin manifest: a path of
// a servers file inside installPath, an array of such values, or the servers
// themselves.
func serverEntryIn(value json.RawMessage, installPath, manifestPath, server string) (json.RawMessage, error) {
	switch bytes.TrimSpace(value)[0] {
	case '"':
		var relativePath string
		if err := json.Unmarshal(value, &relativePath); err != nil {
			return nil, fmt.Errorf("harness: %s holds an unreadable mcpServers path", manifestPath)
		}
		cleaned := filepath.Clean(filepath.FromSlash(relativePath))
		if !filepath.IsLocal(cleaned) {
			return nil, fmt.Errorf("harness: %s names a servers file outside its plugin", manifestPath)
		}
		return serverEntryInFile(filepath.Join(installPath, cleaned), server, false)
	case '[':
		var values []json.RawMessage
		if err := json.Unmarshal(value, &values); err != nil {
			return nil, fmt.Errorf("harness: %s holds an unreadable mcpServers list", manifestPath)
		}
		for _, element := range values {
			if entry, err := serverEntryIn(element, installPath, manifestPath, server); err != nil || entry != nil {
				return entry, err
			}
		}
		return nil, nil
	default:
		return serverEntryInObject(value, manifestPath, server)
	}
}

// serverEntryInFile reads a servers file. A file that is not there holds
// nothing when isOptional, and is an error otherwise.
func serverEntryInFile(path, server string, isOptional bool) (json.RawMessage, error) {
	data, err := fsx.ReadFile(path)
	if isOptional && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("harness: read %s: %w", path, err)
	}
	return serverEntryInObject(data, path, server)
}

// serverEntryInObject looks server up in servers that are either an object
// with an mcpServers key or the name to entry map itself. source names the
// file the servers came from.
func serverEntryInObject(data []byte, source, server string) (json.RawMessage, error) {
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(data, &servers); err != nil {
		return nil, fmt.Errorf("harness: %s does not hold valid JSON MCP servers", source)
	}
	if nested, hasNested := servers["mcpServers"]; hasNested {
		if err := json.Unmarshal(nested, &servers); err != nil {
			return nil, fmt.Errorf("harness: %s does not hold valid JSON MCP servers", source)
		}
	}
	return servers[server], nil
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
