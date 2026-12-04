package fleetlink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// thisVersion is what this home's goblins version prints, as every source
// build prints it, and thisProgram is the program this home runs.
const (
	thisVersion = "goblins dev"
	thisProgram = "this home's goblins program"
)

// standIn is one of his machines as this PC's own OpenSSH client reaches
// it: ssh gets what that machine's shell would print, and scp keeps the
// file it copied. Its Code Goblins, once it has one, joins the board with
// the link it is given, from a home of its own.
type standIn struct {
	f *fleet
	// dir is the machine's own home for its link with a board.
	dir string
	// system is "windows" or "linux".
	system string
	// version is what its goblins version prints.
	version string
	// program is the program its Code Goblins runs, "" while it has none,
	// whose SHA-256 its goblins version --sha256 prints.
	program string
	// isOlder is a build from before goblins version took --sha256, which
	// prints its version for it.
	isOlder bool
	// refusal, when set, is how ssh and scp end on every call, as when
	// its host key changed or it does not let his key in.
	refusal *execx.Result
	// hostKey, when set, is the host key it shows, which ssh pins in the
	// board's known hosts the first time and refuses once another is
	// pinned there.
	hostKey string
	// leaveFails, when set, is what its goblins leave says as it fails.
	leaveFails string
	// restartFails, when set, is what its goblins restart says as it fails.
	restartFails string
	copied       map[string][]byte
	requests     []execx.Request
	commands     []string
}

func newStandIn(f *fleet, t *testing.T, system, version, program string) *standIn {
	return &standIn{f: f, dir: t.TempDir(), system: system, version: version, program: program, copied: map[string][]byte{}}
}

func (s *standIn) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	s.requests = append(s.requests, req)
	if s.refusal != nil {
		return *s.refusal, nil
	}
	if s.hostKey != "" {
		if refusal := s.checkHostKey(req); refusal != nil {
			return *refusal, nil
		}
	}
	last := req.Args[len(req.Args)-1]
	if strings.TrimSuffix(filepath.Base(req.Name), ".exe") == "scp" {
		_, path, _ := strings.Cut(last, ":")
		data, err := os.ReadFile(req.Args[len(req.Args)-2])
		if err != nil {
			return execx.Result{}, err
		}
		s.copied[path] = data
		return execx.Result{}, nil
	}
	s.commands = append(s.commands, last)
	return s.answer(ctx, last), nil
}

// checkHostKey pins the key the machine shows, as ssh does with
// StrictHostKeyChecking=accept-new in the known hosts file it is given,
// and refuses a call once another key is pinned for it.
func (s *standIn) checkHostKey(req execx.Request) *execx.Result {
	var knownHosts string
	for _, arg := range req.Args {
		if file, ok := strings.CutPrefix(arg, "UserKnownHostsFile="); ok {
			knownHosts = strings.Trim(file, `"`)
		}
	}
	pins, _ := os.ReadFile(knownHosts)
	for _, line := range strings.Split(string(pins), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == deskHost {
			if fields[2] == s.hostKey {
				return nil
			}
			return &execx.Result{ExitCode: 255, Stderr: []byte("@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\nHost key verification failed.\r\n")}
		}
	}
	pins = append(pins, []byte(deskHost+" ssh-ed25519 "+s.hostKey+"\n")...)
	if err := os.WriteFile(knownHosts, pins, 0o600); err != nil {
		return &execx.Result{ExitCode: 255, Stderr: []byte(err.Error())}
	}
	return nil
}

