package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

const mobbinEntry = `{"type":"streamable-http","url":"https://api.mobbin.com/mcp"}`

func TestIsClaudePluginServerChecksTheNameShape(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"plugin:mobbin:mobbin", true},
		{"plugin:a-b:c_d", true},
		{"plugin::mobbin", false},
		{"plugin:mobbin:", false},
		{"plugin:mobbin", false},
		{"plugin:mobbin:mobbin:extra", false},
		{"plugin:mob bin:mobbin", false},
		{"plugin:mobbin:mob\tbin", false},
		{"mobbin:mobbin", false},
		{"mobbin", false},
		{"", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := IsClaudePluginServer(test.name); got != test.want {
				t.Fatalf("IsClaudePluginServer(%q) = %t, want %t", test.name, got, test.want)
			}
		})
	}
}

// writeConnectorFile writes content to the path elements under root.
func writeConnectorFile(t *testing.T, root, content string, elements ...string) {
	t.Helper()
	path := filepath.Join(append([]string{root}, elements...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// installConnectorPlugin writes installed_plugins.json into configDir with one
// install of the plugin key at scope.
func installConnectorPlugin(t *testing.T, configDir, key, scope, installPath string) {
	t.Helper()
	installed, err := json.Marshal(map[string]any{
		"version": 2,
		"plugins": map[string]any{key: []map[string]any{{"scope": scope, "installPath": installPath, "version": "1.0.0"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeConnectorFile(t, configDir, string(installed), "plugins", "installed_plugins.json")
}

func TestClaudePluginConnectorReturnsTheEntryAsThePluginDefinesIt(t *testing.T) {
	const spacedEntry = `{ "type": "streamable-http",   "url": "https://api.mobbin.com/mcp" }`
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "servers file named by a manifest path with a schema key",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin","mcpServers":"./mcp.json"}`,
				"mcp.json":                   `{"$schema":"https://example.test/schema.json","mcpServers":{"other":{"url":"https://other.test"},"mobbin":` + spacedEntry + `}}`,
			},
			want: spacedEntry,
		},
		{
			name: "servers file holding the entries directly",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"mcpServers":"./servers/mcp.json"}`,
				"servers/mcp.json":           `{"mobbin":` + mobbinEntry + `}`,
			},
			want: mobbinEntry,
		},
		{
			name: "inline servers object",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin","mcpServers":{"mobbin":` + spacedEntry + `}}`,
			},
			want: spacedEntry,
		},
		{
			name: "array of servers files",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"mcpServers":["./first.json","./second.json"]}`,
				"first.json":                 `{"mcpServers":{"other":{"url":"https://other.test"}}}`,
				"second.json":                `{"mcpServers":{"mobbin":` + mobbinEntry + `}}`,
			},
			want: mobbinEntry,
		},
		{
			name: "default servers file when the manifest names none",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin"}`,
				".mcp.json":                  `{"mcpServers":{"mobbin":` + mobbinEntry + `}}`,
			},
			want: mobbinEntry,
		},
		{
			name: "default servers file when there is no manifest",
			files: map[string]string{
				".mcp.json": `{"mobbin":` + mobbinEntry + `}`,
			},
			want: mobbinEntry,
		},
		{
			name: "default servers file beside the servers the manifest declares",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin","mcpServers":{"other":{"url":"https://other.test"}}}`,
				".mcp.json":                  `{"mcpServers":{"mobbin":` + mobbinEntry + `}}`,
			},
			want: mobbinEntry,
		},
		{
			name: "servers file after the bundles the manifest names first",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin","mcpServers":["./tools.mcpb","./tools.dxt","./mcp.json"]}`,
				"tools.mcpb":                 "PK\x03\x04 an archive",
				"tools.dxt":                  "PK\x03\x04 an archive",
				"mcp.json":                   `{"mcpServers":{"mobbin":` + mobbinEntry + `}}`,
			},
			want: mobbinEntry,
		},
		{
			name: "manifest's server replacing the default servers file's of its name",
			files: map[string]string{
				".claude-plugin/plugin.json": `{"name":"mobbin","mcpServers":{"mobbin":` + spacedEntry + `}}`,
				".mcp.json":                  `{"mcpServers":{"mobbin":` + mobbinEntry + `}}`,
			},
			want: spacedEntry,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configDir, installPath := t.TempDir(), filepath.Join(t.TempDir(), "mobbin", "1.5.0")
			installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
			for path, content := range test.files {
				writeConnectorFile(t, installPath, content, filepath.FromSlash(path))
			}

			got, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("entry = %s, want %s", got, test.want)
			}
		})
	}
}

