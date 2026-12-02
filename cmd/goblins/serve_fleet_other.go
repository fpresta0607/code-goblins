//go:build !windows

package main

import (
	"context"
	"io"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// serveFleet owns no fleet: only Windows keeps one, so a board elsewhere has
// no Quit and its end leaves every goblin running, as before.
func serveFleet(context.Context, home.Home, io.Writer) (*supervisor.Fleet, time.Time, func()) {
	return nil, time.Time{}, func() {}
}
