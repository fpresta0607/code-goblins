package gatetest

import (
	"bytes"
	gobuild "go/build"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// systems is how each system's build treats one package, its tests
// included: whether Linux and macOS build a file of it, whether Windows needs
// a run of its own because its build differs from Linux's, a file Linux
// builds asks runtime.GOOS which system it runs on, or the package holds a
// test Linux skips, and whether macOS's build differs from Linux's. isUnread
// says the rule could not read the package, so it is tested on every system
// whatever the change.
type systems struct {
	isLinux, isMacOS             bool
	isWindowsApart, isMacOSApart bool
	isUnread                     bool
}

// The systems the jobs build for, each with cgo as its job sets it: the
// Windows jobs taken with cgo off whatever their runner allows, so a file
// only a cgo build reads counts as one Windows leaves out.
var (
	windowsBuild = buildFor("windows", "amd64", false)
	linuxBuild   = buildFor("linux", "amd64", false)
	macOSBuild   = buildFor("darwin", "arm64", true)
)

// testName finds each test a Go file declares.
var testName = regexp.MustCompile(`(?m)^func (Test\w*)\(`)

func buildFor(system, arch string, isCgo bool) gobuild.Context {
	context := gobuild.Default
	context.GOOS, context.GOARCH, context.CgoEnabled = system, arch, isCgo
	return context
}

// readSystems reads the Go files of the package in dir, written ./dir from
// root, by their names and build lines, and those Linux builds for a
// runtime.GOOS and the names of tests in skips. A package or file it cannot
// read counts as built apart everywhere, since what the rule cannot be sure
// of widens the run.
func readSystems(root, dir string, skips []string) systems {
	apart := systems{isLinux: true, isMacOS: true, isWindowsApart: true, isMacOSApart: true, isUnread: true}
	folder := filepath.Join(root, filepath.FromSlash(dir))
	entries, err := os.ReadDir(folder)
	if err != nil {
		return apart
	}
	var found systems
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".go" {
			continue
		}
		built, err := builtBy(folder, name)
		if err != nil {
			return apart
		}
		isWindows, isLinux, isMacOS := built[0], built[1], built[2]
		found.isLinux = found.isLinux || isLinux
		found.isMacOS = found.isMacOS || isMacOS
		found.isWindowsApart = found.isWindowsApart || isWindows != isLinux
		found.isMacOSApart = found.isMacOSApart || isMacOS != isLinux
		if !isLinux {
			continue
		}
		source, err := fsx.ReadFile(filepath.Join(folder, name))
		if err != nil {
			return apart
		}
		found.isWindowsApart = found.isWindowsApart || bytes.Contains(source, []byte("runtime.GOOS")) ||
			slices.ContainsFunc(testName.FindAllSubmatch(source, -1), func(match [][]byte) bool { return slices.Contains(skips, string(match[1])) })
	}
	return found
}

// readChange reports whether a changed Go file, written from root, builds
// otherwise on Windows than on Linux or asks runtime.GOOS, and whether one
// builds otherwise on macOS than on Linux. A file it cannot read, a deleted
// one among them, counts as both, since what the rule cannot be sure of
// widens the run.
func readChange(root string, changed []string) (isWindowsApart, isMacOSApart bool) {
	for _, file := range changed {
		if path.Ext(file) != ".go" {
			continue
		}
		folder, name := filepath.Join(root, filepath.FromSlash(path.Dir(file))), path.Base(file)
		built, err := builtBy(folder, name)
		if err != nil {
			return true, true
		}
		source, err := fsx.ReadFile(filepath.Join(folder, name))
		if err != nil {
			return true, true
		}
		isWindowsApart = isWindowsApart || built[0] != built[1] || bytes.Contains(source, []byte("runtime.GOOS"))
		isMacOSApart = isMacOSApart || built[2] != built[1]
	}
	return isWindowsApart, isMacOSApart
}

// builtBy says whether the Windows, Linux and macOS builds, in that order,
// each read the Go file name in folder.
func builtBy(folder, name string) ([3]bool, error) {
	var built [3]bool
	for index, context := range []gobuild.Context{windowsBuild, linuxBuild, macOSBuild} {
		isBuilt, err := context.MatchFile(folder, name)
		if err != nil {
			return built, err
		}
		built[index] = isBuilt
	}
	return built, nil
}