func TestClaudePluginConnectorTakesTheFirstInstallInSortedOrder(t *testing.T) {
	configDir, root := t.TempDir(), t.TempDir()
	installed, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"mobbin@zeta":  []map[string]any{{"scope": "user", "installPath": filepath.Join(root, "zeta")}},
		"mobbin@alpha": []map[string]any{{"scope": "user", "installPath": filepath.Join(root, "alpha")}},
		"mobbin@beta":  []map[string]any{{"scope": "user", "installPath": filepath.Join(root, "beta")}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeConnectorFile(t, configDir, string(installed), "plugins", "installed_plugins.json")
	writeConnectorFile(t, root, `{"mobbin":{"url":"https://alpha.test"}}`, "alpha", ".mcp.json")
	writeConnectorFile(t, root, `{"mobbin":{"url":"https://beta.test"}}`, "beta", ".mcp.json")
	writeConnectorFile(t, root, `{"mobbin":{"url":"https://zeta.test"}}`, "zeta", ".mcp.json")

	got, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

	if err != nil {
		t.Fatal(err)
	}
	if want := `{"url":"https://alpha.test"}`; string(got) != want {
		t.Fatalf("entry = %s, want %s", got, want)
	}
}

// Claude Code names a plugin's components by the name its manifest gives it,
// which its marketplace may give otherwise.
func TestClaudePluginConnectorFindsAPluginByTheNameItsManifestGives(t *testing.T) {
	tests := []struct {
		name   string
		server string
		want   string
	}{
		{name: "by its manifest's name", server: "plugin:mobbin:mobbin", want: mobbinEntry},
		{name: "not by its marketplace's name", server: "plugin:mobbin-tools:mobbin"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configDir, installPath := t.TempDir(), t.TempDir()
			installConnectorPlugin(t, configDir, "mobbin-tools@market", "user", installPath)
			writeConnectorFile(t, installPath, `{"name":"mobbin"}`, ".claude-plugin", "plugin.json")
			writeConnectorFile(t, installPath, `{"mobbin":`+mobbinEntry+`}`, ".mcp.json")

			got, err := ClaudePluginConnector(configDir, test.server)

			if test.want == "" && !errors.Is(err, ErrConnectorNotInstalled) {
				t.Fatalf("entry %s, error = %v, want ErrConnectorNotInstalled", got, err)
			}
			if test.want != "" && (err != nil || string(got) != test.want) {
				t.Fatalf("entry = %s, error %v, want %s", got, err, test.want)
			}
		})
	}
}

