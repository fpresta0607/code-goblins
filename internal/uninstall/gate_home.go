package uninstall

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
)

// gateHome is the gate's home, where no-mistakes keeps its database, the
// repositories it gates and its config: the folder the user's NM_HOME names,
// else no-mistakes' own default in the profile, and whether NM_HOME names
// it. The user's NM_HOME is the one that counts, since the uninstall's own
// environment may be older than a move of the gate's home.
func (m Machine) gateHome() (string, bool, error) {
	if m.Install.Env != nil {
		named, isSet, err := m.Install.Env.Get(gatehome.Variable)
		if err != nil {
			return "", false, err
		}
		if isSet && named != "" {
			return filepath.Clean(named), true, nil
		}
	}
	return filepath.Join(m.Profile, ".no-mistakes"), false, nil
}

// gateHomeOn are the places in the Dev Drive folder the gate's home reaches:
// the home itself when NM_HOME names it there, and where the home, its
// entries or theirs lead when they are junctions or links into folder, as a
// move by hand made them, whatever folder they lead to. It also returns the
// gate's home as no-mistakes knows it, which its daemon is stopped with.
func (m Machine) gateHomeOn(folder string) ([]string, string, error) {
	root, _, err := m.gateHome()
	if err != nil {
		return nil, "", err
	}
	var reached []string
	if within(root, folder) {
		reached = append(reached, root)
	}
	reach := func(path string) bool {
		target, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if within(target, folder) && !slices.ContainsFunc(reached, func(place string) bool { return within(target, place) }) {
			reached = append(reached, filepath.Clean(target))
		}
		return true
	}
	if reach(root) {
		return reached, root, nil
	}
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if reach(path) || !entry.IsDir() {
			continue
		}
		children, _ := os.ReadDir(path)
		for _, child := range children {
			reach(filepath.Join(path, child.Name()))
		}
	}
	return reached, root, nil
}

// removesNoMistakes reports whether the uninstall removes no-mistakes, and
// its home with it: the person chose to remove the tools, and the install
// fetched it. Otherwise no-mistakes stays, and its home stays with it.
func (m Machine) removesNoMistakes(choices Choices) (bool, error) {
	if !choices.RemoveTools {
		return false, nil
	}
	fetched, err := ReadFetched(m.Home.State)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(fetched.Tools, isNoMistakes), nil
}

func isNoMistakes(tool FetchedTool) bool {
	return tool.Name == "no-mistakes" && tool.Kind == "release"
}

// stopGate asks the daemon of program, no-mistakes, to stop, with the gate's
// home root named by NM_HOME, and with no update check: no-mistakes runs a
// stale one as a program of its own in the background, which would hold the
// program and write its home again once both had gone.
func (m Machine) stopGate(ctx context.Context, program, root string) {
	_, _ = m.Commands.Run(ctx, execx.Request{Name: program, Args: []string{"daemon", "stop"}, Env: append(os.Environ(), gatehome.Variable+"="+root, "NO_MISTAKES_NO_UPDATE_CHECK=1")})
}