func (s *standIn) answer(ctx context.Context, command string) execx.Result {
	missing := execx.Result{ExitCode: 127, Stderr: []byte("sh: 1: " + strings.Fields(command)[0] + ": not found\n")}
	shell := "sh -lc '"
	if s.system == "windows" {
		missing = execx.Result{ExitCode: 9009, Stderr: []byte("'" + strings.Fields(command)[0] + "' is not recognized as an internal or external command,\r\noperable program or batch file.\r\n")}
		shell = "cmd /c "
	}
	switch {
	case command == "cmd /c ver" && s.system == "windows":
		return execx.Result{Stdout: []byte("\r\nMicrosoft Windows [Version 10.0.26100.4652]\r\n")}
	case command == "uname -s" && s.system == "linux":
		return execx.Result{Stdout: []byte("Linux\n")}
	case !strings.HasPrefix(command, shell):
		return missing
	}
	words := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(command, shell), "'"))
	switch {
	case slices.Equal(words, []string{"goblins", "version", "--sha256"}) && s.program != "" && !s.isOlder:
		sum := sha256.Sum256([]byte(s.program))
		return execx.Result{Stdout: []byte(hex.EncodeToString(sum[:]) + "\n")}
	case len(words) >= 2 && words[0] == "goblins" && words[1] == "version" && s.program != "":
		return execx.Result{Stdout: []byte(s.version + "\n")}
	case slices.Equal(words, []string{"goblins-setup.exe", "install"}) && s.copied["goblins-setup.exe"] != nil:
		s.version, s.program, s.isOlder = thisVersion, string(s.copied["goblins-setup.exe"]), false
		return execx.Result{Stdout: []byte("goblins install: Code Goblins is installed\r\n")}
	case slices.Equal(words, []string{"del", "goblins-setup.exe"}):
		delete(s.copied, "goblins-setup.exe")
		return execx.Result{}
	case len(words) == 3 && words[0] == "goblins" && words[1] == "join" && s.program != "":
		paired, err := Join(ctx, s.dir, words[2], machine(deskHost), s.f.caller)
		if err != nil {
			return execx.Result{ExitCode: 1, Stderr: []byte(err.Error() + "\n")}
		}
		return execx.Result{Stdout: []byte("This machine, " + paired.Machine + ", now works for the board on " + paired.Name + ".\n")}
	case slices.Equal(words, []string{"goblins", "leave"}) && s.program != "":
		if s.leaveFails != "" {
			return execx.Result{ExitCode: 1, Stderr: []byte(s.leaveFails)}
		}
		left, err := LeaveBoard(s.dir)
		if err != nil {
			return execx.Result{ExitCode: 1, Stderr: []byte(err.Error() + "\n")}
		}
		return execx.Result{Stdout: []byte("Start at login is off.\nThis machine no longer works for the board on " + left + ".\nSaved each goblin's place and stopped Code Goblins.\n")}
	case slices.Equal(words, []string{"goblins", "restart"}) && s.program != "":
		if s.restartFails != "" {
			return execx.Result{ExitCode: 1, Stderr: []byte(s.restartFails)}
		}
		return execx.Result{Stdout: []byte("Saved each goblin's place and stopped Code Goblins.\nCode Goblins started again.\n")}
	}
	return missing
}

// addDesk adds his desk to the board by its address, as goblins link add
// does, with this home's build in a file of its own.
func addDesk(t *testing.T, f *fleet, desk *standIn) (string, []string, error) {
	t.Helper()
	return addDeskAccepting(t, f, desk, false)
}

