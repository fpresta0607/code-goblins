//go:build !windows

package installbase

import (
	"os"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// NewEnvStore is the user's environment off Windows: the file
// UserEnvFileVariable names where it is set, as on Windows, and otherwise the
// variables the install keeps for the user's login shells (profileEnvStore).
func NewEnvStore(execx.Runner) EnvStore {
	if path := os.Getenv(UserEnvFileVariable); path != "" {
		return fileEnvStore{path: path}
	}
	store, err := userProfileStore()
	if err != nil {
		return unreadableEnvStore{err: err}
	}
	return store
}

// UserVariable reads one variable of the user's environment, as NewEnvStore
// keeps it.
func UserVariable(name string) (string, bool, error) {
	return NewEnvStore(nil).Get(name)
}

// unreadableEnvStore is the store of a user whose folders are unknown, which
// says why at each use.
type unreadableEnvStore struct{ err error }

func (s unreadableEnvStore) Get(string) (string, bool, error) { return "", false, s.err }
func (s unreadableEnvStore) Set(string, string) error         { return s.err }
func (s unreadableEnvStore) Unset(string) error               { return s.err }
func (s unreadableEnvStore) Names() ([]string, error)         { return nil, s.err }
func (s unreadableEnvStore) Broadcast() error                 { return s.err }
