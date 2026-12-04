package connections

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ceoFixture is a CEO on Claude Code started in a made-up fleet home, which is
// its own repository as the fleet's home is, with the session record and the
// user's Claude settings a test writes.
type ceoFixture struct {
	*testEnvironment
	where CEOSession
}

func newCEOFixture(t *testing.T) ceoFixture {
	t.Helper()
	e := newTestEnvironment(t)
	home := filepath.Join(filepath.Dir(e.DataDir), "fleet-home")
	if err := os.MkdirAll(filepath.Join(home, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return ceoFixture{e, CEOSession{Harness: "claude", Transcript: filepath.Join(filepath.Dir(e.DataDir), "ceo-session.jsonl"), Home: home}}
}

// settings writes the user's Claude settings, with the home's own entry,
// keyed as Claude Code keys it, holding home.
func (f ceoFixture) settings(t *testing.T, user, home string) {
	t.Helper()
	writeFile(t, filepath.Join(f.UserHome, ".claude.json"), `{`+user+`"projects":{"`+filepath.ToSlash(f.where.Home)+`":{`+home+`}}}`)
}

func (f ceoFixture) record(t *testing.T, text string) {
	t.Helper()
	writeFile(t, f.where.Transcript, text)
}

func (f ceoFixture) append(t *testing.T, text string) {
	t.Helper()
	goblinFixture{testEnvironment: f.testEnvironment, transcript: f.where.Transcript}.append(t, text)
}

// rows are items as "id group status grant", in their order.
func rows(items []Item) []string {
	listed := make([]string, 0, len(items))
	for _, item := range items {
		listed = append(listed, strings.Join([]string{item.ID, item.Group, item.Status, item.Grant}, " "))
	}
	return listed
}

// The CEO's pane lists its session's servers, each by the name its config
// gives it, since its /mcp takes no other: a loaded server read from its tools
// by the name its settings hold, one that failed, is starting or waits for a
// sign-in as its record names it, then those its Claude Code turned off for the
// home. A server whose config name could not be read offers no press.
func TestCEOListsItsServersByTheNamesItsConfigGives(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, `"claudeAiMcpEverConnected":["claude.ai Gmail","claude.ai Notion"],"mcpServers":{"github":{"command":"github-mcp"}},`,
		`"mcpServers":{"acme.docs":{"command":"acme-docs"}},"disabledMcpServers":["claude.ai Google Drive","stripe"]`)
	f.record(t, attachmentLine(t, map[string]any{
		"addedNames":        []string{"mcp__claude_ai_Gmail__send_email", "mcp__github__create_issue", "mcp__acme_docs__search", "mcp__plugin_globex_db__query", "mcp__claude_ai_Notion__authenticate", "mcp__claude-in-chrome__navigate"},
		"failedMcpServers":  []map[string]string{{"name": "sentry", "error": "Connection closed"}},
		"pendingMcpServers": []string{"context7"},
	}))

	// Act
	ceo, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	want := []string{
		"loaded:acme.docs loaded verified disable",
		"loaded:claude.ai Gmail loaded verified disable",
		"loaded:github loaded verified disable",
		"loaded:plugin_globex_db loaded verified ",
		"failed:sentry failed failed disable",
		"sign_in:claude.ai Notion needs_sign_in unauthorized disable",
		"pending:context7 loaded not_checked disable",
		"disabled:claude.ai Google Drive disabled disabled enable",
		"disabled:stripe disabled disabled enable",
	}
	if got := rows(ceo.Items); !slices.Equal(got, want) {
		t.Errorf("items =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !ceo.IsConfirmed || ceo.Harness != "claude" || ceo.Note != "" || ceo.Error != "" {
		t.Errorf("ceo = confirmed %v, harness %q, note %q, error %q, want it confirmed with nothing to say", ceo.IsConfirmed, ceo.Harness, ceo.Note, ceo.Error)
	}
	if !slices.Contains(ids(session), "loaded:claude_ai_Gmail") || offset == 0 {
		t.Errorf("session = %v to %d, want its servers by its record's own names for the next read", ids(session), offset)
	}
}

// A plugin's server switches by the name Claude Code's config gives it,
// plugin:<plugin>:<server>, read for names only from the plugins under
// ~/.claude/plugins, wherever its plugin declares it: in a file or each file of
// a list its manifest names, in its manifest itself or in its own .mcp.json,
// whether Claude Code installed it from a marketplace or synced it from the
// account's claude.ai (#3344).
func TestCEOPluginServerSwitchesByTheNameItsPluginGivesIt(t *testing.T) {
	cases := []struct {
		name     string
		isSynced bool
		// files are the plugin's own, by their paths in its folder.
		files      map[string]string
		tool, want string
	}{
		{"installed, in a file its manifest names", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex","mcpServers":"./mcp.json"}`,
			"mcp.json":                   `{"mcpServers":{"db":{"command":"globex-db"}}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, in each file of a list its manifest names", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex","mcpServers":["./search.json","./db.json"]}`,
			"search.json":                `{"mcpServers":{"search":{"command":"globex-search"}}}`,
			"db.json":                    `{"mcpServers":{"db":{"command":"globex-db"}}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, in its manifest", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, in its own .mcp.json", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex"}`,
			".mcp.json":                  `{"mcpServers":{"db":{"command":"globex-db"}}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, at the top level of its own .mcp.json", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex"}`,
			".mcp.json":                  `{"db":{"command":"globex-db"}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, in a list of a file and servers its manifest holds", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex","mcpServers":["./search.json",{"db":{"command":"globex-db"}}]}`,
			"search.json":                `{"search":{"command":"globex-search"}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"installed, beside a bundle its manifest names", false, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex","mcpServers":["./tools.mcpb","./db.json"]}`,
			"tools.mcpb":                 "PK\x03\x04 a zip archive",
			"db.json":                    `{"mcpServers":{"db":{"command":"globex-db"}}}`,
		}, "mcp__plugin_globex_db__query", "loaded:plugin:globex:db loaded verified disable"},
		{"synced from the account's claude.ai, waiting for a sign-in", true, map[string]string{
			".claude-plugin/plugin.json": `{"name":"globex"}`,
			".mcp.json":                  `{"mcpServers":{"db":{"type":"http","url":"https://db.example.test/mcp"}}}`,
		}, "mcp__plugin_globex_db__authenticate", "sign_in:plugin:globex:db needs_sign_in unauthorized disable"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newCEOFixture(t)
			plugins := filepath.Join(f.UserHome, ".claude", "plugins")
			folder := filepath.Join(plugins, "cache", "market", "globex", "1.0.0")
			if test.isSynced {
				folder = filepath.Join(plugins, "synced", "org-1_account-1", "plugin-1")
			} else {
				writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
					"globex@market": []map[string]string{{"scope": "user", "installPath": folder}},
				}}))
			}
			for path, text := range test.files {
				writeFile(t, filepath.Join(folder, filepath.FromSlash(path)), text)
			}
			f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{test.tool}}))

			// Act
			ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

			// Assert
			if got := rows(ceo.Items); !slices.Equal(got, []string{test.want}) || ceo.Error != "" {
				t.Errorf("items = %v, error %q, want %v with nothing to say", got, ceo.Error, test.want)
			}
		})
	}
}

