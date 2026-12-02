package connections

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
)

const stripeEntry = `{"name":"stripe","method":"env","env":["STRIPE_SECRET_KEY"],"url":"https://dashboard.stripe.com/apikeys"}`

const acmeServices = `[
	{"name":"hosted","method":"oauth","url":"https://login.acme.example/start","note":"kept as written"},
	{"name":"keyed","method":"env","env":["ACME_KEY"],"optional":true,"note":"another one"}
]`

var acmeEntries = []string{
	`{"name":"hosted","method":"oauth","url":"https://login.acme.example/start","note":"kept as written"}`,
	`{"name":"keyed","method":"env","env":["ACME_KEY"],"optional":true,"note":"another one"}`,
}

// declaredEntries is each service entry of a project's auth.json as its file
// holds it, with its whitespace taken out.
func declaredEntries(t *testing.T, e *testEnvironment, project string) string {
	t.Helper()
	data, err := os.ReadFile(auth.ManifestPath(e.DataDir, project))
	if err != nil {
		t.Fatal(err)
	}
	var file manifestFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	entries := make([]string, 0, len(file.Services))
	for _, raw := range file.Services {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, compact.String())
	}
	return strings.Join(entries, "\n")
}

// Add of a catalog service declares it after the others, with the variables and
// the page the catalog names, and writes every other service back as it was
// written.
func TestAddCatalogServiceKeepsEveryOtherServiceWordForWord(t *testing.T) {
	// Arrange
	e := newTestEnvironment(t)
	e.manifest(t, "acme", acmeServices)
	entry, isOffered := CatalogEntryByID("service:stripe")
	if !isOffered {
		t.Fatal("the catalog does not offer service:stripe")
	}

	// Act
	err := e.AddCatalogService("acme", entry)

	// Assert
	if err != nil {
		t.Fatalf("AddCatalogService = %v, want nil", err)
	}
	want := strings.Join(append(acmeEntries, stripeEntry), "\n")
	if got := declaredEntries(t, e, "acme"); got != want {
		t.Fatalf("services = %s, want the others as written and stripe last: %s", got, want)
	}
	if _, err := auth.LoadManifest(e.DataDir, "acme"); err != nil {
		t.Fatalf("the manifest no longer loads: %v", err)
	}
}

// A project that has no auth.json gets one, at the path the manifest is read
// from, that names the project and declares only the service.
func TestAddCatalogServiceMakesTheManifestOfAProjectWithNone(t *testing.T) {
	// Arrange
	e := newTestEnvironment(t)
	entry, _ := CatalogEntryByID("service:openrouter")

	// Act
	err := e.AddCatalogService("projects/Acme", entry)

	// Assert
	if err != nil {
		t.Fatalf("AddCatalogService = %v, want nil", err)
	}
	manifest, err := auth.LoadManifest(e.DataDir, "Acme")
	if err != nil || manifest.Project != "Acme" || len(manifest.Services) != 1 {
		t.Fatalf("manifest = %+v (%v), want Acme with one service", manifest, err)
	}
	if service := manifest.Services[0]; service.Name != "openrouter" || service.Method != auth.MethodEnv || strings.Join(service.Env, ",") != "OPENROUTER_API_KEY" || service.URL != "https://openrouter.ai/settings/keys" {
		t.Fatalf("service = %+v, want openrouter as the catalog names it", service)
	}
}

// An Add that cannot be done says why and writes nothing: a service the project
// declares and a manifest that does not load.
func TestAddCatalogServiceRefusesAndChangesNothing(t *testing.T) {
	cases := []struct {
		name, services, id, want string
	}{
		{name: "already declared", services: `[{"name":"stripe","method":"env","env":["OTHER_KEY"]}]`, id: "service:stripe", want: "already declares stripe"},
		{name: "manifest does not load", services: `[{"name":"keyed","method":"unknown"}]`, id: "service:stripe", want: "could not be read"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			e := newTestEnvironment(t)
			e.manifest(t, "acme", test.services)
			path := auth.ManifestPath(e.DataDir, "acme")
			before, _ := os.ReadFile(path)
			entry, _ := CatalogEntryByID(test.id)

			// Act
			err := e.AddCatalogService("acme", entry)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("AddCatalogService = %v, want %q", err, test.want)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Fatalf("manifest = %s, want it unchanged from %s", after, before)
			}
		})
	}
}

