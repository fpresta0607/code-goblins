//go:build !windows

package main

import (
	"context"
	"io"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
)

// serveFleet owns no fleet: only Windows keeps one, so a board elsewhere
// leaves every goblin running when it ends, as before.
func serveFleet(context.Context, home.Home, io.Writer) (time.Time, func()) {
	return time.Time{}, func() {}
}
