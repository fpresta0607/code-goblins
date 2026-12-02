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
		return endFleet(ctx, h, owner, wslMachine{
			processes:     proc.Processes,
			arguments:     proc.Arguments,
			packageOf:     proc.PackageFamily,
			distributions: readWSLDistributions,
			commands:      execx.OSRunner{},
		})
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
// in the order docs/native-board.md#quitting gives, reading and stopping its
// WSL distributions through wsl.
func endFleet(ctx context.Context, h home.Home, owner *fleetjob.Owner, wsl wslMachine) (supervisor.FleetEnd, error) {
	var end supervisor.FleetEnd
	adoptHosts(h)
	gateEnded, gateLeft := endGateDaemon(ctx, h)
	if gateLeft != "" {
		end.Left = append(end.Left, gateLeft)
	}
	outside, outsideLeft, outsideErr := host.OutsideFleet(h.State)
	if members, err := owner.Members(); err != nil {
		end.Left = append(end.Left, "Every WSL distribution was left running, since the fleet's processes could not be read: "+err.Error()+".")
	} else {
		end.Left = append(end.Left, endFleetWSL(ctx, members, outside, wsl)...)
	}
	ended, err := owner.EndOthers(ctx)
	end.Ended = slices.Concat(gateEnded, ended)
	for _, tree := range outside {
		treeEnded, treeErr := proc.EndTree(tree)
		end.Ended = append(end.Ended, treeEnded...)
		outsideErr = errors.Join(outsideErr, treeErr)
	}
	end.Left = append(end.Left, outsideLeft...)
	return end, errors.Join(err, outsideErr)
}