// Adds and a Remove of one project's auth.json that overlap each keep their
// change: every service added is declared and the one removed is gone.
func TestOverlappingAddsAndRemoveKeepEveryChange(t *testing.T) {
	// Arrange
	e := newTestEnvironment(t)
	e.manifest(t, "acme", acmeServices)
	var added []string
	var wait sync.WaitGroup
	errs := make(chan error, len(Catalog())+1)

	// Act
	for _, entry := range Catalog() {
		if entry.Kind != "service" {
			continue
		}
		added = append(added, strings.TrimPrefix(entry.ID, "service:"))
		wait.Go(func() { errs <- e.AddCatalogService("acme", entry) })
	}
	wait.Go(func() { errs <- e.RemoveService("acme", "hosted", time.Now()) })
	wait.Wait()
	close(errs)

	// Assert
	for err := range errs {
		if err != nil {
			t.Fatalf("an overlapping change = %v, want nil", err)
		}
	}
	manifest, err := auth.LoadManifest(e.DataDir, "acme")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, service := range manifest.Services {
		names = append(names, service.Name)
	}
	slices.Sort(names)
	want := append([]string{"keyed"}, added...)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("acme declares %v, want %v", names, want)
	}
}

// Copy puts the service's entry of one project's auth.json in another's, word
// for word, its keys in the order they were written, and makes the manifest of
// a project that has none.
func TestCopyServiceCopiesTheEntryWordForWord(t *testing.T) {
	const copied = `{"method":"env","name":"keyed","env":["ACME_KEY"],"probe":["acme","check"],"note":"order kept","optional":true}`
	const tool = `{"name":"tool","method":"cli","login":["tool","login"]}`
	cases := []struct {
		name, target, want string
	}{
		{name: "project that declares others", target: `[` + tool + `]`, want: tool + "\n" + copied},
		{name: "project with no auth.json", want: copied},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			e := newTestEnvironment(t)
			e.manifest(t, "acme", `[{"name":"hosted","method":"oauth"},`+copied+`]`)
			if test.target != "" {
				e.manifest(t, "globex", test.target)
			}

			// Act
			err := e.CopyService("acme", "globex", "keyed")

			// Assert
			if err != nil {
				t.Fatalf("CopyService = %v, want nil", err)
			}
			if got := declaredEntries(t, e, "globex"); got != test.want {
				t.Fatalf("services = %s, want %s", got, test.want)
			}
			if manifest, err := auth.LoadManifest(e.DataDir, "globex"); err != nil || manifest.Project != "globex" {
				t.Fatalf("manifest = %+v (%v), want globex's, loading", manifest, err)
			}
		})
	}
}

// A Copy that cannot be done says why and writes nothing: a source that does not
// declare the service, has no auth.json or does not load, and a target that
// already declares it.
func TestCopyServiceRefusesAndChangesNothing(t *testing.T) {
	cases := []struct {
		name, source, target, want string
	}{
		{name: "source lacks it", source: `[{"name":"hosted","method":"oauth"}]`, want: "no longer declares keyed"},
		{name: "source has no auth.json", want: "has no auth.json"},
		{name: "source does not load", source: `[{"name":"keyed","method":"unknown"}]`, want: "could not be read"},
		{name: "target declares it", source: `[{"name":"keyed","method":"env","env":["ACME_KEY"]}]`, target: `[{"name":"keyed","method":"env","env":["OTHER_KEY"]}]`, want: "already declares keyed"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			e := newTestEnvironment(t)
			if test.source != "" {
				e.manifest(t, "acme", test.source)
			}
			path := auth.ManifestPath(e.DataDir, "globex")
			if test.target != "" {
				e.manifest(t, "globex", test.target)
			}
			before, _ := os.ReadFile(path)

			// Act
			err := e.CopyService("acme", "globex", "keyed")

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("CopyService = %v, want %q", err, test.want)
			}
			after, readErr := os.ReadFile(path)
			if string(after) != string(before) || (test.target == "" && !os.IsNotExist(readErr)) {
				t.Fatalf("target manifest = %s (%v), want it unchanged", after, readErr)
			}
			if _, err := os.Stat(filepath.Dir(path)); test.target == "" && !os.IsNotExist(err) {
				t.Fatalf("target folder stat = %v, want none made", err)
			}
		})
	}
}
