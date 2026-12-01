package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/connections"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const (
	addAcmeManifest   = `{"project":"acme","services":[{"name":"keyed","method":"env","env":["ACME_KEY"]},{"name":"resend","method":"env","env":["RESEND_API_KEY"]}]}`
	addGlobexManifest = `{"project":"globex","services":[{"note":"copied as written","name":"tokens","method":"env","env":["GLOBEX_TOKEN"]},{"name":"keyed","method":"env","env":["GLOBEX_KEY"]}]}`
	// globexMCPConfig holds a value that no wake may carry.
	globexMCPConfig = `{"mcpServers":{"linear":{"command":"npx","env":{"LINEAR_MODE":"stand-in-value"}}}}`
)

// addBoard is a supervisor whose saved snapshot lists the made-up projects acme,
// whose manifest declares keyed and resend and which lists the MCP servers docs and neon,
// and globex, whose manifest declares tokens and keyed and which lists the MCP
// server linear. The recheck of a project counts itself in the returned map's
// counter and starts nothing. It returns the service, the two manifests' paths,
// acme's checkout and that counter.
func addBoard(t *testing.T) (*Service, string, string, string, *atomic.Int32) {
	t.Helper()
	t.Setenv(auth.StoreDirEnv, t.TempDir())
	store, h := testStore(t)
	checked := time.Now().Add(-time.Minute)
	checkouts := map[string]string{}
	manifests := map[string]string{"acme": addAcmeManifest, "globex": addGlobexManifest}
	server := func(name string) connections.Item {
		return connections.Item{ID: "mcp:" + name, Level: connections.LevelProject, Group: connections.GroupMCP, Kind: "mcp", Name: name, Status: connections.StatusMissing, CheckedAt: checked}
	}
	items := map[string][]connections.Item{"acme": {server("docs"), server("neon")}, "globex": {server("linear")}}
	files := map[string]string{}
	for name, manifest := range manifests {
		checkouts[name] = filepath.Join(h.Root, "projects", name)
		data, err := json.Marshal(connections.Project{Name: name, Path: checkouts[name], Level: connections.Level{CheckedAt: checked, Items: items[name]}})
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join(h.State, connectorsFolder, "projects", name+".json")] = string(data)
		files[auth.ManifestPath(h.Data, name)] = manifest
	}
	files[filepath.Join(checkouts["globex"], ".mcp.json")] = globexMCPConfig
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := boardService(store)
	rechecks := &atomic.Int32{}
	snapshots := s.connectors()
	t.Cleanup(snapshots.Close)
	snapshots.CheckProject = func(_ context.Context, name, _ string) connections.Level {
		if name == "acme" {
			rechecks.Add(1)
		}
		return connections.Level{Items: items[name]}
	}
	return s, auth.ManifestPath(h.Data, "acme"), auth.ManifestPath(h.Data, "globex"), checkouts["acme"], rechecks
}