// Finding a plugin by its manifest's name reads each plugin's manifest, and a
// plugin that cannot be read never hides another's connector.
func TestClaudePluginConnectorReadsPastAnotherPluginItCannotRead(t *testing.T) {
	configDir, root := t.TempDir(), t.TempDir()
	installed, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"broken@market": []map[string]any{{"scope": "user", "installPath": filepath.Join(root, "broken")}},
		"mobbin@mobbin": []map[string]any{{"scope": "user", "installPath": filepath.Join(root, "mobbin")}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeConnectorFile(t, configDir, string(installed), "plugins", "installed_plugins.json")
	writeConnectorFile(t, root, `{"name":`, "broken", ".claude-plugin", "plugin.json")
	writeConnectorFile(t, root, `{"mobbin":`+mobbinEntry+`}`, "mobbin", ".mcp.json")

	got, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

	if err != nil || string(got) != mobbinEntry {
		t.Fatalf("entry = %s, error %v, want %s", got, err, mobbinEntry)
	}
}

// A plugin's own .mcp.json that cannot be read adds no servers, as Claude Code
// passes over it, and the servers its manifest declares still count.
func TestClaudePluginConnectorFindsWhatItsManifestDeclaresPastAnUnreadableMCPJSON(t *testing.T) {
	configDir, installPath := t.TempDir(), t.TempDir()
	installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
	writeConnectorFile(t, installPath, `{"name":"mobbin","mcpServers":{"mobbin":`+mobbinEntry+`}}`, ".claude-plugin", "plugin.json")
	writeConnectorFile(t, installPath, "{secret-value", ".mcp.json")

	got, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

	if err != nil || string(got) != mobbinEntry {
		t.Fatalf("entry = %s, error %v, want %s", got, err, mobbinEntry)
	}
}

// A server no plugin defines is not installed, and a plugin that could not be
// read is named with it, since it may be the one that defines it.
func TestClaudePluginConnectorNamesAPluginItCouldNotReadWhenNoneDefinesTheServer(t *testing.T) {
	configDir, installPath := t.TempDir(), t.TempDir()
	installConnectorPlugin(t, configDir, "mobbin-tools@mobbin", "user", installPath)
	writeConnectorFile(t, installPath, `{"name":`, ".claude-plugin", "plugin.json")

	_, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

	if !errors.Is(err, ErrConnectorNotInstalled) || !strings.Contains(err.Error(), filepath.Join(installPath, ".claude-plugin", "plugin.json")) {
		t.Fatalf("error = %v, want it not installed, naming the plugin it could not read", err)
	}
}

func TestClaudePluginConnectorReportsWhatIsNotInstalled(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(t *testing.T, configDir, installPath string)
		server string
	}{
		{
			name:   "no installed plugins file",
			setup:  func(*testing.T, string, string) {},
			server: "plugin:mobbin:mobbin",
		},
		{
			name: "plugin installed only at project scope",
			setup: func(t *testing.T, configDir, installPath string) {
				installConnectorPlugin(t, configDir, "mobbin@mobbin", "project", installPath)
				writeConnectorFile(t, installPath, `{"mobbin":`+mobbinEntry+`}`, ".mcp.json")
			},
			server: "plugin:mobbin:mobbin",
		},
		{
			name: "server the plugin does not define",
			setup: func(t *testing.T, configDir, installPath string) {
				installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
				writeConnectorFile(t, installPath, `{"mobbin":`+mobbinEntry+`}`, ".mcp.json")
			},
			server: "plugin:mobbin:missing",
		},
		{
			name: "other plugin installed",
			setup: func(t *testing.T, configDir, installPath string) {
				installConnectorPlugin(t, configDir, "other@mobbin", "user", installPath)
				writeConnectorFile(t, installPath, `{"mobbin":`+mobbinEntry+`}`, ".mcp.json")
			},
			server: "plugin:mobbin:mobbin",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configDir, installPath := t.TempDir(), t.TempDir()
			test.setup(t, configDir, installPath)

			_, err := ClaudePluginConnector(configDir, test.server)

			if !errors.Is(err, ErrConnectorNotInstalled) {
				t.Fatalf("error = %v, want ErrConnectorNotInstalled", err)
			}
			if !strings.Contains(err.Error(), test.server) {
				t.Fatalf("error %q does not name the server %s", err, test.server)
			}
		})
	}
}

func TestClaudePluginConnectorRejectsANameThatIsNotAPluginServer(t *testing.T) {
	_, err := ClaudePluginConnector(t.TempDir(), "mobbin")

	if err == nil || errors.Is(err, ErrConnectorNotInstalled) {
		t.Fatalf("error = %v, want a name error", err)
	}
}

