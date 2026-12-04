package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// The board's and the desk's addresses on his tailnet in a two-home test.
const (
	deskTestBoardHost = "home.tail.example.ts.net"
	deskTestHost      = "desk.tail.example.ts.net"
)

// deskWithSupervisor adds his desk to the board by its address, as goblins
// link add does over a stand-in for his SSH, and returns the board's runtime,
// the stand-in, whose deps the desk's commands run with, and the desk's
// supervisor. The desk runs a real supervisor with options, which takes a
// quit from his SSH session there as his own, and whose board answers as pid
// deskPID until the supervisor ends.
func deskWithSupervisor(t *testing.T, board, desk home.Home, options supervisor.Options, deskPID int) (commandRuntime, *deskOverSSH, *supervisor.Service) {
	t.Helper()
	const origin = "https://" + deskTestBoardHost + ":4311"
	asTheCEO(t)
	t.Setenv(installbase.UserEnvFileVariable, filepath.Join(t.TempDir(), "user-env.json"))
	wait, look := quitWait, quitLook
	quitWait, quitLook = time.Minute, 10*time.Millisecond
	t.Cleanup(func() { quitWait, quitLook = wait, look })
	address := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(address.Close)
	writeTestFile(t, filepath.Join(board.State, "remote-access.json"), `{"enabled":true,"origin":"`+origin+`","login":"owner@example.com","target":"`+address.URL+`"}`)
	if err := writeBoardRecord(board.State, boardRecord{PID: os.Getpid(), URL: address.URL}); err != nil {
		t.Fatal(err)
	}
	options.InspectCaller = func(pid int) ([]proc.Entry, []string, error) {
		started := time.Now().Add(-time.Hour)
		return []proc.Entry{
			{PID: pid, ParentPID: 4242, ExeBase: "goblins.exe", Start: started},
			{PID: 4242, ParentPID: 900, ExeBase: "cmd.exe", Start: started},
			{PID: 900, ExeBase: "sshd-session.exe", Start: started},
		}, []string{"USERNAME=you"}, nil
	}
	deskSupervisor, err := supervisor.Start(t.Context(), desk, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(deskSupervisor.Close)
	deskAlive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-deskSupervisor.Done():
			http.Error(w, "the desk's supervisor ended", http.StatusServiceUnavailable)
		default:
			fmt.Fprintf(w, `{"pid":%d}`, deskPID)
		}
	}))
	t.Cleanup(deskAlive.Close)
	if err := writeBoardRecord(desk.State, boardRecord{PID: deskPID, URL: deskAlive.URL}); err != nil {
		t.Fatal(err)
	}
	boardTailscale := linkTailscale{host: deskTestBoardHost, peer: deskTestHost, target: address.URL}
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
	deskDeps.tailscale, deskDeps.linkCaller = linkTailscale{host: deskTestHost, peer: deskTestBoardHost}, &http.Client{Transport: transport, Timeout: 30 * time.Second}
	overSSH := &deskOverSSH{host: deskTestHost, hostKey: "AAAAdesk", deps: deskDeps}
	deps := testCommandRuntimeForHome(board)
	deps.tailscale, deps.ssh = boardTailscale, overSSH
	var added, addStderr bytes.Buffer
	if exit := runWithRuntime([]string{"link", "add", "you@desk"}, &added, &addStderr, deps); exit != 0 {
		t.Fatalf("goblins link add: exit %d, stdout %q, stderr %q", exit, added.String(), addStderr.String())
	}
	return deps, overSSH, deskSupervisor
}