// A plugin the board cannot read is said, and the servers of the others still
// switch by their names (#3344).
func TestCEOPluginItCannotReadIsSaidAndTheOthersStillSwitch(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	plugins := filepath.Join(f.UserHome, ".claude", "plugins")
	globex, initech := filepath.Join(plugins, "cache", "market", "globex", "1.0.0"), filepath.Join(plugins, "cache", "market", "initech", "1.0.0")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"globex@market":  []map[string]string{{"scope": "user", "installPath": globex}},
		"initech@market": []map[string]string{{"scope": "user", "installPath": initech}},
	}}))
	writeFile(t, filepath.Join(globex, ".claude-plugin", "plugin.json"), `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`)
	writeFile(t, filepath.Join(initech, ".claude-plugin", "plugin.json"), `{"name":"initech","mcpServers":`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query", "mcp__plugin_initech_search__find"}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	want := []string{"loaded:plugin:globex:db loaded verified disable", "loaded:plugin_initech_search loaded verified "}
	if got := rows(ceo.Items); !slices.Equal(got, want) || ceo.Error != "Claude Code's plugins could not be read." {
		t.Errorf("items =\n%s\nerror %q, want\n%s\nand the plugins said", strings.Join(got, "\n"), ceo.Error, strings.Join(want, "\n"))
	}
}