func TestClaudePluginConnectorRefusesWhatIsNotABrowserSignIn(t *testing.T) {
	tests := []struct {
		name  string
		entry string
		want  string
	}{
		{"command", `{"command":"npx","args":["mobbin"],"url":"https://api.mobbin.com/mcp"}`, "command"},
		{"headers", `{"url":"https://api.mobbin.com/mcp","headers":{"Authorization":"Bearer secret-value"}}`, "headers"},
		{"empty headers", `{"url":"https://api.mobbin.com/mcp","headers":{}}`, "headers"},
		{"headers helper", `{"url":"https://api.mobbin.com/mcp","headersHelper":"get-headers"}`, "headersHelper"},
		{"bearer token variable", `{"url":"https://api.mobbin.com/mcp","bearerTokenEnvVar":"MOBBIN_TOKEN"}`, "bearerTokenEnvVar"},
		{"env", `{"url":"https://api.mobbin.com/mcp","env":{"A":"b"}}`, "env"},
		{"no url", `{"type":"streamable-http"}`, "url"},
		{"empty url", `{"type":"streamable-http","url":""}`, "url"},
		{"not an object", `"https://api.mobbin.com/mcp"`, "object"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configDir, installPath := t.TempDir(), t.TempDir()
			installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
			writeConnectorFile(t, installPath, `{"mcpServers":{"mobbin":`+test.entry+`}}`, ".mcp.json")

			_, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

			if err == nil || errors.Is(err, ErrConnectorNotInstalled) {
				t.Fatalf("error = %v, want a refusal", err)
			}
			if !strings.Contains(err.Error(), "not a browser sign-in connector") || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error %q does not refuse over %s", err, test.want)
			}
			if strings.Contains(err.Error(), "secret-value") {
				t.Fatalf("error %q leaks the entry", err)
			}
		})
	}
}

func TestClaudePluginConnectorNamesAMalformedFileWithoutItsContent(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		elements []string
	}{
		{"installed plugins", "plugins/installed_plugins.json", []string{"plugins", "installed_plugins.json"}},
		{"manifest", "plugin.json", []string{".claude-plugin", "plugin.json"}},
		{"servers file", ".mcp.json", []string{".mcp.json"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configDir, installPath := t.TempDir(), t.TempDir()
			installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
			root := installPath
			if test.name == "installed plugins" {
				root = configDir
			}
			writeConnectorFile(t, root, "{secret-value", test.elements...)

			_, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

			if err == nil {
				t.Fatal("error = nil, want a malformed file error")
			}
			if !strings.Contains(err.Error(), filepath.Join(append([]string{root}, test.elements...)...)) {
				t.Fatalf("error %q does not name the file", err)
			}
			if strings.Contains(err.Error(), "secret-value") {
				t.Fatalf("error %q leaks the file content", err)
			}
		})
	}
}

func TestClaudePluginConnectorRefusesAServersFileOutsideThePlugin(t *testing.T) {
	configDir, installPath := t.TempDir(), t.TempDir()
	installConnectorPlugin(t, configDir, "mobbin@mobbin", "user", installPath)
	writeConnectorFile(t, installPath, `{"mcpServers":"../outside.json"}`, ".claude-plugin", "plugin.json")

	_, err := ClaudePluginConnector(configDir, "plugin:mobbin:mobbin")

	if err == nil || errors.Is(err, ErrConnectorNotInstalled) {
		t.Fatalf("error = %v, want an outside-the-plugin error", err)
	}
}

