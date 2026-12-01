package connections

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// manifestEdits serializes every change to a project's manifest, so one never
// writes back a file another has changed since it read it.
var manifestEdits sync.Mutex

// AddCatalogService declares a service of the catalog in the project's
// manifest, with the environment variables and the page the catalog names for
// it, the whole of what Add does for a service Discover offers. A project with
// no manifest gets one that declares only it. It refuses a manifest that does
// not load and one that already declares the service, and a refusal writes
// nothing.
func (e Environment) AddCatalogService(project string, entry CatalogEntry) error {
	name := strings.TrimPrefix(entry.ID, "service:")
	raw, err := json.Marshal(auth.Service{Name: name, Method: auth.MethodEnv, Env: entry.Credentials, URL: entry.URL})
	if err != nil {
		return errors.New(entry.Name + " could not be prepared, so nothing was added.")
	}
	return e.appendService(project, name, raw)
}

// CopyService declares in the project's manifest a service of another
// project's, its entry word for word. A project with no manifest gets one that
// declares only it. It refuses a source that does not declare the service, a
// manifest that does not load and one that already declares it, and a refusal
// writes nothing.
func (e Environment) CopyService(from, project, name string) error {
	_, file, err := e.readManifestFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New(from + " has no auth.json, so it declares no " + name + " to copy. Refresh connections.")
	}
	if err != nil {
		return errors.New(from + "'s auth.json could not be read, so nothing was added.")
	}
	index := serviceIndex(file, name)
	if index < 0 {
		return errors.New(from + "'s auth.json no longer declares " + name + ". Refresh connections.")
	}
	return e.appendService(project, name, file.Services[index])
}

// appendService adds one service entry, as its own text, after the others of
// the project's manifest, which are written back as they were written.
func (e Environment) appendService(project, name string, raw json.RawMessage) error {
	manifestEdits.Lock()
	defer manifestEdits.Unlock()
	manifest, file, err := e.readManifestFile(project)
	switch {
	case errors.Is(err, os.ErrNotExist):
		file = manifestFile{Project: auth.ProjectName(project)}
	case err != nil:
		return errors.New(project + "'s auth.json could not be read, so nothing was added.")
	case slices.ContainsFunc(manifest.Services, func(service auth.Service) bool { return service.Name == name }):
		return errors.New(project + "'s auth.json already declares " + name + ". Refresh connections.")
	}
	file.Services = append(file.Services, raw)
	written, err := json.MarshalIndent(file, "", "  ")
	if err == nil {
		path := auth.ManifestPath(e.DataDir, project)
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			err = fsx.AtomicWriteFile(path, append(written, '\n'))
		}
	}
	if err != nil {
		return errors.New(project + "'s auth.json could not be written, so nothing was added.")
	}
	return nil
}

// readManifestFile loads the project's manifest and reads its file as it holds
// it. A manifest that is not there is os.ErrNotExist.
func (e Environment) readManifestFile(project string) (auth.Manifest, manifestFile, error) {
	manifest, err := auth.LoadManifest(e.DataDir, project)
	if err != nil {
		return auth.Manifest{}, manifestFile{}, err
	}
	data, err := fsx.ReadFile(manifest.Path)
	if err != nil {
		return auth.Manifest{}, manifestFile{}, err
	}
	var file manifestFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return auth.Manifest{}, manifestFile{}, err
	}
	return manifest, file, nil
}

// serviceIndex is where the file holds the service name, -1 when it does not.
func serviceIndex(file manifestFile, name string) int {
	return slices.IndexFunc(file.Services, func(raw json.RawMessage) bool {
		var service struct {
			Name string `json:"name"`
		}
		return json.Unmarshal(raw, &service) == nil && service.Name == name
	})
}