// addDeskAccepting adds his desk as addDesk does, having him accept the
// desk's new host key when isNewHostKey.
func addDeskAccepting(t *testing.T, f *fleet, desk *standIn, isNewHostKey bool) (string, []string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "goblins.exe")
	if err := os.WriteFile(path, []byte(thisProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	var said []string
	machine, err := f.board.Add(context.Background(), "you@desk", Addition{
		Origin:       boardOrigin,
		Build:        Build{Path: path, Version: thisVersion},
		SSH:          SSH{Runner: desk, Dir: "ssh-dir", KnownHosts: filepath.Join(f.board.Dir, "known_hosts")},
		IsNewHostKey: isNewHostKey,
		Say:          func(line string) { said = append(said, line) },
	})
	return machine, said, err
}

// The owner's word on 2026-12-03 (#3314): adding a machine takes its
// address and nothing more, with no visit there. A Windows PC with no Code
// Goblins gets this home's build over his own SSH, then pairs with a link
// the board makes and never shows him.
func TestAddingAWindowsMachinePutsThisBuildThereAndPairsItWithNoLinkToCarry(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", "", "")

	// Act
	name, said, err := addDesk(t, f, desk)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if name != "desk" {
		t.Errorf("Add named %q, want desk", name)
	}
	if desk.program != thisProgram {
		t.Errorf("the desk runs %q, want this home's build", desk.program)
	}
	if len(desk.copied) != 0 {
		t.Errorf("the desk keeps %v, want the copied build removed once installed", desk.copied)
	}
	if !slices.Contains(said, "desk runs no Code Goblins, so this home's build goes there first.") {
		t.Errorf("Add said %q, want it to say the desk runs no Code Goblins", said)
	}
	if listed := f.machines(t); !slices.Equal(listed, []MachineState{{Name: "desk", State: "out_of_reach", Address: "you@" + deskHost}}) {
		t.Errorf("the board lists %+v, want the desk paired at the address it was added by", listed)
	}
	if _, err := os.Stat(filepath.Join(desk.dir, boardFile)); err != nil {
		t.Errorf("the desk keeps no board it works for: %v", err)
	}
	for _, line := range said {
		if strings.Contains(line, "join#") {
			t.Errorf("Add said %q, want the link kept from him", line)
		}
	}
}

// A machine that runs this home's build already is paired as it is, and
// one that runs another build gets this home's first. A build is its
// program's own bytes, since every source build prints one version, and a
// build from before goblins version took --sha256 is another.
func TestAddingAMachinePutsThisBuildThereOnlyWhenItRunsAnother(t *testing.T) {
	tests := []struct {
		name       string
		version    string
		program    string
		isOlder    bool
		wantCopied bool
	}{
		{"this build", thisVersion, thisProgram, false, false},
		{"another build", "goblins v1.4.0", "an older goblins program", false, true},
		{"another build that prints this version", thisVersion, "an older goblins program", false, true},
		{"a build from before goblins version took --sha256", thisVersion, "an older goblins program", true, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := newStandIn(f, t, "windows", test.version, test.program)
			desk.isOlder = test.isOlder

			// Act
			_, said, err := addDesk(t, f, desk)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			isCopied := slices.ContainsFunc(desk.requests, func(req execx.Request) bool { return filepath.Base(req.Name) == "scp" })
			if isCopied != test.wantCopied {
				t.Errorf("copied the build: %v, want %v", isCopied, test.wantCopied)
			}
			if isSaid := slices.Contains(said, "desk runs another build, so this home's build goes there first."); isSaid != test.wantCopied {
				t.Errorf("Add said %q, want it to say the desk runs another build: %v", said, test.wantCopied)
			}
			if desk.program != thisProgram {
				t.Errorf("the desk runs %q, want this home's build", desk.program)
			}
			if listed := f.machines(t); len(listed) != 1 {
				t.Errorf("the board lists %+v, want the desk paired", listed)
			}
		})
	}
}

// A Linux machine that runs this home's build pairs through its login
// shell. One without it is left as it is, since Code Goblins has no Linux
// installer to put there yet.
func TestAddingALinuxMachinePairsOnlyOneThatRunsThisBuild(t *testing.T) {
	tests := []struct {
		name      string
		version   string
		program   string
		isOlder   bool
		wantError string
	}{
		{"this build", thisVersion, thisProgram, false, ""},
		{"no Code Goblins", "", "", false, "Install Code Goblins on desk first, as goblins dev, the build this home runs: desk runs no Code Goblins"},
		{"another build that prints this version", thisVersion, "an older goblins program", false, "Install Code Goblins on desk first, as goblins dev, the build this home runs: desk runs another build"},
		{"a build from before goblins version took --sha256", thisVersion, "an older goblins program", true, "Install Code Goblins on desk first, as goblins dev, the build this home runs: desk runs another build"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := newStandIn(f, t, "linux", test.version, test.program)
			desk.isOlder = test.isOlder

			// Act
			_, _, err := addDesk(t, f, desk)

			// Assert
			listed := f.machines(t)
			if test.wantError == "" {
				if err != nil || len(listed) != 1 {
					t.Fatalf("Add: %v, listed %+v, want the desk paired", err, listed)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("Add: %v, want it to say %q", err, test.wantError)
			}
			if len(listed) != 0 || len(desk.copied) != 0 || desk.program != test.program {
				t.Errorf("listed %+v, copied %v, program %q, want the desk left as it was", listed, desk.copied, desk.program)
			}
		})
	}
}

