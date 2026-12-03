//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// systemd stops the user unit that runs serve with SIGTERM, so serve takes it
// as it takes Ctrl-C: its supervisor's context ends and serve returns, rather
// than the signal ending the process on the spot.
func TestServeStopsItsSupervisorOnSIGTERM(t *testing.T) {
	// Arrange
	runtime := testCommandRuntime(t)
	isStopped := false
	runtime.startSupervisor = func(ctx context.Context, _ home.Home, _ supervisor.Options) (*supervisor.Service, error) {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			isStopped = true
		case <-time.After(30 * time.Second):
		}
		return nil, errors.New("stop before serving")
	}
	var stdout, stderr bytes.Buffer

	// Act
	runServe([]string{"--listen", "127.0.0.1:0"}, &stdout, &stderr, runtime)

	// Assert
	if !isStopped {
		t.Fatalf("serve's supervisor context did not end on SIGTERM: %s", stderr.String())
	}
}
