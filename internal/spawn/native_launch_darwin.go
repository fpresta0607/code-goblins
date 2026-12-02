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
// user's account names sets up from what a new Terminal window starts it with
// (seedEnvironment): the account, launchd's PATH and the user's temporary
// folder, the user's locale and launchd's ssh-agent socket. Nothing this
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
	sources, err := readLoginSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("spawn: read user %s's login: %w", uid, err)
	}
	return loginEnvironment(user, sources, loginShellTimeout)
}

// readLoginSources reads what a new Terminal window gives the login shell of
// this user beyond the account: the temporary folder from getconf, the
// user's locale preference from defaults, and the ssh-agent socket launchd
// names from launchctl. A locale or socket the user does not have is left
// empty.
func readLoginSources(ctx context.Context) (loginSources, error) {
	temp, err := commandOutput(ctx, "getconf", "DARWIN_USER_TEMP_DIR")
	if err != nil {
		return loginSources{}, err
	}
	locale, err := settingOutput(ctx, "defaults", "read", "-g", "AppleLocale")
	if err != nil {
		return loginSources{}, err
	}
	agentSocket, err := settingOutput(ctx, "launchctl", "getenv", "SSH_AUTH_SOCK")
	if err != nil {
		return loginSources{}, err
	}
	return loginSources{TempDir: strings.TrimSpace(temp), Locale: locale, AgentSocket: agentSocket}, nil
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

// settingOutput is what the command name with args prints, trimmed, or
// nothing when it exits non-zero, as defaults does for a preference the user
// never set.
func settingOutput(ctx context.Context, name string, args ...string) (string, error) {
	result, err := execx.OSRunner{}.Run(ctx, execx.Request{Name: name, Args: args})
	if err != nil {
		return "", fmt.Errorf("run %s: %w", name, err)
	}
	if result.ExitCode != 0 {
		return "", nil
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

// loginSources names what a new Terminal window gives the login shell of a
// user beyond the account: the user's temporary folder, which launchd names
// in TMPDIR, the user's locale preference (AppleLocale), from which Terminal
// sets LANG, and the socket of launchd's ssh-agent, which launchd names in
// SSH_AUTH_SOCK.
type loginSources struct {
	TempDir, Locale, AgentSocket string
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

// seedEnvironment is what a new Terminal window starts user's login shell
// with: HOME, USER, LOGNAME and SHELL from the account, launchd's PATH, and,
// when sources name them, TMPDIR, LANG as Terminal sets it, the locale's
// language and region in UTF-8 (en_GB@currency=EUR gives en_GB.UTF-8), and
// SSH_AUTH_SOCK. A Mac reads no file for it, so nothing can fail and the
// timeout bounds nothing.
func seedEnvironment(user account, sources loginSources, _ time.Duration) ([]string, error) {
	env := []string{"HOME=" + user.Home, "LOGNAME=" + user.Name, "PATH=" + systemPath, "SHELL=" + user.Shell, "USER=" + user.Name}
	if sources.TempDir != "" {
		env = append(env, "TMPDIR="+sources.TempDir)
	}
	if locale, _, _ := strings.Cut(sources.Locale, "@"); locale != "" {
		env = append(env, "LANG="+locale+".UTF-8")
	}
	if sources.AgentSocket != "" {
		env = append(env, "SSH_AUTH_SOCK="+sources.AgentSocket)
	}
	slices.Sort(env)
	return env, nil
}