// What his SSH says when it does not reach a machine stops the adding and
// pairs nothing: a host key that changed since the board pinned it, a key
// of his the machine does not let in, or a machine that does not answer.
func TestAddingStopsAtWhatHisSSHRefuses(t *testing.T) {
	tests := []struct {
		name    string
		stderr  string
		wantErr error
		wantSay string
	}{
		{"host key changed", "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\n@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\nHost key verification failed.\r\n", ErrHostKeyChanged, "--new-host-key"},
		{"his key not let in", "you@desk.tail.example.ts.net: Permission denied (publickey,keyboard-interactive).\r\n", ErrKeyRefused, "authorized_keys"},
		{"no answer", "ssh: connect to host desk.tail.example.ts.net port 22: Connection timed out\r\n", nil, "Connection timed out"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := newStandIn(f, t, "windows", "", "")
			desk.refusal = &execx.Result{ExitCode: 255, Stderr: []byte(test.stderr)}

			// Act
			_, _, err := addDesk(t, f, desk)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.wantSay) {
				t.Fatalf("Add: %v, want it to say %q", err, test.wantSay)
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Errorf("Add: %v, want %v", err, test.wantErr)
			}
			if len(desk.requests) != 1 {
				t.Errorf("made %d calls, want it to stop at the first", len(desk.requests))
			}
			if listed := f.machines(t); len(listed) != 0 {
				t.Errorf("the board lists %+v, want nothing paired", listed)
			}
		})
	}
}

// The board pins the desk's host key the first time it adds it. Once the
// desk shows another key, adding it again stops before any command runs
// there, until he accepts the new key with --new-host-key, which pins it.
func TestAChangedHostKeyStopsAddingUntilHeAcceptsTheNewOne(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", thisVersion, thisProgram)
	desk.hostKey = "AAAAfirst"
	if _, _, err := addDesk(t, f, desk); err != nil {
		t.Fatal(err)
	}
	desk.hostKey = "AAAAsecond"
	desk.commands = nil

	// Act
	_, _, changedErr := addDesk(t, f, desk)
	ranWhileChanged := len(desk.commands)
	_, said, acceptedErr := addDeskAccepting(t, f, desk, true)

	// Assert
	if !errors.Is(changedErr, ErrHostKeyChanged) {
		t.Errorf("adding again once the key changed: %v, want %v", changedErr, ErrHostKeyChanged)
	}
	if ranWhileChanged != 0 {
		t.Errorf("ran %d commands on a desk whose host key changed, want none", ranWhileChanged)
	}
	if acceptedErr != nil {
		t.Fatalf("adding with --new-host-key: %v", acceptedErr)
	}
	pins, err := os.ReadFile(filepath.Join(f.board.Dir, "known_hosts"))
	if err != nil {
		t.Fatal(err)
	}
	if string(pins) != deskHost+" ssh-ed25519 AAAAsecond\n" {
		t.Errorf("known hosts = %q, want only the desk's new key pinned", pins)
	}
	if !slices.ContainsFunc(said, func(line string) bool { return strings.Contains(line, "new host key") }) {
		t.Errorf("said %q, want it to say it took the new host key", said)
	}
}

// An install that fails there pairs nothing, says why in its own last
// words, and still takes the copied build away.
func TestAFailedInstallPairsNothingAndTakesTheCopyAway(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", "", "")
	broken := &installFails{standIn: desk, stderr: "goblins install: the gate's install.ps1 failed: no network\r\n"}

	// Act
	path := filepath.Join(t.TempDir(), "goblins.exe")
	if err := os.WriteFile(path, []byte(thisProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.board.Add(context.Background(), "you@desk", Addition{Origin: boardOrigin, Build: Build{Path: path, Version: thisVersion}, SSH: SSH{Runner: broken, KnownHosts: filepath.Join(f.board.Dir, "known_hosts")}, Say: func(string) {}})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "no network") {
		t.Fatalf("Add: %v, want the install's own words", err)
	}
	if len(desk.copied) != 0 {
		t.Errorf("the desk keeps %v, want the copied build removed", desk.copied)
	}
	if listed := f.machines(t); len(listed) != 0 {
		t.Errorf("the board lists %+v, want nothing paired", listed)
	}
}

type installFails struct {
	*standIn
	stderr string
}

func (s *installFails) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if req.Args[len(req.Args)-1] == "cmd /c goblins-setup.exe install" {
		s.requests = append(s.requests, req)
		return execx.Result{ExitCode: 1, Stderr: []byte(s.stderr)}, nil
	}
	return s.standIn.Run(ctx, req)
}

