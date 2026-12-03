package fleetlink

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// SSH reaches one of the owner's machines with this PC's own OpenSSH
// client, as he does himself: with his own key or agent, and never a
// password, since no one is there to type it. Dir is the folder that holds
// ssh and scp, "" to find them on PATH. KnownHosts is the file in this
// board's home that pins each machine's host key: the first call to a
// machine pins the key it shows, and a later call to one that shows
// another is refused.
type SSH struct {
	Runner     execx.Runner
	Dir        string
	KnownHosts string
}

var (
	// ErrHostKeyChanged is a machine whose SSH host key is not the one
	// this board pinned, which stops every call until he accepts the new
	// key.
	ErrHostKeyChanged = errors.New("its SSH host key changed since this board pinned it")
	// ErrKeyRefused is a machine that does not let his SSH key in.
	ErrKeyRefused = errors.New("it does not let your SSH key in")
)

// RemoteError is a command that ran on the machine and failed there, with
// what it said.
type RemoteError struct {
	Machine string
	Code    int
	Said    string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("%s said: %s", e.Machine, lastLine(e.Said))
}

// Run runs command on the machine at a through its own shell and returns
// what it printed.
func (s SSH) Run(ctx context.Context, a Address, command string) (string, error) {
	result, err := s.Runner.Run(ctx, execx.Request{Name: s.program("ssh"), Args: append(s.options(), a.String(), command)})
	if err != nil {
		return "", fmt.Errorf("ssh to %s: %w", a.Name(), err)
	}
	if err := refused(a, result); err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		said := string(result.Stderr)
		if strings.TrimSpace(said) == "" {
			said = string(result.Stdout)
		}
		return string(result.Stdout), &RemoteError{Machine: a.Name(), Code: result.ExitCode, Said: said}
	}
	return string(result.Stdout), nil
}

// Copy copies the file at local to path on the machine at a, relative to
// the folder his user signs in to there.
func (s SSH) Copy(ctx context.Context, a Address, local, path string) error {
	result, err := s.Runner.Run(ctx, execx.Request{Name: s.program("scp"), Args: append(s.options(), local, a.String()+":"+path)})
	if err != nil {
		return fmt.Errorf("copy to %s: %w", a.Name(), err)
	}
	if err := refused(a, result); err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return &RemoteError{Machine: a.Name(), Code: result.ExitCode, Said: string(result.Stderr)}
	}
	return nil
}

// Forget takes back the host key pinned for the machine at a, once he
// accepts its new one, so the next call pins the key it shows then. Every
// other machine's stays pinned.
func (s SSH) Forget(a Address) error {
	data, err := os.ReadFile(s.KnownHosts)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var kept strings.Builder
	for _, line := range strings.SplitAfter(string(data), "\n") {
		names, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		if !slices.ContainsFunc(strings.Split(names, ","), func(name string) bool { return strings.EqualFold(name, a.Host) }) {
			kept.WriteString(line)
		}
	}
	return fsx.AtomicWriteFile(s.KnownHosts, []byte(kept.String()))
}

func (s SSH) program(name string) string {
	if s.Dir == "" {
		return name
	}
	return filepath.Join(s.Dir, name)
}

// options never let ssh ask for anything, and keep the host keys it pins
// in this board's own file, written plainly so Forget can find a
// machine's, and only the key it pinned first.
func (s SSH) options() []string {
	pinned := `"` + filepath.ToSlash(s.KnownHosts) + `"`
	return []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + pinned,
		"-o", "GlobalKnownHostsFile=" + pinned,
		"-o", "HashKnownHosts=no",
		"-o", "UpdateHostKeys=no",
		"--",
	}
}

// refused reads why ssh itself did not reach the machine at a, which it
// says by ending with 255.
func refused(a Address, result execx.Result) error {
	if result.ExitCode != 255 {
		return nil
	}
	said := string(result.Stderr)
	switch {
	case strings.Contains(said, "REMOTE HOST IDENTIFICATION HAS CHANGED") || strings.Contains(said, "Host key verification failed"):
		return fmt.Errorf("%s stops here: %w. If you changed that key yourself, add it again with --new-host-key", a.Name(), ErrHostKeyChanged)
	case strings.Contains(said, "Permission denied"):
		return fmt.Errorf("%s: %w. Add your public key to its authorized_keys, or on Windows, for an administrator, to C:\\ProgramData\\ssh\\administrators_authorized_keys, then try again", a.Name(), ErrKeyRefused)
	}
	return fmt.Errorf("%s did not answer over SSH: %s", a.Name(), lastLine(said))
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r", "")), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
