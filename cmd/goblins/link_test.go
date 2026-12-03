package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// Which machines work for his board, and on which, is the Overlord's
// choice, so a goblin's and a gate agent's terminal can neither print a
// link, cut a machine off, set where a project runs, take back a placed
// task, nor join a board, and none of them touches the home.
func TestPairingIsRefusedInAGoblinsOrAGateAgentsTerminal(t *testing.T) {
	for _, variable := range [][2]string{{harness.RoleVariable, harness.RoleGoblin}, {gateAgentVariable, "1"}} {
		t.Run(variable[0], func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			t.Setenv(variable[0], variable[1])
			h := testHome(t)
			deps := testCommandRuntimeForHome(h)

			for _, args := range [][]string{{"link"}, {"link", "add", "you@desk"}, {"link", "remove", "desk"}, {"link", "runs-on", "demo", "desk"}, {"link", "cancel", "task"}, {"join", "https://home.tail.example.ts.net:4311/link/join#token.print"}} {
				var stdout, stderr bytes.Buffer

				// Act
				exit := runWithRuntime(args, &stdout, &stderr, deps)

				// Assert
				if exit != 2 || !strings.Contains(stderr.String(), "never a goblin or a gate agent") {
					t.Errorf("%q: exit %d, stderr %q; want it refused", args, exit, stderr.String())
				}
			}
			if _, err := os.Stat(h.State); !os.IsNotExist(err) {
				t.Errorf("a refused pairing touched the home's state: %v", err)
			}
		})
	}
}

// Another machine reaches the board through remote access, so goblins link
// prints no link while it is off, and goblins join pairs nothing while this
// machine's Tailscale is not ready.
func TestPairingNeedsTheTailnet(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a link while remote access is off":  {[]string{"link"}, "Turn remote access on first"},
		"adding while remote access is off":  {[]string{"link", "add", "you@desk"}, "Turn remote access on first"},
		"a join without Tailscale":           {[]string{"join", "https://home.tail.example.ts.net:4311/link/join#token.print"}, "Tailscale is not ready"},
		"cutting off a machine never paired": {[]string{"link", "remove", "desk"}, `no machine named "desk"`},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			t.Setenv(harness.RoleVariable, "")
			t.Setenv(gateAgentVariable, "")
			t.Setenv("PATH", t.TempDir())
			t.Setenv("ProgramFiles", t.TempDir())
			deps := testCommandRuntimeForHome(testHome(t))
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(c.args, &stdout, &stderr, deps)

			// Assert
			if exit != 1 || !strings.Contains(stderr.String(), c.want) || strings.Contains(stdout.String(), "goblins join") {
				t.Errorf("exit %d, stdout %q, stderr %q; want it refused with %q", exit, stdout.String(), stderr.String(), c.want)
			}
		})
	}
}

// linkTailscale stands in for the Tailscale CLI on one of the owner's
// machines: signed in to his account on his tailnet with his other machine
// online, and serving remote access's route to the board at target.
type linkTailscale struct {
	host, peer, target string
}

func (l linkTailscale) Run(_ context.Context, r execx.Request) (execx.Result, error) {
	switch strings.Join(r.Args, " ") {
	case "status --json":
		return execx.Result{Stdout: []byte(`{"BackendState":"Running","Self":{"DNSName":"` + l.host + `.","UserID":7},"Peer":{"other":{"DNSName":"` + l.peer + `.","UserID":7,"Online":true}},"User":{"7":{"LoginName":"owner@example.com"}}}`)}, nil
	case "serve status --json":
		return execx.Result{Stdout: []byte(`{"TCP":{"4311":{"HTTPS":true}},"Web":{"` + l.host + `:4311":{"Handlers":{"/":{"Proxy":"` + l.target + `"}}}}}`)}, nil
	}
	return execx.Result{ExitCode: 1}, nil
}

// goblins link prints no link while the board on this PC is stopped, even
// with remote access ready: the other machine pairs with the board itself.
func TestGoblinsLinkPrintsNoLinkWhileTheBoardIsStopped(t *testing.T) {
	// Arrange
	asTheCEO(t)
	t.Setenv(boardAddressVariable, "127.0.0.1:4310")
	h := testHome(t)
	writeTestFile(t, filepath.Join(h.State, "remote-access.json"), `{"enabled":true,"origin":"https://home.tail.example.ts.net:4311","login":"owner@example.com","target":"http://127.0.0.1:4310"}`)
	deps := testCommandRuntimeForHome(h)
	deps.tailscale = linkTailscale{host: "home.tail.example.ts.net", peer: "desk.tail.example.ts.net", target: "http://127.0.0.1:4310"}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link"}, &stdout, &stderr, deps)

	// Assert
	if exit != 1 || !strings.Contains(stderr.String(), "Start Code Goblins on this PC first") || strings.Contains(stdout.String(), "goblins join") {
		t.Errorf("exit %d, stdout %q, stderr %q; want no link while the board is stopped", exit, stdout.String(), stderr.String())
	}
}