func TestClaudeConnectorStateReadsTheStatusLine(t *testing.T) {
	const detail = "  Scope: Dynamic config (from command line)\n  Type: http\n  URL: https://api.mobbin.com/mcp\n"
	tests := []struct {
		name   string
		stdout string
		exit   int
		want   string
	}{
		{"connected", "plugin:mobbin:mobbin:\n  Status: \u2714 Connected\n" + detail, 0, ConnectorConnected},
		{"connected with carriage returns", "plugin:mobbin:mobbin:\r\n  Status: \u2714 Connected\r\n" + detail, 0, ConnectorConnected},
		{"connected without a symbol in other case", "Status: CONNECTED\n", 0, ConnectorConnected},
		{"needs authentication", "plugin:mobbin:mobbin:\n  Status: \u26a0 Needs authentication\n" + detail, 0, ConnectorNeedsSignIn},
		{"failed to connect", "plugin:mobbin:mobbin:\n  Status: \u2717 Failed to connect\n" + detail, 0, "failed to connect"},
		{"paused status with a variation selector", "  Status: \u23f8\ufe0f Pending approval\n", 0, "pending approval"},
		{"not found", "No MCP server found with name: plugin:mobbin:mobbin\n", 1, ConnectorNotFound},
		{"no status line", detail, 0, "unknown"},
		{"empty status", "  Status:\n", 0, "unknown"},
		{"failing exit with a status line", "  Status: \u2717 Failed to connect\n", 1, "failed to connect"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runner := &fakeRunner{run: func(execx.Request) (execx.Result, error) {
				return execx.Result{Stdout: []byte(test.stdout), ExitCode: test.exit}, nil
			}}
			env := []string{"CLAUDE_CONFIG_DIR=" + t.TempDir()}
			dir := t.TempDir()

			got, err := ClaudeConnectorState(context.Background(), runner, dir, env, "plugin:mobbin:mobbin")

			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("state = %q, want %q", got, test.want)
			}
			if len(runner.requests) != 1 {
				t.Fatalf("runs = %d, want 1", len(runner.requests))
			}
			request := runner.requests[0]
			if request.Name != "claude" || strings.Join(request.Args, " ") != "mcp get plugin:mobbin:mobbin" || request.Dir != dir || !request.KillTree {
				t.Fatalf("request = %+v, want claude mcp get plugin:mobbin:mobbin in %s with KillTree", request, dir)
			}
			if len(request.Env) != 1 || request.Env[0] != env[0] {
				t.Fatalf("request env = %v, want %v", request.Env, env)
			}
		})
	}
}

func TestClaudeConnectorStateLimitsTheRunToNinetySeconds(t *testing.T) {
	var deadline time.Time
	var hasDeadline bool
	runner := &fakeRunnerWithContext{run: func(ctx context.Context) {
		deadline, hasDeadline = ctx.Deadline()
	}}

	_, err := ClaudeConnectorState(context.Background(), runner, t.TempDir(), nil, "plugin:mobbin:mobbin")

	if err != nil {
		t.Fatal(err)
	}
	if remaining := time.Until(deadline); !hasDeadline || remaining <= 80*time.Second || remaining > 90*time.Second {
		t.Fatalf("deadline in %v (set %t), want about 90s", remaining, hasDeadline)
	}
}

func TestClaudeConnectorStateWrapsARunErrorWithoutOutput(t *testing.T) {
	runErr := errors.New("start failed")
	runner := &fakeRunner{run: func(execx.Request) (execx.Result, error) {
		return execx.Result{Stdout: []byte("Status: secret-value"), Stderr: []byte("secret-value")}, runErr
	}}

	_, err := ClaudeConnectorState(context.Background(), runner, t.TempDir(), nil, "plugin:mobbin:mobbin")

	if !errors.Is(err, runErr) {
		t.Fatalf("error = %v, want it to wrap %v", err, runErr)
	}
	if strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("error %q leaks the output", err)
	}
}

// fakeRunnerWithContext reports the context of a run to its run function.
type fakeRunnerWithContext struct {
	run func(ctx context.Context)
}

func (r *fakeRunnerWithContext) Run(ctx context.Context, _ execx.Request) (execx.Result, error) {
	r.run(ctx)
	return execx.Result{Stdout: []byte("Status: Connected\n")}, nil
}