// endGateDaemon ends the gate daemon outside the fleet, as the one no-mistakes
// starts at sign-in, with every agent and run under it, by the pid its home
// records. The pid is the daemon's only while its process started before the
// pid file was written, since a program that took the pid later started
// later. A move of the gate's home stops and starts the daemon itself.
func endGateDaemon(ctx context.Context, h home.Home) ([]proc.Entry, string) {
	isMoving, err := gatehome.IsMoving(filepath.Join(h.State, gateHomeMoveLock))
	switch {
	case err != nil:
		return nil, "The gate daemon was left running, since whether the gate's home is moving could not be read: " + err.Error() + "."
	case isMoving:
		return nil, "The gate's home is moving, so the quit left the gate daemon running for the move."
	}
	root, err := pipeline.DefaultRoot()
	if err != nil {
		return nil, "The gate daemon was left running, since the gate's home could not be read: " + err.Error() + "."
	}
	daemon, err := gateDaemon{commands: execx.OSRunner{}}.reader(root).Daemon(ctx)
	switch {
	case daemon.State == pipeline.DaemonUnknown && daemon.PID == 0:
		return nil, fmt.Sprintf("The gate daemon was left running, since its pid file could not be read: %v.", err)
	case daemon.State == pipeline.DaemonUnknown:
		return nil, fmt.Sprintf("The gate daemon was left running, since whether its process %d runs could not be read.", daemon.PID)
	case daemon.State != pipeline.DaemonAlive:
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

// wslMachine is what a quit reads of WSL on this machine, and how it stops a
// distribution.
type wslMachine struct {
	processes     func() ([]proc.Entry, error)
	arguments     func(pid int) ([]string, error)
	packageOf     func(pid int) (string, error)
	distributions func() (wslDistributions, error)
	commands      execx.Runner
}

// wslDistributions are this user's WSL distributions as WSL records them:
// the default one's name, "" when none is set, and by each one's name in
// lower case the family of the package it was installed from, "" for one
// installed from none.
type wslDistributions struct {
	defaultName string
	packages    map[string]string
}

// endFleetWSL stops each WSL distribution a wsl.exe of the fleet runs in, one
// among members, the fleet's job, or in outside, the trees of the hosts the
// quit ends by their records, since ending that wsl.exe leaves its work
// inside running. Which of them is a wsl.exe, and what else runs, is read
// from the machine's processes. It leaves one a wsl.exe outside the fleet
// runs in too, one whose package a program outside the fleet runs from, as
// the distribution's own launcher does, and Docker Desktop's. It stops none
// when the machine's processes, what a wsl.exe runs in, what package a
// program of this user runs from or WSL's record of its distributions cannot
// be read, and says what it stopped and left.
func endFleetWSL(ctx context.Context, members []proc.Entry, outside [][]proc.ServiceProcess, machine wslMachine) []string {
	isFleet := map[int]bool{}
	for _, member := range members {
		isFleet[member.PID] = true
	}
	for _, tree := range outside {
		for _, process := range tree {
			isFleet[process.PID] = true
		}
	}
	running, err := machine.processes()
	if err != nil {
		return []string{"No WSL distribution was stopped, since the machine's processes could not be read: " + err.Error() + "."}
	}
	if !slices.ContainsFunc(running, func(process proc.Entry) bool {
		return isFleet[process.PID] && strings.EqualFold(process.ExeBase, "wsl.exe")
	}) {
		return nil
	}
	distributions, err := machine.distributions()
	if err != nil {
		return []string{"Every WSL distribution was left running, since WSL's record of its distributions could not be read: " + err.Error() + "."}
	}
	fleetUses, othersUse := map[string]string{}, map[string]bool{}
	for _, process := range running {
		if !strings.EqualFold(process.ExeBase, "wsl.exe") {
			continue
		}
		arguments, err := machine.arguments(process.PID)
		named := ""
		if err == nil {
			named, err = wslDistribution(arguments)
		}
		if err != nil {
			return []string{fmt.Sprintf("Every WSL distribution was left running, since what wsl.exe (pid %d) runs in could not be read: %v.", process.PID, err)}
		}
		distribution := cmp.Or(named, distributions.defaultName)
		if distribution == "" {
			return []string{"Every WSL distribution was left running, since the default one could not be read."}
		}
		if key := strings.ToLower(distribution); isFleet[process.PID] {
			fleetUses[key] = distribution
		} else {
			othersUse[key] = true
		}
	}
	isPackaged := false
	for key := range fleetUses {
		isPackaged = isPackaged || distributions.packages[key] != ""
	}
	runsFrom := map[string]bool{}
	for _, process := range running {
		if !isPackaged || isFleet[process.PID] {
			continue
		}
		family, err := machine.packageOf(process.PID)
		if err != nil {
			return []string{fmt.Sprintf("Every WSL distribution was left running, since the package %s (pid %d) runs from could not be read: %v.", process.ExeBase, process.PID, err)}
		}
		if family != "" {
			runsFrom[strings.ToLower(family)] = true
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
		case runsFrom[strings.ToLower(distributions.packages[key])]:
			said = append(said, "The WSL distribution "+distribution+" was left running, since a program outside Code Goblins runs from the package it was installed from, as its own launcher does.")
			continue
		}
		run, cancel := context.WithTimeout(ctx, wslTerminateWait)
		result, err := machine.commands.Run(run, execx.Request{Name: "wsl.exe", Args: []string{"--terminate", distribution}})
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
// --distribution, or "" for the default one. A ~ right after the program
// starts it in the user's home and names none. Any other option, as one that
// manages WSL or names a distribution another way, is an error, since what
// it runs in cannot then be told.
func wslDistribution(arguments []string) (string, error) {
	for index := 1; index < len(arguments); index++ {
		argument := arguments[index]
		if index == 1 && argument == "~" {
			continue
		}
		switch strings.ToLower(argument) {
		case "-d", "--distribution":
			if index+1 < len(arguments) {
				return arguments[index+1], nil
			}
			return "", errors.New("wsl.exe names no distribution after " + argument)
		case "-u", "--user", "--cd", "--shell-type":
			index++
		case "--", "-e", "--exec":
			return "", nil
		default:
			if strings.HasPrefix(argument, "-") {
				return "", errors.New("wsl.exe runs with the option " + argument)
			}
			return "", nil
		}
	}
	return "", nil
}

// readWSLDistributions reads this user's WSL distributions as WSL records
// them. A key under WSL's that names no distribution is none.
func readWSLDistributions() (wslDistributions, error) {
	lxss, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Lxss`, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return wslDistributions{}, err
	}
	defer lxss.Close()
	defaultID, _, err := lxss.GetStringValue("DefaultDistribution")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return wslDistributions{}, err
	}
	ids, err := lxss.ReadSubKeyNames(-1)
	if err != nil {
		return wslDistributions{}, err
	}
	found := wslDistributions{packages: map[string]string{}}
	for _, id := range ids {
		distribution, err := registry.OpenKey(lxss, id, registry.QUERY_VALUE)
		if err != nil {
			return wslDistributions{}, err
		}
		name, _, nameErr := distribution.GetStringValue("DistributionName")
		family, _, familyErr := distribution.GetStringValue("PackageFamilyName")
		distribution.Close()
		switch {
		case errors.Is(nameErr, registry.ErrNotExist):
			continue
		case nameErr != nil:
			return wslDistributions{}, nameErr
		case familyErr != nil && !errors.Is(familyErr, registry.ErrNotExist):
			return wslDistributions{}, familyErr
		}
		found.packages[strings.ToLower(name)] = family
		if strings.EqualFold(id, defaultID) {
			found.defaultName = name
		}
	}
	return found, nil
}