// goblins link prints a link at the board's saved private origin, goblins
// join pairs the other machine with it, and the serves wire the rest
// (#3031): the board's serve hands the machine's calls to its link and
// lists it, and the machine's serve beats to the board, so the board lists
// it connected, with its free memory where the system reads it.
func TestTheBoardListsAMachineJoinedWithItsLinkAsConnected(t *testing.T) {
	// Arrange
	asTheCEO(t)
	const (
		boardHost = "home.tail.example.ts.net"
		deskHost  = "desk.tail.example.ts.net"
		origin    = "https://" + boardHost + ":4311"
	)
	board, desk := testHome(t), testHome(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	address := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(address.Close)
	writeTestFile(t, filepath.Join(board.State, "remote-access.json"), `{"enabled":true,"origin":"`+origin+`","login":"owner@example.com","target":"`+address.URL+`"}`)
	if err := writeBoardRecord(board.State, boardRecord{PID: os.Getpid(), URL: address.URL}); err != nil {
		t.Fatal(err)
	}
	boardTailscale := linkTailscale{host: boardHost, peer: deskHost, target: address.URL}
	boardRemote := boardRemoteAccess(board, address.URL)
	boardRemote.Commands = boardTailscale
	placesNothing := func(context.Context, []string) (string, error) { return "", errors.New("this test places no task") }
	boardLink, boardWorker := homeLink(board, boardRemote.Self, placesNothing, nil)
	boardHTTP := supervisor.NewHTTP(&supervisor.Service{Options: supervisor.Options{Link: boardLink}}, strings.TrimPrefix(address.URL, "http://"), nil)
	boardGate := remoteaccess.NewGate(ctx, boardRemote, boardHTTP)
	serveLink(ctx, boardHTTP.Service, boardWorker, boardGate, func(string) {})
	tailnet := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Tailscale-User-Login", "owner@example.com")
		boardGate.ServeHTTP(w, r)
	}))
	t.Cleanup(tailnet.Close)
	transport := tailnet.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, tailnet.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	caller := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	deskTailscale := linkTailscale{host: deskHost, peer: boardHost}
	deskRemote := boardRemoteAccess(desk, "http://127.0.0.1:4310")
	deskRemote.Commands = deskTailscale
	deskLink, deskWorker := homeLink(desk, deskRemote.Self, placesNothing, caller)
	deskHTTP := supervisor.NewHTTP(&supervisor.Service{Options: supervisor.Options{Link: deskLink}}, "127.0.0.1:4310", nil)
	var deskSaid atomic.Value
	deps := testCommandRuntimeForHome(board)
	deps.tailscale = boardTailscale
	deskDeps := testCommandRuntimeForHome(desk)
	deskDeps.tailscale, deskDeps.linkCaller = deskTailscale, caller
	var stdout, stderr, joined, joinStderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link"}, &stdout, &stderr, deps)
	_, printed, _ := strings.Cut(stdout.String(), "goblins join ")
	link, _, _ := strings.Cut(printed, "\n")
	joinExit := runWithRuntime([]string{"join", link}, &joined, &joinStderr, deskDeps)
	serveLink(ctx, deskHTTP.Service, deskWorker, remoteaccess.NewGate(ctx, deskRemote, deskHTTP), func(line string) { deskSaid.Store(line) })
	var listed struct {
		Machines []struct {
			Name       string `json:"name"`
			State      string `json:"state"`
			FreeMemory uint64 `json:"free_memory"`
		} `json:"machines"`
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		w := httptest.NewRecorder()
		boardGate.ServeHTTP(w, httptest.NewRequest("GET", address.URL+"/api/link/machines", nil))
		listed.Machines = nil
		if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
			t.Fatalf("GET /api/link/machines = %d %s: %v", w.Code, w.Body, err)
		}
		if len(listed.Machines) == 1 && listed.Machines[0].State == "connected" {
			break
		}
	}

	// Assert
	if exit != 0 || !strings.HasPrefix(link, origin+"/") {
		t.Fatalf("goblins link: exit %d, stdout %q, stderr %q; want a link at %s", exit, stdout.String(), stderr.String(), origin)
	}
	if joinExit != 0 || !strings.Contains(joined.String(), "This machine, desk, now works for the board on home.") || !strings.Contains(joined.String(), "Start Code Goblins here") {
		t.Fatalf("goblins join: exit %d, stdout %q, stderr %q; want the desk working for home and told to start Code Goblins", joinExit, joined.String(), joinStderr.String())
	}
	if len(listed.Machines) != 1 || listed.Machines[0].Name != "desk" || listed.Machines[0].State != "connected" {
		t.Fatalf("the board lists %+v, want the desk connected; the desk said %v", listed.Machines, deskSaid.Load())
	}
	if goruntime.GOOS == "windows" && listed.Machines[0].FreeMemory == 0 {
		t.Errorf("the board lists the desk with no free memory, want what Windows reads on it")
	}
}

