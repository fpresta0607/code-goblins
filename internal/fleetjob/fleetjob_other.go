//go:build !windows

package fleetjob

// Contains finds no fleet: only Windows keeps one.
func Contains(stateDir string, pid int) (bool, error) { return false, ErrNoFleet }

// Held is no fleet held: only Windows keeps one.
type Held struct{}

// Hold holds no fleet: only Windows keeps one.
func Hold(stateDir string) (*Held, error) { return nil, ErrNoFleet }

// Release releases nothing.
func (h *Held) Release() error { return nil }

// Arm arms nothing.
func (h *Held) Arm() error { return nil }

// Close closes nothing.
func (h *Held) Close() {}
