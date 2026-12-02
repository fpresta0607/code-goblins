package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// adoptEvery is how often the supervisor puts in its fleet what a goblin's
// terminal started outside it.
const adoptEvery = time.Minute

// wslTerminateWait bounds wsl --terminate of one distribution.
const wslTerminateWait = 30 * time.Second

// serveFleet makes this supervisor the owner of h's fleet (fleetjob.Own):
// every process it starts from now on, and every goblin's host however it
// starts, runs in the home's job, which ends them all when this process
// ends without letting go of them first. A host an earlier build started
// outside the job is put in it now and once a minute, with what its terminal
// started that left the terminal's own job. It returns the fleet for the
// supervisor's quit, when the fleet before this one had ended with every
// process in it, or zero where it had not (fleetjob.Owner.IsAfterEnd), and
// leave, which a supervisor that stops calls so the fleet runs on, as
// goblins stop and an update leave it, and which lets go of it the first
// time only. A supervisor that cannot own the fleet says why and runs
// without one, and then has no Quit.
func serveFleet(ctx context.Context, h home.Home, stderr io.Writer) (*supervisor.Fleet, time.Time, func()) {
	asked := time.Now()
	owner, err := fleetjob.Own(h.State)
	if err != nil {
		fmt.Fprintf(stderr, "goblins serve: this board owns no fleet, so it has no Quit and its end leaves every goblin running: %v\n", err)
		return nil, time.Time{}, func() {}
	}
	var ended time.Time
	if owner.IsAfterEnd() {
		ended = asked
	}
	adoptHosts(h)
	go func() {
		tick := time.NewTicker(adoptEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				adoptHosts(h)
			}
		}
	}()
	fleet := &supervisor.Fleet{End: func(ctx context.Context) (supervisor.FleetEnd, error) {
		return endFleet(ctx, h, owner)
	}}
	return fleet, ended, sync.OnceFunc(func() {
		if err := owner.Release(); err != nil {
			fmt.Fprintf(stderr, "goblins serve: the fleet may end with this supervisor, since its job could not be left running: %v\n", err)
		}
	})
}

// adoptHosts puts each running terminal host of h in its fleet, with every
// process under it, by the host's record. A host started before there was a
// fleet, or before the supervisor began, is outside it, and so is what its
// terminal ran in the background, which leaves the terminal's own job. A
// process held in another job stays out: the terminal's program, which ends
// with its host, is one, and so is a host a supervisor stopped before this
// one left running (docs/native-board.md).
func adoptHosts(h home.Home) {
	ids, err := host.RecordIDs(h.State)
	if err != nil {
		return
	}
	processes, err := proc.Processes()
	if err != nil {
		return
	}
	for _, id := range ids {
		record, err := host.ReadRecord(h.State, id)
		if err != nil || !host.Running(record) {
			continue
		}
		tree, err := proc.Tree(processes, record.HostPID)
		if err != nil || tree[0].Start.After(record.Started) {
			continue
		}
		for _, process := range tree {
			_ = fleetjob.Join(h.State, process.PID, process.Start)
		}
	}
}

// endFleet ends every process of h's fleet but this supervisor, for a quit,
// in the order docs/native-board.md#quitting gives.
func endFleet(ctx context.Context, h home.Home, owner *fleetjob.Owner) (supervisor.FleetEnd, error) {
	var end supervisor.FleetEnd
	adoptHosts(h)
	gateEnded, gateLeft := endGateDaemon(ctx, h)
	if gateLeft != "" {
		end.Left = append(end.Left, gateLeft)
	}
	if members, err := owner.Members(); err == nil {
		end.Left = append(end.Left, endFleetWSL(ctx, members)...)
	}
	ended, err := owner.EndOthers(ctx)
	outside, outsideErr := host.EndOutsideFleet(h.State)
	end.Ended = slices.Concat(gateEnded, ended, outside)
	return end, errors.Join(err, outsideErr)
}

// endGateDaemon ends the gate daemon outside the fleet, as the one no-mistakes
// starts at sign-in, with every agent and run under it, by the pid its home
// records. The pid is the daemon's only while its process started before the
// pid file was written, since a program that took the pid later started
// later. A move of the gate's home stops and starts the daemon itself.
func endGateDaemon(ctx context.Context, h home.Home) ([]proc.Entry, string) {
	if isMoving, err := gatehome.IsMoving(filepath.Join(h.State, gateHomeMoveLock)); err != nil || isMoving {
		return nil, "The gate's home is moving, so the quit left the gate daemon running for the move."
	}
	root, err := pipeline.DefaultRoot()
	if err != nil {
		return nil, "The gate daemon was left running, since the gate's home could not be read: " + err.Error() + "."
	}
	daemon, err := gateDaemon{commands: execx.OSRunner{}}.reader(root).Daemon(ctx)
	if daemon.State != pipeline.DaemonAlive {
		if err != nil && daemon.State == pipeline.DaemonUnknown {
			return nil, "The gate daemon was left running, since its pid file could not be read: " + err.Error() + "."
		}
		return nil, ""
	}
	if isMember, err := fleetjob.Contains(h.State, daemon.PID); err == nil && isMember {
		return nil, ""
	}
	written, err := os.Stat(filepath.Join(root, "daemon.pid"))
	if err != nil {
		return nil, "The gate daemon was left running, since its pid file could not be read: " + err.Error() + "."
	}
	tree, _, err := proc.ProcessTree(daemon.PID)
	if err != nil {
		return nil, "The gate daemon was left running, since its processes could not be read: " + err.Error() + "."
	}
	if tree[0].Start.After(written.ModTime()) {
		return nil, fmt.Sprintf("The gate daemon was left alone, since the process with its recorded pid %d started after the pid was recorded, so it is another program.", daemon.PID)
	}
	ended, err := proc.EndTree(tree)
	if err != nil {
		return ended, "Not all of the gate daemon's processes ended: " + err.Error() + "."
	}
	return ended, ""
}

