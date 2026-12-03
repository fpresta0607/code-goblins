package fleetlink

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/update"
)

// Build is this home's own build: the program, whose SHA-256 tells it
// from every other build, and what its goblins version prints, which Add
// says.
type Build struct {
	Path    string
	Version string
}

// Addition is how Add reaches a machine and what it puts there: the
// board's private origin on the tailnet, which the link it makes names,
// this home's build, his SSH, whether he accepted the machine's new host
// key, and where it says each step it takes.
type Addition struct {
	Origin       string
	Build        Build
	SSH          SSH
	IsNewHostKey bool
	Say          func(string)
}

// stagedBuild is where Add copies this home's build on a Windows machine,
// in the folder his user signs in to there, until its install has run.
const stagedBuild = "goblins-setup.exe"

// Add adds the machine at the address he typed to this board with no visit
// there: over his own SSH it puts this home's build on a Windows machine
// that runs another, through that build's own install, then pairs the
// machine with a link it makes and never shows, by running goblins join
// there. A Linux machine pairs only when it runs this home's build, since
// Code Goblins has no Linux installer to put there yet. It returns the
// machine's name, which the board lists.
func (b *Board) Add(ctx context.Context, text string, addition Addition) (string, error) {
	self, err := b.Self(ctx)
	if err != nil {
		return "", fmt.Errorf("this PC's Tailscale is not ready: %w", err)
	}
	address, err := ParseAddress(text, self)
	if err != nil {
		return "", err
	}
	digest, err := update.HashFile(addition.Build.Path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(addition.SSH.KnownHosts), 0o700); err != nil {
		return "", err
	}
	name := address.Name()
	if addition.IsNewHostKey {
		if err := addition.SSH.Forget(address); err != nil {
			return "", err
		}
		addition.Say(fmt.Sprintf("Took back the host key pinned for %s, so the board pins its new host key now.", name))
	}
	isWindows, err := addition.SSH.isWindows(ctx, address)
	if err != nil {
		return "", err
	}
	running, err := addition.running(ctx, address, isWindows)
	if err != nil {
		return "", err
	}
	if running != digest {
		if !isWindows {
			return "", fmt.Errorf("Install Code Goblins on %s first, as %s, the build this home runs: %s runs %s, and the board puts its build only on Windows until Code Goblins for Linux has its installer", name, addition.Build.Version, name, runningOrNone(running))
		}
		addition.Say(fmt.Sprintf("%s runs %s, so this home's build goes there first.", name, runningOrNone(running)))
		if err := addition.install(ctx, address, digest); err != nil {
			return "", err
		}
		addition.Say(fmt.Sprintf("Installed %s on %s.", addition.Build.Version, name))
	}
	link, err := b.NewLink(addition.Origin)
	if err != nil {
		return "", err
	}
	said, err := addition.SSH.Run(ctx, address, shell(isWindows, "goblins join "+link))
	if err != nil {
		return "", fmt.Errorf("%s did not pair: %w", name, err)
	}
	sayEach(addition.Say, name, said)
	// Its row reaches it again by the address it was added by.
	record, err := b.machine(name)
	if err != nil {
		return "", fmt.Errorf("%s ran goblins join, but the board has no record of it: %w", name, err)
	}
	record.Address = address.String()
	return name, b.save(record)
}

// sayEach says each line a machine printed, after its name.
func sayEach(say func(string), name, said string) {
	for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(said, "\r", "")), "\n") {
		say(name + ": " + line)
	}
}

// isWindows reads whether the machine at a runs Windows, whose shell
// answers ver, or Linux, whose answers uname. Any other is refused.
func (s SSH) isWindows(ctx context.Context, address Address) (bool, error) {
	said, err := s.Run(ctx, address, "cmd /c ver")
	var remote *RemoteError
	switch {
	case err == nil && strings.Contains(said, "Windows"):
		return true, nil
	case err != nil && !errors.As(err, &remote):
		return false, err
	}
	said, err = s.Run(ctx, address, "uname -s")
	switch {
	case err == nil && strings.TrimSpace(said) == "Linux":
		return false, nil
	case err != nil && !errors.As(err, &remote):
		return false, err
	}
	return false, fmt.Errorf("%s runs neither Windows nor Linux, where Code Goblins works", address.Name())
}

// running reads the SHA-256 of the Code Goblins the machine at a runs, as
// its goblins version --sha256 prints it, "" when its shell finds none. A
// build from before that flag prints its version instead, which is another
// build all the same.
func (a Addition) running(ctx context.Context, address Address, isWindows bool) (string, error) {
	said, err := a.SSH.Run(ctx, address, shell(isWindows, "goblins version --sha256"))
	var remote *RemoteError
	if errors.As(err, &remote) {
		return "", nil
	}
	return strings.TrimSpace(said), err
}

// install puts this home's build, whose SHA-256 is digest, on the Windows
// machine at a through that build's own install, then takes the copy away
// whether it installed or not, and checks the machine then runs it.
func (a Addition) install(ctx context.Context, address Address, digest string) error {
	name := address.Name()
	if err := a.SSH.Copy(ctx, address, a.Build.Path, stagedBuild); err != nil {
		return fmt.Errorf("this home's build did not reach %s: %w", name, err)
	}
	_, installErr := a.SSH.Run(ctx, address, shell(true, stagedBuild+" install"))
	if _, err := a.SSH.Run(ctx, address, shell(true, "del "+stagedBuild)); err != nil {
		a.Say(fmt.Sprintf("%s keeps the copy %s in your user's folder there: %v", name, stagedBuild, err))
	}
	if installErr != nil {
		return fmt.Errorf("Code Goblins did not install on %s: %w", name, installErr)
	}
	running, err := a.running(ctx, address, true)
	if err != nil {
		return err
	}
	if running != digest {
		return fmt.Errorf("after its install %s runs %s, not %s, the build this home runs", name, runningOrNone(running), a.Build.Version)
	}
	return nil
}

// shell runs command through the machine's own shell: cmd on Windows,
// whichever shell sshd starts there, and on Linux a login shell, whose
// PATH holds where Code Goblins is installed.
func shell(isWindows bool, command string) string {
	if isWindows {
		return "cmd /c " + command
	}
	return "sh -lc '" + command + "'"
}

// runningOrNone says what a machine runs by the SHA-256 it gave: no Code
// Goblins where its shell found none, and otherwise another build.
func runningOrNone(digest string) string {
	if digest == "" {
		return "no Code Goblins"
	}
	return "another build"
}