// Claude Code names a plugin's components by its manifest, which may name the
// plugin otherwise than its record, so its servers switch by the manifest's
// name (#3344).
func TestCEOPluginNamedOtherwiseByItsRecordSwitchesByItsManifestName(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	plugins := filepath.Join(f.UserHome, ".claude", "plugins")
	folder := filepath.Join(plugins, "cache", "market", "globex-tools", "1.0.0")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"globex-tools@market": []map[string]string{{"scope": "user", "installPath": folder}},
	}}))
	writeFile(t, filepath.Join(folder, ".claude-plugin", "plugin.json"), `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query"}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	want := []string{"loaded:plugin:globex:db loaded verified disable"}
	if got := rows(ceo.Items); !slices.Equal(got, want) || ceo.Error != "" {
		t.Errorf("items = %v, error %q, want %v with nothing to say", got, ceo.Error, want)
	}
}

// What the board cannot read of the plugins is said, and the servers of the
// plugins it can read still switch (#3344): a synced plugin beside a record
// of installed plugins it cannot read, and beside one that declares servers
// under no name, and the servers a plugin's manifest declares beside its own
// .mcp.json it cannot read, which Claude Code passes over.
func TestCEOPluginsItCannotReadAreSaidAndASyncedOneStillSwitches(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"a record of installed plugins it cannot read", map[string]string{
			"installed_plugins.json":                                     `{"version":2,"plugins":`,
			"synced/org-1_account-1/plugin-1/.claude-plugin/plugin.json": `{"name":"globex"}`,
			"synced/org-1_account-1/plugin-1/.mcp.json":                  `{"mcpServers":{"db":{"command":"globex-db"}}}`,
		}, []string{"loaded:plugin:globex:db loaded verified disable", "loaded:plugin_initech_search loaded verified "}},
		{"a synced plugin with no name", map[string]string{
			"synced/org-1_account-1/plugin-1/.claude-plugin/plugin.json": `{"name":"globex"}`,
			"synced/org-1_account-1/plugin-1/.mcp.json":                  `{"mcpServers":{"db":{"command":"globex-db"}}}`,
			"synced/org-1_account-1/plugin-2/.claude-plugin/plugin.json": `{}`,
			"synced/org-1_account-1/plugin-2/.mcp.json":                  `{"mcpServers":{"search":{"command":"initech-search"}}}`,
		}, []string{"loaded:plugin:globex:db loaded verified disable", "loaded:plugin_initech_search loaded verified "}},
		{"a plugin's own .mcp.json it cannot read, beside the servers its manifest declares", map[string]string{
			"synced/org-1_account-1/plugin-1/.claude-plugin/plugin.json": `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`,
			"synced/org-1_account-1/plugin-1/.mcp.json":                  `{"mcpServers":`,
		}, []string{"loaded:plugin:globex:db loaded verified disable", "loaded:plugin_initech_search loaded verified "}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newCEOFixture(t)
			for path, text := range test.files {
				writeFile(t, filepath.Join(f.UserHome, ".claude", "plugins", filepath.FromSlash(path)), text)
			}
			f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query", "mcp__plugin_initech_search__find"}}))

			// Act
			ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

			// Assert
			if got := rows(ceo.Items); !slices.Equal(got, test.want) || ceo.Error != "Claude Code's plugins could not be read." {
				t.Errorf("items =\n%s\nerror %q, want\n%s\nand the plugins said", strings.Join(got, "\n"), ceo.Error, strings.Join(test.want, "\n"))
			}
		})
	}
}

// A plugin's servers are named only by the plugins read now, so those of one
// taken away lose their switch though another plugin cannot be read (#3344).
func TestCEOPluginTakenAwayLosesItsSwitchThoughAnotherCannotBeRead(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	plugins := filepath.Join(f.UserHome, ".claude", "plugins")
	globex, initech := filepath.Join(plugins, "cache", "market", "globex", "1.0.0"), filepath.Join(plugins, "cache", "market", "initech", "1.0.0")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"globex@market":  []map[string]string{{"scope": "user", "installPath": globex}},
		"initech@market": []map[string]string{{"scope": "user", "installPath": initech}},
	}}))
	writeFile(t, filepath.Join(globex, ".claude-plugin", "plugin.json"), `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`)
	writeFile(t, filepath.Join(initech, ".claude-plugin", "plugin.json"), `{"name":"initech","mcpServers":`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query"}}))
	first, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"initech@market": []map[string]string{{"scope": "user", "installPath": initech}},
	}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, first, nil)

	// Assert
	want := []string{"loaded:plugin_globex_db loaded verified "}
	if got := rows(ceo.Items); !slices.Equal(got, want) || ceo.Error != "Claude Code's plugins could not be read." {
		t.Errorf("items = %v, error %q, want %v and the plugins said", got, ceo.Error, want)
	}
}

// Claude Code loads a plugin installed for one folder in that folder alone,
// so one installed for another is not read and nothing of it is said, and one
// installed for the home switches (#3344).
func TestCEOPluginInstalledForAnotherProjectIsPassedOver(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	plugins := filepath.Join(f.UserHome, ".claude", "plugins")
	globex, initech := filepath.Join(plugins, "cache", "market", "globex", "1.0.0"), filepath.Join(plugins, "cache", "market", "initech", "1.0.0")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"globex@market":  []map[string]string{{"scope": "project", "projectPath": filepath.ToSlash(f.where.Home), "installPath": globex}},
		"initech@market": []map[string]string{{"scope": "local", "projectPath": t.TempDir(), "installPath": initech}},
	}}))
	writeFile(t, filepath.Join(globex, ".claude-plugin", "plugin.json"), `{"name":"globex","mcpServers":{"db":{"command":"globex-db"}}}`)
	writeFile(t, filepath.Join(initech, ".claude-plugin", "plugin.json"), `{"name":"initech","mcpServers":`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query"}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	want := []string{"loaded:plugin:globex:db loaded verified disable"}
	if got := rows(ceo.Items); !slices.Equal(got, want) || ceo.Error != "" {
		t.Errorf("items = %v, error %q, want %v with nothing to say", got, ceo.Error, want)
	}
}

// A synced plugin that the record of installed plugins also names, spelled
// otherwise, is read once, by the name the record gives it (#3344).
func TestCEOSyncedPluginItsRecordSpellsOtherwiseIsReadOnce(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	plugins := filepath.Join(f.UserHome, ".claude", "plugins")
	folder := filepath.Join(plugins, "synced", "org-1_account-1", "plugin-1")
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"), asJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"globex@market": []map[string]string{{"scope": "user", "installPath": filepath.ToSlash(folder) + "/"}},
	}}))
	writeFile(t, filepath.Join(folder, ".claude-plugin", "plugin.json"), `{}`)
	writeFile(t, filepath.Join(folder, ".mcp.json"), `{"mcpServers":{"db":{"command":"globex-db"}}}`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__plugin_globex_db__query"}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	want := []string{"loaded:plugin:globex:db loaded verified disable"}
	if got := rows(ceo.Items); !slices.Equal(got, want) || ceo.Error != "" {
		t.Errorf("items = %v, error %q, want %v with nothing to say", got, ceo.Error, want)
	}
}

// A server the CEO's Claude Code turned off reads Off at once, though its
// record still lists the tools it had, since its record says so only from its
// next turn.
func TestCEOServerTurnedOffReadsOffAtOnce(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, `"mcpServers":{"github":{"command":"github-mcp"}},`, `"disabledMcpServers":[]`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__github__create_issue"}}))
	on, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
	f.settings(t, `"mcpServers":{"github":{"command":"github-mcp"}},`, `"disabledMcpServers":["github"]`)

	// Act
	off, _, _ := f.ReadCEO(f.where, offset, on, session)

	// Assert
	if got := rows(on.Items); !slices.Equal(got, []string{"loaded:github loaded verified disable"}) {
		t.Errorf("before = %v, want github on", got)
	}
	if got := rows(off.Items); !slices.Equal(got, []string{"disabled:github disabled disabled enable"}) {
		t.Errorf("after = %v, want github off and listed once", got)
	}
}

// A server turned on again stays listed, starting, until its record names it,
// which it does only from its next turn: the pane's row neither leaves nor
// reads Off meanwhile.
func TestCEOServerTurnedOnStaysListedUntilItsRecordNamesIt(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, `"mcpServers":{"stripe":{"command":"stripe-mcp"}},`, `"disabledMcpServers":["stripe"]`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__github__create_issue"}}))
	off, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
	f.settings(t, `"mcpServers":{"stripe":{"command":"stripe-mcp"}},`, `"disabledMcpServers":[]`)

	// Act
	turnedOn, session, offset := f.ReadCEO(f.where, offset, off, session)
	stillWaiting, session, offset := f.ReadCEO(f.where, offset, turnedOn, session)
	f.append(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__stripe__create_charge"}}))
	loaded, _, _ := f.ReadCEO(f.where, offset, stillWaiting, session)

	// Assert
	if got := find(t, off.Items, "disabled:stripe"); got.Grant != "enable" {
		t.Fatalf("premise: stripe = %q, want it off", got.Group)
	}
	for when, ceo := range map[string]CEO{"turned on": turnedOn, "read again": stillWaiting} {
		got := find(t, ceo.Items, "on:stripe")
		if got.Group != GroupLoaded || got.Status != StatusNotChecked || got.Grant != "disable" || slices.Contains(ids(ceo.Items), "disabled:stripe") {
			t.Errorf("%s: stripe = %q %q %q, want it on and starting", when, got.Group, got.Status, got.Grant)
		}
	}
	if got := find(t, loaded.Items, "loaded:stripe"); got.Status != StatusVerified || got.Grant != "disable" || slices.Contains(ids(loaded.Items), "on:stripe") {
		t.Errorf("once its record names it, stripe = %q %q among %v, want it loaded and listed once", got.Status, got.Grant, ids(loaded.Items))
	}
}

// A server turned on again stays listed only while its config names it, since
// only then does its record name it by that name from its next turn: one
// taken out of its config leaves, and one no config the board reads names is
// listed once, by its tools, from its next turn.
func TestCEOServerTurnedOnStaysListedOnlyWhileItsConfigNamesIt(t *testing.T) {
	cases := []struct {
		name, server, user, userAfter, tool string
		want                                []string
	}{
		{"taken out of its config", "stripe", `"mcpServers":{"stripe":{"command":"stripe-mcp"}},`, ``, "", nil},
		{"named by no config the board reads", "plugin:globex:db", ``, ``, "mcp__plugin_globex_db__query", []string{"loaded:plugin_globex_db loaded verified "}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newCEOFixture(t)
			f.settings(t, test.user, `"disabledMcpServers":["`+test.server+`"]`)
			f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{}}))
			off, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
			f.settings(t, test.user, `"disabledMcpServers":[]`)
			turnedOn, session, offset := f.ReadCEO(f.where, offset, off, session)
			f.settings(t, test.userAfter, `"disabledMcpServers":[]`)
			if test.tool != "" {
				f.append(t, attachmentLine(t, map[string]any{"addedNames": []string{test.tool}}))
			}

			// Act
			later, _, _ := f.ReadCEO(f.where, offset, turnedOn, session)

			// Assert
			if got := rows(later.Items); !slices.Equal(got, test.want) {
				t.Errorf("items = %v, want %v", got, test.want)
			}
		})
	}
}

// Settings it cannot read, as while Claude Code writes them, leave the servers
// they showed off or turned on again as they were, and say they could not be
// read: none reads as turned on again for it.
func TestCEOSettingsItCannotReadLeaveWhatTheyShowedAsItWas(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	servers := `"mcpServers":{"github":{"command":"github-mcp"},"stripe":{"command":"stripe-mcp"}},`
	f.settings(t, servers, `"disabledMcpServers":["github","stripe"]`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{}}))
	off, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
	f.settings(t, servers, `"disabledMcpServers":["stripe"]`)
	shown, session, offset := f.ReadCEO(f.where, offset, off, session)
	writeFile(t, filepath.Join(f.UserHome, ".claude.json"), `{"projects":`)

	// Act
	unreadable, _, _ := f.ReadCEO(f.where, offset, shown, session)

	// Assert
	want := []string{"disabled:stripe disabled disabled enable", "on:github loaded not_checked disable"}
	if got := rows(shown.Items); !slices.Equal(got, want) {
		t.Fatalf("premise: items = %v, want %v", got, want)
	}
	if got := rows(unreadable.Items); !slices.Equal(got, want) || !strings.Contains(unreadable.Error, "Claude's own settings") {
		t.Errorf("with its settings unreadable, items = %v and error %q, want %v and the settings named", got, unreadable.Error, want)
	}
}

// A record it cannot read through leaves the CEO's servers as its last read
// said, and is read again from where that read began, so no line goes
// unread.
func TestCEORecordItCannotReadKeepsWhatItSaid(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, `"mcpServers":{"github":{"command":"github-mcp"}},`, ``)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__github__create_issue"}}))
	read, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
	if err := os.Remove(f.where.Transcript); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.where.Transcript, 0o700); err != nil {
		t.Fatal(err)
	}

	// Act
	unread, kept, next := f.ReadCEO(f.where, offset, read, session)

	// Assert
	if !unread.IsConfirmed || unread.Note != "" || !slices.Equal(rows(unread.Items), rows(read.Items)) || !slices.Equal(ids(kept), ids(session)) || next != offset {
		t.Errorf("unreadable record = confirmed %v, note %q, items %v, session %v from %d; want %v and %v from %d as read before", unread.IsConfirmed, unread.Note, rows(unread.Items), ids(kept), next, rows(read.Items), ids(session), offset)
	}
}

// Claude Code keys its settings for a folder by the repository that holds the
// folder, so the CEO's home is read from that repository's entry, not from an
// entry of the home's own path.
func TestCEOReadsItsHomesSettingsFromTheRepositoryHoldingIt(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	repository := f.where.Home
	f.where.Home = filepath.Join(repository, "fleet")
	if err := os.MkdirAll(f.where.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.UserHome, ".claude.json"), `{"projects":{
		"`+filepath.ToSlash(repository)+`":{"disabledMcpServers":["stripe"]},
		"`+filepath.ToSlash(f.where.Home)+`":{"disabledMcpServers":["github"]}
	}}`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	if got := rows(ceo.Items); !slices.Equal(got, []string{"disabled:stripe disabled disabled enable"}) {
		t.Errorf("items = %v, want the repository's entry, which turned stripe off", got)
	}
}

// A server read from its tools whose tool name two config names share is
// listed with no press, since its /mcp takes only one of them.
func TestCEOServerTwoConfigNamesShareOffersNoPress(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, ``, `"mcpServers":{"acme.docs":{"command":"acme-docs"}}`)
	writeFile(t, filepath.Join(f.where.Home, ".mcp.json"), `{"mcpServers":{"acme docs":{"command":"acme-docs"}}}`)
	f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__acme_docs__search"}}))

	// Act
	ceo, _, _ := f.ReadCEO(f.where, 0, CEO{}, nil)

	// Assert
	if got := rows(ceo.Items); !slices.Equal(got, []string{"loaded:acme_docs loaded verified "}) {
		t.Errorf("items = %v, want acme_docs listed by its tool name with no press", got)
	}
}

// Until its record names its servers the CEO's level says so, and still lists
// what its Claude Code turned off; unreadable settings are said, not hidden.
func TestCEOWithNoRecordYetSaysSoAndListsWhatIsOff(t *testing.T) {
	// Arrange
	f := newCEOFixture(t)
	f.settings(t, ``, `"disabledMcpServers":["stripe"]`)
	f.where.Transcript = ""
	broken := newCEOFixture(t)
	writeFile(t, filepath.Join(broken.UserHome, ".claude.json"), `{"projects":`)
	writeFile(t, filepath.Join(broken.where.Home, ".mcp.json"), `{"mcpServers":`)
	broken.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__github__create_issue"}}))

	// Act
	waiting, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)
	unreadable, _, _ := broken.ReadCEO(broken.where, 0, CEO{}, nil)

	// Assert
	if waiting.IsConfirmed || !strings.Contains(waiting.Note, "has not recorded") || session != nil || offset != 0 {
		t.Errorf("ceo with no record = confirmed %v, note %q, session %v at %d, want it unconfirmed and told why", waiting.IsConfirmed, waiting.Note, session, offset)
	}
	if got := rows(waiting.Items); !slices.Equal(got, []string{"disabled:stripe disabled disabled enable"}) {
		t.Errorf("items = %v, want stripe still listed off", got)
	}
	if !strings.Contains(unreadable.Error, "Claude's own settings") || !strings.Contains(unreadable.Error, ".mcp.json") {
		t.Errorf("error = %q, want both unreadable files named", unreadable.Error)
	}
	if got := rows(unreadable.Items); !slices.Equal(got, []string{"loaded:github loaded verified "}) {
		t.Errorf("items = %v, want github listed with no press, since no config name could be read", got)
	}
}

// A CEO on a harness that records no servers lists none and says why.
func TestCEOOfAnotherHarnessListsNoServers(t *testing.T) {
	cases := []struct{ harness, note string }{
		{"codex", "Codex does not record"},
		{"pi", "Pi loads no MCP servers"},
		{"gemini", "does not record which servers loaded"},
	}
	for _, test := range cases {
		t.Run(test.harness, func(t *testing.T) {
			// Arrange
			f := newCEOFixture(t)
			f.where.Harness = test.harness
			f.settings(t, ``, `"disabledMcpServers":["stripe"]`)
			f.record(t, attachmentLine(t, map[string]any{"addedNames": []string{"mcp__github__create_issue"}}))

			// Act
			ceo, session, offset := f.ReadCEO(f.where, 0, CEO{}, nil)

			// Assert
			if len(ceo.Items) != 0 || session != nil || offset != 0 || ceo.IsConfirmed || !strings.Contains(ceo.Note, test.note) {
				t.Errorf("ceo = %v, confirmed %v, note %q, want no servers and %q", ids(ceo.Items), ceo.IsConfirmed, ceo.Note, test.note)
			}
		})
	}
}

// A server's tool name is the one Claude Code writes: each character other
// than a letter, a digit, _ or - as _, and for a claude.ai connector each run
// of _ as one, with none at the ends.
func TestToolNameIsTheNameClaudeCodeGivesAServersTools(t *testing.T) {
	cases := map[string]string{
		"github":                 "github",
		"acme-docs":              "acme-docs",
		"acme.docs":              "acme_docs",
		"acme..docs v2":          "acme__docs_v2",
		"claude.ai Google Drive": "claude_ai_Google_Drive",
		"claude.ai  Notion (EU)": "claude_ai_Notion_EU",
	}
	for name, want := range cases {
		if got := toolName(name); got != want {
			t.Errorf("toolName(%q) = %q, want %q", name, got, want)
		}
	}
}

// A plugin installed or taken away reads the CEO again though its record did
// not grow, since its plugin servers' names come from its plugins (#3344).
func TestTheCEOIsReadAgainWhenItsPluginsChange(t *testing.T) {
	// Arrange
	f := newSnapshotFixture(t)
	transcript := filepath.Join(t.TempDir(), "ceo.jsonl")
	writeFile(t, transcript, "{}\n")
	where := CEOSession{Harness: "claude", Transcript: transcript, Home: t.TempDir()}
	reads := 0
	f.snapshots.CEOSession = func() CEOSession { return where }
	f.snapshots.ReadCEO = func(at CEOSession, _ int64, _ CEO, _ []Item) (CEO, []Item, int64) {
		reads++
		return CEO{Harness: at.Harness, IsConfirmed: true, Level: Level{Items: []Item{{ID: "loaded:github", Level: LevelCEO, Group: GroupLoaded, Name: "github", Status: StatusVerified, Grant: "disable"}}}}, nil, sizeOf(at.Transcript)
	}
	f.tick()

	// Act
	writeFile(t, filepath.Join(f.snapshots.Env.UserHome, ".claude", "plugins", "installed_plugins.json"), `{"version":2,"plugins":{}}`)
	f.tick()

	// Assert
	if reads != 2 {
		t.Errorf("%d reads, want a second once its plugins changed", reads)
	}
}

// The CEO is read on a tick and again only once its record grew or a press
// asks, its snapshot is kept for a restart, and it is let go once no CEO is
// registered and running.
func TestTheCEOIsReadOnChangeKeptAndLetGo(t *testing.T) {
	// Arrange
	f := newSnapshotFixture(t)
	transcript := filepath.Join(t.TempDir(), "ceo.jsonl")
	writeFile(t, transcript, "{}\n")
	where := CEOSession{Harness: "claude", Transcript: transcript, Home: t.TempDir()}
	reads := 0
	watch := func(snapshots *Snapshots) {
		snapshots.CEOSession = func() CEOSession { return where }
		snapshots.ReadCEO = func(at CEOSession, _ int64, _ CEO, _ []Item) (CEO, []Item, int64) {
			reads++
			return CEO{Harness: at.Harness, IsConfirmed: true, Level: Level{Items: []Item{{ID: "loaded:github", Level: LevelCEO, Group: GroupLoaded, Name: "github", Status: StatusVerified, Grant: "disable"}}}}, nil, sizeOf(at.Transcript)
		}
	}
	watch(f.snapshots)

	// Act and Assert: a tick reads it once, and a second reads nothing new.
	f.tick()
	f.tick()
	if reads != 1 || f.snapshots.Read().CEO == nil || find(t, f.snapshots.Read().CEO.Items, "loaded:github").CheckedAt.IsZero() {
		t.Fatalf("after two ticks: %d reads, view %+v, want one read, shown and dated", reads, f.snapshots.Read().CEO)
	}
	// Its record grew.
	goblinFixture{transcript: transcript}.append(t, "{}\n")
	f.tick()
	// A press asks.
	if err := f.snapshots.Refresh(RefreshCEO, ""); err != nil {
		t.Fatal(err)
	}
	f.snapshots.work.Wait()
	if reads != 3 {
		t.Fatalf("after its record grew and a refresh: %d reads, want 3", reads)
	}
	// A restart shows it from its file before any read.
	f.snapshots.Close()
	reopened := f.open(t)
	watch(reopened)
	if reopened.Read().CEO == nil || reads != 3 {
		t.Fatalf("after a restart: view %+v after %d reads, want the kept CEO and no read", reopened.Read().CEO, reads)
	}
	// No CEO runs.
	where = CEOSession{}
	reopened.tick(nil)
	reopened.work.Wait()
	if reopened.Read().CEO != nil {
		t.Fatalf("with no CEO running the view still shows %+v", reopened.Read().CEO)
	}
	if _, err := os.Stat(filepath.Join(f.folder, ceoPath)); !os.IsNotExist(err) {
		t.Errorf("the CEO's snapshot file is still kept: %v", err)
	}
}

// A refresh of the CEO is one of the levels a refresh names.
func TestRefreshOfTheCEOIsALevel(t *testing.T) {
	// Arrange
	f := newSnapshotFixture(t)

	// Act
	err := f.snapshots.Refresh(RefreshCEO, "anything")
	unknown := f.snapshots.Refresh("ceos", "")
	f.snapshots.work.Wait()

	// Assert
	if err != nil || !errors.Is(unknown, ErrUnknownLevel) {
		t.Errorf("refresh of the CEO = %v, of ceos = %v, want nil and ErrUnknownLevel", err, unknown)
	}
	if f.snapshots.Read().CEO != nil {
		t.Errorf("with no CEO session to read the view shows %+v", f.snapshots.Read().CEO)
	}
}
