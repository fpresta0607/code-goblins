//go:build !windows && !linux

package supervisor

import "errors"

// MachineMemory is read only on Windows and Linux so far.
func MachineMemory() (Memory, error) {
	return Memory{}, errors.New("free memory is read only on Windows and Linux so far")
}

// MachineProcessors is read only on Windows and Linux so far.
func MachineProcessors() (Processors, error) {
	return Processors{}, errors.New("the processors are read only on Windows and Linux so far")
}

// MachineProcessorsNow is read only on Windows and Linux so far.
func MachineProcessorsNow() (Processors, error) {
	return Processors{}, errors.New("the processors are read only on Windows and Linux so far")
}

// CommitHolders is read only on Windows and Linux so far.
func CommitHolders() ([]CommitHolder, error) {
	return nil, errors.New("commit is read only on Windows and Linux so far")
}