// pendingWake is the detail of the wake that names text, "" when none does.
func pendingWake(t *testing.T, s *Service, text string) string {
	t.Helper()
	pending, err := wake.Pending(s.Store.Home.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range pending {
		if strings.Contains(record.Detail, text) {
			return record.Detail
		}
	}
	return ""
}

// Add from his own board declares a service in the project's auth.json, from
// the catalog or copied word for word from another project's, rechecks the
// project and tells the CEO. An MCP server is written nowhere, since a
// project's .mcp.json is a file of its repository: the CEO is told to add it
// through a pull request, with the catalog's URL or the project to copy it from,
// and never with the entry itself.
func TestAddDeclaresAServiceAndAsksForAnMCPServerThroughAPullRequest(t *testing.T) {
	cases := []struct {
		name, body, told string
		wantServices     string
		isServer         bool
	}{
		{
			name: "catalog service", body: `{"project":"acme","connection":"service:stripe","from":""}`,
			told:         "the Overlord added the service stripe to acme's auth.json from the catalog, from his own board",
			wantServices: "keyed,resend,stripe",
		},
		{
			name: "service copied from a project", body: `{"project":"acme","connection":"service:tokens","from":"globex"}`,
			told:         "the Overlord added the service tokens to acme's auth.json from globex's auth.json, from his own board",
			wantServices: "keyed,resend,tokens",
		},
		{
			name: "catalog MCP server", body: `{"project":"acme","connection":"mcp:sentry","from":""}`, isServer: true,
			told:         "the Overlord asked to add the MCP server sentry to acme's .mcp.json, a file of its repository: add it through a pull request. Its URL is https://mcp.sentry.dev/mcp.",
			wantServices: "keyed,resend",
		},
		{
			name: "MCP server copied from a project", body: `{"project":"acme","connection":"mcp:linear","from":"globex"}`, isServer: true,
			told:         "the Overlord asked to add the MCP server linear to acme's .mcp.json, a file of its repository: add it through a pull request. Copy its entry from globex's .mcp.json.",
			wantServices: "keyed,resend",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, acmePath, globexPath, checkout, rechecks := addBoard(t)
			asOverlordsBoard(s)

			// Act
			code, body := askTheBoard(t, s, "POST", "/api/connectors/add", test.body, nil)

			// Assert
			if code != http.StatusOK || !strings.Contains(body, `"catalog":[`) || strings.Contains(body, "stand-in-value") {
				t.Fatalf("add = %d %s, want 200 and the snapshots", code, body)
			}
			manifest, err := auth.LoadManifest(s.Store.Home.Data, "acme")
			var names []string
			for _, service := range manifest.Services {
				names = append(names, service.Name)
			}
			if err != nil || strings.Join(names, ",") != test.wantServices {
				t.Fatalf("acme declares %v (%v), want %s", names, err, test.wantServices)
			}
			if globex, err := os.ReadFile(globexPath); err != nil || string(globex) != addGlobexManifest {
				t.Fatalf("globex manifest = %s (%v), want it unchanged", globex, err)
			}
			if test.isServer {
				if acme, err := os.ReadFile(acmePath); err != nil || string(acme) != addAcmeManifest {
					t.Fatalf("acme manifest = %s (%v), want it unchanged", acme, err)
				}
				if _, err := os.Stat(filepath.Join(checkout, ".mcp.json")); !os.IsNotExist(err) {
					t.Fatalf(".mcp.json stat = %v, want none written", err)
				}
			} else {
				deadline := time.Now().Add(time.Minute)
				for rechecks.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if rechecks.Load() != 1 {
					t.Fatalf("acme was checked %d times, want once for the add", rechecks.Load())
				}
			}
			detail := pendingWake(t, s, "connections: "+test.told)
			if detail == "" || strings.Contains(detail, "stand-in-value") || strings.Contains(detail, `"command"`) {
				t.Fatalf("wake = %q, want the CEO told %q and no entry of a file", detail, test.told)
			}
		})
	}
}

// A copied service is word for word what the other project's auth.json holds,
// its keys in the order they were written.
func TestAddCopiesAServiceWordForWord(t *testing.T) {
	// Arrange
	s, acmePath, _, _, _ := addBoard(t)
	asOverlordsBoard(s)

	// Act
	code, body := askTheBoard(t, s, "POST", "/api/connectors/add", `{"project":"acme","connection":"service:tokens","from":"globex"}`, nil)

	// Assert
	data, err := os.ReadFile(acmePath)
	var file struct {
		Services []json.RawMessage `json:"services"`
	}
	if code != http.StatusOK || err != nil || json.Unmarshal(data, &file) != nil || len(file.Services) != 3 {
		t.Fatalf("add = %d %s, acme manifest = %s (%v), want three services", code, body, data, err)
	}
	var copied bytes.Buffer
	if err := json.Compact(&copied, file.Services[2]); err != nil || copied.String() != `{"note":"copied as written","name":"tokens","method":"env","env":["GLOBEX_TOKEN"]}` {
		t.Fatalf("copied entry = %s (%v), want it as globex wrote it", copied.String(), err)
	}
}

