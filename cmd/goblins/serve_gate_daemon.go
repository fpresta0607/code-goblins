package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
)

// gateDaemonStopWait bounds a quit's or Restart PC's ask that the gate daemon
// stop. no-mistakes gives the daemon's runs half a minute to end, and ends
// the daemon by its pid itself once it has not ended 15 seconds after it was
// asked.
const gateDaemonStopWait = time.Minute

// gateDaemonStartWait bounds the comeback's start of the gate daemon: a
// minute past the budget no-mistakes is given, so its own end of a daemon
// that did not answer comes first and says why.
const gateDaemonStartWait = pipeline.DaemonStartBudget + time.Minute

// gateDaemonLook is how often the comeback looks whether a gate daemon that
// another start brought up answers yet.
var gateDaemonLook = 5 * time.Second

// stopGateDaemon asks the daemon of the gate's home to stop its own runs and
// end, before a quit or Restart PC ends the machine's heavy line, and reports
// whether one that ran stopped. The daemon of a gate's home that moves is the
// move's to stop and start.
func stopGateDaemon(ctx context.Context, h home.Home, commands execx.Runner) (bool, error) {
	root, isMoving, err := gateDaemonRoot(h)
	if err != nil || isMoving {
		return false, err
	}
	daemon := gateDaemon{commands: commands}
	if running, _ := daemon.reader(root).Daemon(ctx); running.State == pipeline.DaemonStopped {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gateDaemonStopWait)
	defer cancel()
	if err := daemon.StopRuns(ctx, root); err != nil {
		return false, err
	}
	return true, nil
}

// startGateDaemon starts the daemon of the gate's home for the comeback and
// returns once it answers. no-mistakes' daemon start waits for a daemon it
// starts itself, within pipeline.DaemonStartBudget; another start already
// under way, as no-mistakes' own task at sign-in makes one, refuses it, so
// the comeback waits for that daemon to answer instead.
func startGateDaemon(ctx context.Context, h home.Home, commands execx.Runner) error {
	root, isMoving, err := gateDaemonRoot(h)
	if err != nil {
		return err
	}
	if isMoving {
		return errors.New("the gate's home is moving, and its move starts the daemon itself")
	}
	ctx, cancel := context.WithTimeout(ctx, gateDaemonStartWait)
	defer cancel()
	daemon := gateDaemon{commands: commands}
	if err := daemon.Start(ctx, root); err != nil {
		return err
	}
	for {
		isAnswering, err := daemon.Answers(ctx, root)
		if err != nil || isAnswering {
			return err
		}
		if running, _ := daemon.reader(root).Daemon(ctx); running.State == pipeline.DaemonStopped {
			return errors.New("the gate daemon ended before it answered")
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the gate daemon did not answer within %s", gateDaemonStartWait)
		case <-time.After(gateDaemonLook):
		}
	}
}

// gateDaemonRoot is the gate's home whose daemon the fleet starts and stops,
// and whether a move of that home holds it.
func gateDaemonRoot(h home.Home) (string, bool, error) {
	isMoving, err := gatehome.IsMoving(filepath.Join(h.State, gateHomeMoveLock))
	if err != nil || isMoving {
		return "", isMoving, err
	}
	root, err := pipeline.DefaultRoot()
	return root, false, err
}