// deskOverSSH stands in for his own OpenSSH client reaching his Windows
// desk, which runs build: it answers as the desk's shell would, and runs
// the desk's own goblins join, in the desk's home, with the link it gets.
type deskOverSSH struct {
	build    string
	deps     commandRuntime
	requests []execx.Request
}

func (d *deskOverSSH) Run(_ context.Context, r execx.Request) (execx.Result, error) {
	d.requests = append(d.requests, r)
	command := r.Args[len(r.Args)-1]
	switch {
	case command == "cmd /c ver":
		return execx.Result{Stdout: []byte("\r\nMicrosoft Windows [Version 10.0.26100.4652]\r\n")}, nil
	case command == "cmd /c goblins version":
		return execx.Result{Stdout: []byte(d.build + "\r\n")}, nil
	case strings.HasPrefix(command, "cmd /c goblins join "):
		var stdout, stderr bytes.Buffer
		exit := runWithRuntime([]string{"join", strings.TrimPrefix(command, "cmd /c goblins join ")}, &stdout, &stderr, d.deps)
		return execx.Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: exit}, nil
	}
	return execx.Result{ExitCode: 9009, Stderr: []byte("'" + command + "' is not recognized as an internal or external command\r\n")}, nil
}

// The owner's word on 2026-12-03 (#3314): goblins link add pairs one of his
// machines by the address he reaches it with over SSH, with no visit there
// and no link to carry: the board makes the link, the desk's own goblins
// join takes it over his SSH, and the board lists the desk. The host key it
// pins stays in the board's own home.
func TestGoblinsLinkAddPairsAMachineByItsAddressWithNoLinkToCarry(t *testing.T) {
	// Arrange
	asTheCEO(t)
	const (
		boardHost = "home.tail.example.ts.net"
		deskHost  = "desk.tail.example.ts.net"
		origin    = "https://" + boardHost + ":4311"
	)
	board, desk := testHome(t), testHome(t)
	address := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(address.Close)
	writeTestFile(t, filepath.Join(board.State, "remote-access.json"), `{"enabled":true,"origin":"`+origin+`","login":"owner@example.com","target":"`+address.URL+`"}`)
	if err := writeBoardRecord(board.State, boardRecord{PID: os.Getpid(), URL: address.URL}); err != nil {
		t.Fatal(err)
	}
	boardTailscale := linkTailscale{host: boardHost, peer: deskHost, target: address.URL}
	boardRemote := boardRemoteAccess(board, address.URL)
	boardRemote.Commands = boardTailscale
	tailnet := httptest.NewTLSServer(&fleetlink.Board{Dir: linkDir(board), Self: boardRemote.Self})
	t.Cleanup(tailnet.Close)
	transport := tailnet.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, tailnet.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	deskDeps := testCommandRuntimeForHome(desk)
	deskDeps.tailscale, deskDeps.linkCaller = linkTailscale{host: deskHost, peer: boardHost}, &http.Client{Transport: transport, Timeout: 10 * time.Second}
	ssh := &deskOverSSH{build: "goblins " + version, deps: deskDeps}
	deps := testCommandRuntimeForHome(board)
	deps.tailscale, deps.ssh = boardTailscale, ssh
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link", "add", "you@desk"}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 || !strings.Contains(stdout.String(), "desk works for this board now") {
		t.Fatalf("goblins link add: exit %d, stdout %q, stderr %q; want the desk added", exit, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), "join#") {
		t.Errorf("goblins link add said %q %q, want the link kept from him", stdout.String(), stderr.String())
	}
	machines, err := (&fleetlink.Board{Dir: linkDir(board)}).Machines()
	if err != nil {
		t.Fatal(err)
	}
	if len(machines) != 1 || machines[0].Name != "desk" {
		t.Errorf("the board lists %+v, want the desk", machines)
	}
	pinned := `UserKnownHostsFile="` + filepath.ToSlash(filepath.Join(linkDir(board), "known_hosts")) + `"`
	for _, r := range ssh.requests {
		if !slices.Contains(r.Args, pinned) || !slices.Contains(r.Args, "you@"+deskHost) {
			t.Errorf("ssh %q, want his desk reached at its tailnet name with its host key pinned in the board's home", r.Args)
		}
	}
}