// An Add that is refused says why and changes nothing: a board that is not his
// own, a body with another field, a project or a source the page does not list,
// a service or an MCP server the catalog does not offer or the source does not
// have, one the project already declares or lists, and another kind of item.
func TestAddRefusesAndChangesNothing(t *testing.T) {
	cases := []struct {
		name, body, want string
		isHisBoard       bool
		code             int
	}{
		{name: "not his board", body: `{"project":"acme","connection":"service:stripe","from":""}`, want: "Add it in the Code Goblins window", code: http.StatusForbidden},
		{name: "another field", body: `{"project":"acme","connection":"service:stripe","from":"","value":"x"}`, want: "Choose a connector to add.", isHisBoard: true, code: http.StatusBadRequest},
		{name: "project not listed", body: `{"project":"initech","connection":"service:stripe","from":""}`, want: "This project is not listed.", isHisBoard: true, code: http.StatusConflict},
		{name: "source not listed", body: `{"project":"acme","connection":"service:tokens","from":"initech"}`, want: "This project is not listed.", isHisBoard: true, code: http.StatusConflict},
		{name: "service the catalog does not offer", body: `{"project":"acme","connection":"service:nope","from":""}`, want: "Discover does not offer nope as a service", isHisBoard: true, code: http.StatusConflict},
		{name: "MCP server offered as a service", body: `{"project":"acme","connection":"service:linear","from":""}`, want: "Discover does not offer linear as a service", isHisBoard: true, code: http.StatusConflict},
		{name: "service the project declares", body: `{"project":"acme","connection":"service:resend","from":""}`, want: "already declares resend", isHisBoard: true, code: http.StatusConflict},
		{name: "service the source lacks", body: `{"project":"acme","connection":"service:stripe","from":"globex"}`, want: "no longer declares stripe", isHisBoard: true, code: http.StatusConflict},
		{name: "copied service the project declares", body: `{"project":"acme","connection":"service:keyed","from":"globex"}`, want: "already declares keyed", isHisBoard: true, code: http.StatusConflict},
		{name: "MCP server the catalog does not offer", body: `{"project":"acme","connection":"mcp:nope","from":""}`, want: "Discover does not offer nope as an MCP server", isHisBoard: true, code: http.StatusConflict},
		{name: "service offered as an MCP server", body: `{"project":"acme","connection":"mcp:resend","from":""}`, want: "Discover does not offer resend as an MCP server", isHisBoard: true, code: http.StatusConflict},
		{name: "MCP server the project lists", body: `{"project":"acme","connection":"mcp:neon","from":""}`, want: "neon is already declared in acme's .mcp.json", isHisBoard: true, code: http.StatusConflict},
		{name: "MCP server the source lacks", body: `{"project":"acme","connection":"mcp:sentry","from":"globex"}`, want: "globex's .mcp.json no longer lists sentry", isHisBoard: true, code: http.StatusConflict},
		{name: "another kind of item", body: `{"project":"acme","connection":"cli:gh","from":""}`, want: "Discover adds only a service or an MCP server.", isHisBoard: true, code: http.StatusConflict},
		{name: "nameless service", body: `{"project":"acme","connection":"service:","from":""}`, want: "Discover adds only a service or an MCP server.", isHisBoard: true, code: http.StatusConflict},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, acmePath, globexPath, checkout, rechecks := addBoard(t)
			if test.isHisBoard {
				asOverlordsBoard(s)
			}

			// Act
			code, body := askTheBoard(t, s, "POST", "/api/connectors/add", test.body, nil)

			// Assert
			if code != test.code || !strings.Contains(body, test.want) || strings.Contains(body, "stand-in-value") {
				t.Fatalf("add = %d %s, want %d %q", code, body, test.code, test.want)
			}
			for path, want := range map[string]string{acmePath: addAcmeManifest, globexPath: addGlobexManifest} {
				if manifest, err := os.ReadFile(path); err != nil || string(manifest) != want {
					t.Fatalf("manifest %s = %s (%v), want it unchanged", path, manifest, err)
				}
			}
			if _, err := os.Stat(filepath.Join(checkout, ".mcp.json")); !os.IsNotExist(err) {
				t.Fatalf(".mcp.json stat = %v, want none written", err)
			}
			if pending, err := wake.Pending(s.Store.Home.State); err != nil || slices.ContainsFunc(pending, func(record wake.Record) bool { return strings.Contains(record.Detail, "connections:") }) {
				t.Fatalf("wakes = %+v (%v), want none for a refusal", pending, err)
			}
			if rechecks.Load() != 0 {
				t.Fatalf("acme was checked %d times, want none", rechecks.Load())
			}
		})
	}
}

// The page's read carries the catalog Discover offers, each entry with its
// connection id, kind, credential names and URL, and none of its own state.
func TestReadingConnectorsCarriesTheCatalog(t *testing.T) {
	// Arrange
	s, _, _, _, _ := addBoard(t)

	// Act
	code, body := askTheBoard(t, s, "GET", "/api/connectors", "", nil)

	// Assert
	var reply struct {
		Catalog []connections.CatalogEntry `json:"catalog"`
	}
	if err := json.Unmarshal([]byte(body), &reply); code != http.StatusOK || err != nil {
		t.Fatalf("read = %d %s (%v)", code, body, err)
	}
	if !slices.EqualFunc(reply.Catalog, connections.Catalog(), func(got, want connections.CatalogEntry) bool {
		return got.ID == want.ID && got.Name == want.Name && got.Kind == want.Kind && got.URL == want.URL && slices.Equal(got.Credentials, want.Credentials)
	}) || len(reply.Catalog) == 0 {
		t.Fatalf("catalog = %+v, want the catalog's entries", reply.Catalog)
	}
	if !strings.Contains(body, `{"id":"mcp:sentry","name":"Sentry","kind":"mcp","credentials":[],"url":"https://mcp.sentry.dev/mcp"}`) {
		t.Fatalf("read = %s, want an MCP server's credentials as an empty list", body)
	}
}