// The address he types names one of his own machines online on his
// tailnet, untagged, by its name there or its full name, with the user to
// sign in as if he gives one. Anything else is refused before any SSH.
func TestAnAddressNamesOneOfHisOwnMachinesOnHisTailnet(t *testing.T) {
	tests := []struct {
		text    string
		want    Address
		wantErr string
	}{
		{text: "you@desk", want: Address{User: "you", Host: deskHost}},
		{text: " you@DESK ", want: Address{User: "you", Host: deskHost}},
		{text: "you@desk.tail.example.ts.net", want: Address{User: "you", Host: deskHost}},
		{text: "desk", want: Address{Host: deskHost}},
		{text: "first.last@laptop", want: Address{User: "first.last", Host: laptopHost}},
		{text: "you@server.example.com", wantErr: "not one of your own machines"},
		{text: "you@printer", wantErr: "not one of your own machines"},
		{text: "you@home", wantErr: "not one of your own machines"},
		{text: "", wantErr: "Type the address"},
		{text: "you@", wantErr: "Type the address"},
		{text: "@desk", wantErr: "not a user name"},
		{text: "-oProxyCommand=calc@desk", wantErr: "not a user name"},
		{text: "you me@desk", wantErr: "not a user name"},
		{text: "you@desk:22", wantErr: "not one of your own machines"},
	}
	for _, test := range tests {
		t.Run(test.text, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			self, err := f.board.Self(context.Background())
			if err != nil {
				t.Fatal(err)
			}

			// Act
			got, err := ParseAddress(test.text, self)

			// Assert
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Errorf("ParseAddress(%q) = %+v, %v, want it refused saying %q", test.text, got, err, test.wantErr)
				}
				return
			}
			if err != nil || got != test.want {
				t.Errorf("ParseAddress(%q) = %+v, %v, want %+v", test.text, got, err, test.want)
			}
		})
	}
}

// Each call reaches the machine with this PC's own OpenSSH client and his
// own key, never asks for a password, and pins the machine's host key in
// this board's home the first time, refusing one that changed after.
func TestSSHUsesHisOwnKeyAndPinsTheHostKeyInThisHome(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "linux", "", "")
	knownHosts := filepath.Join(f.board.Dir, "known hosts")
	ssh := SSH{Runner: desk, Dir: "ssh-dir", KnownHosts: knownHosts}
	address := Address{User: "you", Host: deskHost}

	// Act
	said, runErr := ssh.Run(context.Background(), address, "uname -s")
	copyErr := ssh.Copy(context.Background(), address, filepath.Join(f.board.Dir, "missing"), "goblins-setup.exe")

	// Assert
	if runErr != nil || said != "Linux\n" {
		t.Fatalf("Run = %q, %v, want what the machine printed", said, runErr)
	}
	if copyErr == nil {
		t.Errorf("Copy of a missing file: nil, want an error")
	}
	pinned := `"` + filepath.ToSlash(knownHosts) + `"`
	options := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + pinned, "-o", "GlobalKnownHostsFile=" + pinned, "-o", "HashKnownHosts=no", "-o", "UpdateHostKeys=no", "--"}
	want := []execx.Request{
		{Name: filepath.Join("ssh-dir", "ssh"), Args: append(slices.Clone(options), "you@"+deskHost, "uname -s")},
		{Name: filepath.Join("ssh-dir", "scp"), Args: append(slices.Clone(options), filepath.Join(f.board.Dir, "missing"), "you@"+deskHost+":goblins-setup.exe")},
	}
	if len(desk.requests) != len(want) {
		t.Fatalf("requests = %+v, want %+v", desk.requests, want)
	}
	for i := range want {
		if desk.requests[i].Name != want[i].Name || !slices.Equal(desk.requests[i].Args, want[i].Args) {
			t.Errorf("request %d = %s %q, want %s %q", i, desk.requests[i].Name, desk.requests[i].Args, want[i].Name, want[i].Args)
		}
	}
}

// He accepts a machine's new host key with --new-host-key, which forgets
// only that machine's pinned key, so the next call pins the new one.
func TestForgettingAHostKeyLeavesEveryOtherMachinesPinned(t *testing.T) {
	// Arrange
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	pins := "desk.tail.example.ts.net ssh-ed25519 AAAAold\nlaptop.tail.example.ts.net ssh-ed25519 AAAAlaptop\nDESK.tail.example.ts.net,100.64.0.2 ecdsa-sha2-nistp256 AAAAold2\n"
	if err := os.WriteFile(knownHosts, []byte(pins), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	err := SSH{KnownHosts: knownHosts}.Forget(Address{Host: deskHost})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(knownHosts)
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != "laptop.tail.example.ts.net ssh-ed25519 AAAAlaptop\n" {
		t.Errorf("kept %q, want only the laptop's key", kept)
	}
}
