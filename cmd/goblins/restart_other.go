//go:build !windows

package main

import (
	"errors"

	"github.com/fpresta0607/code-goblins/internal/home"
)

// startInSession is Windows' alone: goblins restart refuses to run elsewhere
// before it would start anything.
func startInSession(home.Home) (bool, error) {
	return false, errors.New("Code Goblins restarts this way on Windows alone")
}