// endFleetWSL stops each WSL distribution a wsl.exe of the fleet runs in, since
// ending that wsl.exe leaves its work inside running, unless a wsl.exe outside
// the fleet runs in it too or it is Docker Desktop's. It stops none when what
// a wsl.exe runs in cannot be read, and says what it stopped and left.
func endFleetWSL(ctx context.Context, members []proc.Entry) []string {
	isMember := map[int]bool{}
	for _, member := range members {
		if strings.EqualFold(member.ExeBase, "wsl.exe") {
			isMember[member.PID] = true
		}
	}
	if len(isMember) == 0 {
		return nil
	}
	running, err := proc.Processes()
	if err != nil {
		return []string{"Every WSL distribution was left running, since the machine's processes could not be read: " + err.Error() + "."}
	}
	defaultDistribution := defaultWSLDistribution()
	fleetUses, othersUse := map[string]string{}, map[string]bool{}
	for _, process := range running {
		if !strings.EqualFold(process.ExeBase, "wsl.exe") {
			continue
		}
		arguments, err := proc.Arguments(process.PID)
		named, isInDistribution := "", false
		if err == nil {
			named, isInDistribution, err = wslDistribution(arguments)
		}
		if err != nil {
			return []string{fmt.Sprintf("Every WSL distribution was left running, since what wsl.exe (pid %d) runs in could not be read: %v.", process.PID, err)}
		}
		if !isInDistribution {
			continue
		}
		distribution := cmp.Or(named, defaultDistribution)
		if distribution == "" {
			return []string{"Every WSL distribution was left running, since the default one could not be read."}
		}
		if key := strings.ToLower(distribution); isMember[process.PID] {
			fleetUses[key] = distribution
		} else {
			othersUse[key] = true
		}
	}
	var said []string
	for _, key := range slices.Sorted(maps.Keys(fleetUses)) {
		distribution := fleetUses[key]
		switch {
		case strings.HasPrefix(key, "docker-desktop"):
			continue
		case othersUse[key]:
			said = append(said, "The WSL distribution "+distribution+" was left running, since a program outside Code Goblins runs in it too.")
			continue
		}
		run, cancel := context.WithTimeout(ctx, wslTerminateWait)
		result, err := execx.OSRunner{}.Run(run, execx.Request{Name: "wsl.exe", Args: []string{"--terminate", distribution}})
		cancel()
		if err == nil && result.ExitCode != 0 {
			err = fmt.Errorf("wsl --terminate exited %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)+string(result.Stdout)))
		}
		if err != nil {
			said = append(said, "The WSL distribution "+distribution+" could not be stopped: "+err.Error()+".")
			continue
		}
		said = append(said, "Stopped the WSL distribution "+distribution+", which only the fleet's programs used.")
	}
	return said
}

// wslDistribution reads what a wsl.exe run with arguments, its program
// first, runs a command or shell in: the distribution it names with -d or
// --distribution, or "" for the default one. Any other option, as one that
// manages WSL or names a distribution another way, is an error, since what
// it runs in cannot then be told.
func wslDistribution(arguments []string) (named string, isInDistribution bool, err error) {
	for index := 1; index < len(arguments); index++ {
		switch argument := arguments[index]; strings.ToLower(argument) {
		case "-d", "--distribution":
			if index+1 < len(arguments) {
				return arguments[index+1], true, nil
			}
			return "", false, errors.New("wsl.exe names no distribution after " + argument)
		case "-u", "--user", "--cd", "--shell-type":
			index++
		case "--", "-e", "--exec":
			return "", true, nil
		default:
			if strings.HasPrefix(argument, "-") {
				return "", false, errors.New("wsl.exe runs with the option " + argument)
			}
			return "", true, nil
		}
	}
	return "", true, nil
}

// defaultWSLDistribution is the distribution wsl.exe runs in when it names
// none, as this user's WSL settings name it, or "" when none can be read.
func defaultWSLDistribution() string {
	lxss, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Lxss`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer lxss.Close()
	id, _, err := lxss.GetStringValue("DefaultDistribution")
	if err != nil {
		return ""
	}
	distribution, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Lxss\`+id, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer distribution.Close()
	name, _, _ := distribution.GetStringValue("DistributionName")
	return name
}
