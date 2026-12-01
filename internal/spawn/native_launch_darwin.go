package spawn

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/awake"
	"github.com/fpresta0607/code-goblins/internal/execx"
)

// UserEnvironment is the environment a new login of this user gets, as
// Windows gives a new process of the user one: what the login shell the
// user's account names sets up from what a macOS login starts it with
// (seedEnvironment), as a new Terminal window's shell does. Nothing this
// process inherited from whatever runs it reaches it.
func UserEnvironment() ([]string, error) {
	ctx, cancel := awake.WithTimeout(context.Background(), loginShellTimeout)
	defer cancel()
	uid := strconv.Itoa(os.Getuid())
	record, err := commandOutput(ctx, "dscacheutil", "-q", "user", "-a", "uid", uid)
	if err != nil {
		return nil, fmt.Errorf("spawn: read user %s's account: %w", uid, err)
	}
	user, err := parseUserRecord(record)
	if err != nil {
		return nil, err
	}
	temp, err := commandOutput(ctx, "getconf", "DARWIN_USER_TEMP_DIR")
	if err != nil {
		return nil, fmt.Errorf("spawn: read user %s's temporary folder: %w", uid, err)
	}
	return loginEnvironment(user, loginSources{TempDir: strings.TrimSpace(temp)}, loginShellTimeout)
}

// commandOutput is what the command name with args prints, when it exits 0.
func commandOutput(ctx context.Context, name string, args ...string) (string, error) {
	result, err := execx.OSRunner{}.Run(ctx, execx.Request{Name: name, Args: args})
	if err != nil {
		return "", fmt.Errorf("run %s: %w", name, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s exited %d: %s", name, result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return string(result.Stdout), nil
}

// loginSources names what a macOS login gives the login shell of a user
// beyond the account: the user's temporary folder, which launchd names in
// TMPDIR.
type loginSources struct {
	TempDir string
}

// systemPath is the PATH launchd starts a login with. The login shell's own
// files add the rest, as /etc/zprofile does with path_helper.
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// parseUserRecord reads the account of a user from its record as dscacheutil
// prints it, a name: value line each, from whichever directory holds it, not
// only the Mac's own. The first record is the one read.
func parseUserRecord(record string) (account, error) {
	var user account
	for _, line := range strings.Split(strings.TrimSpace(record), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch name {
		case "name":
			user.Name = value
		case "dir":
			user.Home = value
		case "shell":
			user.Shell = value
		}
	}
	if user.Name == "" || !filepath.IsAbs(user.Home) || !filepath.IsAbs(user.Shell) {
		return account{}, fmt.Errorf("spawn: the account record %q names no user with a home folder and a login shell", strings.TrimSpace(record))
	}
	return user, nil
}

// seedEnvironment is what a macOS login starts user's login shell with: HOME,
// USER, LOGNAME and SHELL from the account, launchd's PATH, and TMPDIR when
// sources name the user's temporary folder. A Mac reads no file for it, so
// nothing can fail and the timeout bounds nothing.
func seedEnvironment(user account, sources loginSources, _ time.Duration) ([]string, error) {
	env := []string{"HOME=" + user.Home, "LOGNAME=" + user.Name, "PATH=" + systemPath, "SHELL=" + user.Shell, "USER=" + user.Name}
	if sources.TempDir != "" {
		env = append(env, "TMPDIR="+sources.TempDir)
	}
	slices.Sort(env)
	return env, nil
}
