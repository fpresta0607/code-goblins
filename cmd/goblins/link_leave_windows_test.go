package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// The owner's word on 2026-12-03 (#3314): Leave stops Code Goblins on a
// machine, keeps it from starting again and unpairs it. goblins link leave
// reaches the desk at the address it was added by, where the desk's own
// goblins leave turns Start at login off, forgets the board and quits, and
// then the board drops the desk. The desk runs a real supervisor, which
// takes the quit from his SSH session there as his own and ends its fleet.
// A leave run again there finds no board.
func TestGoblinsLinkLeaveStopsTheDeskThereAndDropsIt(t *testing.T) {
	// Arrange
	const (
		boardHost = "home.tail.example.ts.net"
		deskHost  = "desk.tail.example.ts.net"
		origin    = "https://" + boardHost + ":4311"
	)
	asTheCEO(t)
	t.Setenv(installbase.UserEnvFileVariable, filepath.Join(t.TempDir(), "user-env.json"))
	wait, look := quitWait, quitLook
	quitWait, quitLook = time.Minute, 10*time.Millisecond
	t.Cleanup(func() { quitWait, quitLook = wait, look })
	board, desk := testHome(t), testHome(t)
	address := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(address.Close)
	writeTestFile(t, filepath.Join(board.State, "remote-access.json"), `{"enabled":true,"origin":"`+origin+`","login":"owner@example.com","target":"`+address.URL+`"}`)
	if err := writeBoardRecord(board.State, boardRecord{PID: os.Getpid(), URL: address.URL}); err != nil {
		t.Fatal(err)
	}
	var hasFleetEnded atomic.Bool
	deskSupervisor, err := supervisor.Start(t.Context(), desk, supervisor.Options{
		Fleet: &supervisor.Fleet{End: func(context.Context) (supervisor.FleetEnd, error) {
			hasFleetEnded.Store(true)
			return supervisor.FleetEnd{Ended: []proc.Entry{{ExeBase: "claude.exe", PID: 5102}}}, nil
		}},
		Dispatch: &supervisor.Dispatch{
			Memory: func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: 8 << 30, CommitAvailable: 8 << 30}, nil
			},
			Disk: func() (supervisor.Disk, error) { return supervisor.Disk{}, nil },
			Spawn: func(context.Context, []string) (string, error) {
				return "", errors.New("nothing starts on the desk in this test")
			},
		},
		InspectCaller: func(pid int) ([]proc.Entry, []string, error) {
			started := time.Now().Add(-time.Hour)
			return []proc.Entry{
				{PID: pid, ParentPID: 4242, ExeBase: "goblins.exe", Start: started},
				{PID: 4242, ParentPID: 900, ExeBase: "cmd.exe", Start: started},
				{PID: 900, ExeBase: "sshd-session.exe", Start: started},
			}, []string{"USERNAME=you"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(deskSupervisor.Close)
	deskAlive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-deskSupervisor.Done():
			http.Error(w, "the desk's supervisor ended", http.StatusServiceUnavailable)
		default:
			fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
		}
	}))
	t.Cleanup(deskAlive.Close)
	if err := writeBoardRecord(desk.State, boardRecord{PID: os.Getpid(), URL: deskAlive.URL}); err != nil {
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
	deskDeps.tailscale, deskDeps.linkCaller = linkTailscale{host: deskHost, peer: boardHost}, &http.Client{Transport: transport, Timeout: 30 * time.Second}
	deps := testCommandRuntimeForHome(board)
	deps.tailscale, deps.ssh = boardTailscale, &deskOverSSH{host: deskHost, hostKey: "AAAAdesk", deps: deskDeps}
	var added, addStderr bytes.Buffer
	if exit := runWithRuntime([]string{"link", "add", "you@desk"}, &added, &addStderr, deps); exit != 0 {
		t.Fatalf("goblins link add: exit %d, stdout %q, stderr %q", exit, added.String(), addStderr.String())
	}
	var stdout, stderr, again, againStderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link", "leave", "desk"}, &stdout, &stderr, deps)
	if exit != 0 {
		t.Fatalf("goblins link leave: exit %d, stdout %q, stderr %q; want the desk to leave", exit, stdout.String(), stderr.String())
	}
	select {
	case <-deskSupervisor.Done():
	case <-time.After(time.Minute):
		t.Fatal("the desk's supervisor had not ended a minute after it quit")
	}
	againExit := runWithRuntime([]string{"leave"}, &again, &againStderr, deskDeps)

	// Assert
	if !strings.Contains(stdout.String(), "desk: This machine no longer works for the board on home.") || !strings.Contains(stdout.String(), "Ended 1 process: 1 claude.exe.") || !strings.Contains(stdout.String(), "desk left this board.") {
		t.Errorf("goblins link leave printed %q; want the desk's own words, its quit's report and the desk dropped", stdout.String())
	}
	if quit, err := supervisor.ReadQuit(desk.State); err != nil || quit.State != "ended" || !hasFleetEnded.Load() {
		t.Errorf("the desk's quit = %+v, %v, fleet ended %t; want it ended with its fleet", quit, err, hasFleetEnded.Load())
	}
	if _, err := os.Stat(filepath.Join(linkDir(desk), "board.json")); !os.IsNotExist(err) {
		t.Errorf("the desk still keeps the board it worked for: %v", err)
	}
	if choice, err := installbase.ReadStartAtLogin(desk.State); err != nil || choice != installbase.StartAtLoginOff {
		t.Errorf("the desk's Start at login is %q, %v; want it off", choice, err)
	}
	machines, err := (&fleetlink.Board{Dir: linkDir(board)}).Machines()
	if err != nil {
		t.Fatal(err)
	}
	if len(machines) != 0 {
		t.Errorf("the board lists %+v, want the desk dropped", machines)
	}
	if againExit != 0 || !strings.Contains(again.String(), "This machine works for no board.") {
		t.Errorf("goblins leave again: exit %d, stdout %q, stderr %q; want it to find no board", againExit, again.String(), againStderr.String())
	}
}
