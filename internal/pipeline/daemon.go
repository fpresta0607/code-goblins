package pipeline

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// DaemonState is whether the gate daemon runs, as its pid file and process
// show it.
type DaemonState string

const (
	DaemonAlive   DaemonState = "alive"
	DaemonStopped DaemonState = "stopped"
	// DaemonUnknown is a pid file or process that could not be read, which
	// is never taken for a stopped daemon.
	DaemonUnknown DaemonState = "unknown"
)

// Daemon is the gate daemon as this machine shows it, never as a reply
// deadline does: a daemon serving runs on a loaded machine misses a short
// reply while it is alive and working.
type Daemon struct {
	State DaemonState
	PID   int
	// LiveRuns is how many runs the daemon serves, and -1 when its database
	// could not be read.
	LiveRuns int
}

// RunCount names how many runs the daemon serves, in a sentence.
func (d Daemon) RunCount() string {
	switch {
	case d.LiveRuns < 0:
		return "runs its database could not count"
	case d.LiveRuns == 1:
		return "1 run"
	}
	return fmt.Sprintf("%d runs", d.LiveRuns)
}

// Daemon reads the daemon's pid file, the process it names and the runs its
// database holds open. It sends the daemon nothing, so it adds no load to a
// busy one.
func (r Reader) Daemon(ctx context.Context) (Daemon, error) {
	data, err := fsx.ReadFileContext(ctx, filepath.Join(r.Root, "daemon.pid"))
	if errors.Is(err, os.ErrNotExist) {
		return Daemon{State: DaemonStopped}, nil
	}
	if err != nil {
		return Daemon{State: DaemonUnknown}, err
	}
	var record struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.PID <= 0 {
		return Daemon{State: DaemonUnknown}, errors.New("pipeline: the gate daemon's pid file names no process")
	}
	daemon := Daemon{PID: record.PID, LiveRuns: -1}
	switch readAgentProcessStatus(record.PID) {
	case agentProcessAlive:
		daemon.State = DaemonAlive
	case agentProcessDead:
		daemon.State = DaemonStopped
		return daemon, nil
	default:
		daemon.State = DaemonUnknown
	}
	runs, err := r.activeRuns(ctx)
	if err != nil {
		return daemon, err
	}
	daemon.LiveRuns = len(runs)
	return daemon, nil
}

// healthLimit bounds a health call that its context leaves unbounded.
const healthLimit = 2 * time.Minute

// Health asks the gate daemon for its health over its own endpoint, as
// no-mistakes asks it before every request, and returns once the daemon
// says it is ok. It starts no process, so the supervisor can time the reply
// as often as it samples the machine.
func (r Reader) Health(ctx context.Context) error {
	conn, err := dialNativeScope(ctx, filepath.Join(r.Root, "socket"))
	if err != nil {
		return fmt.Errorf("pipeline: the gate daemon's endpoint cannot be reached: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(healthLimit)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("pipeline: bound the health call: %w", err)
	}
	request := struct {
		JSONRPC          string   `json:"jsonrpc"`
		Method           string   `json:"method"`
		Params           struct{} `json:"params"`
		ID               int64    `json:"id"`
		DeadlineUnixNano int64    `json:"deadline_unix_nano"`
	}{JSONRPC: "2.0", Method: "health", ID: 1, DeadlineUnixNano: deadline.UnixNano()}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return fmt.Errorf("pipeline: send the health call: %w", err)
	}
	reply, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("pipeline: read the health reply: %w", err)
	}
	var response struct {
		Result *struct {
			Status string `json:"status"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	switch err := decodeScopeJSON(reply, &response); {
	case err != nil:
		return fmt.Errorf("pipeline: the health reply is unreadable: %w", err)
	case response.Error != nil:
		return fmt.Errorf("pipeline: the gate daemon refused the health call: %s", response.Error.Message)
	case response.Result == nil || response.Result.Status != "ok":
		return errors.New("pipeline: the gate daemon's health reply says it is not ok")
	}
	return nil
}

// daemonHealthMissed is no-mistakes' refusal when the daemon missed the
// short health reply it is asked before any request, so the request it
// guards never reached the daemon and repeating it changes nothing twice.
const daemonHealthMissed = "start daemon: read response: daemon health did not reply within"

// IsDaemonHealthMissed reports whether a native command stopped at the
// health reply before its request, the one reply miss safe to repeat.
func IsDaemonHealthMissed(result execx.Result) bool {
	return slices.ContainsFunc(nativeErrors(result), func(message string) bool {
		return strings.HasPrefix(message, daemonHealthMissed)
	})
}

// IsDaemonReplyMissed reports whether a native command stopped because the
// daemon missed a reply deadline, before or after its request.
func IsDaemonReplyMissed(result execx.Result) bool {
	return slices.ContainsFunc(nativeErrors(result), func(message string) bool {
		return strings.Contains(message, "read response: daemon ") && strings.Contains(message, " did not reply within ")
	})
}

// nativeErrors is what a failed native command gave as its own error: the
// error field of the document it prints on stdout, then the same line on
// stderr, never a phrase a document quotes elsewhere.
func nativeErrors(result execx.Result) []string {
	if result.ExitCode == 0 {
		return nil
	}
	var messages []string
	for _, line := range strings.Split(string(result.Stdout)+"\n"+string(result.Stderr), "\n") {
		if message, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "error: "); ok {
			messages = append(messages, strings.TrimPrefix(message, `"`))
		}
	}
	return messages
}
