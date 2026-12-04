package fleetlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Reaching is how the board reaches a machine to leave or restart: his SSH,
// and where it says each step it takes.
type Reaching struct {
	SSH SSH
	Say func(string)
}

// errNoAddress is a machine paired by a link, which left this board no
// address to reach it by.
var errNoAddress = errors.New("this board has no address to reach it by")

// runThere runs the goblins command words on the paired machine named name,
// over his SSH at the address it was added by, and returns what it printed.
// A machine that is not paired returns errNotPaired and one paired by a link
// errNoAddress, before anything runs.
func (b *Board) runThere(ctx context.Context, name, words string, ssh SSH) (string, error) {
	record, err := b.machine(name)
	if err != nil {
		return "", err
	}
	if record.Address == "" {
		return "", errNoAddress
	}
	self, err := b.Self(ctx)
	if err != nil {
		return "", fmt.Errorf("this PC's Tailscale is not ready: %w", err)
	}
	address, err := ParseAddress(record.Address, self)
	if err != nil {
		return "", err
	}
	isWindows, err := ssh.isWindows(ctx, address)
	if err != nil {
		return "", err
	}
	return ssh.Run(ctx, address, shell(isWindows, words))
}

// Leave makes a paired machine leave this board, as Leave on its row asks:
// over his SSH the machine runs its own goblins leave, which turns its
// start at login off, forgets this board and saves each goblin's place as
// Code Goblins stops there, and then the board drops it. Only a machine
// added by its address left the board one to reach it by. One that does
// not leave stays paired, and the error says how to cut it off instead.
func (b *Board) Leave(ctx context.Context, name string, leaving Reaching) error {
	said, err := b.runThere(ctx, name, "goblins leave", leaving.SSH)
	switch {
	case errors.Is(err, errNotPaired):
		return fmt.Errorf("no machine named %q is paired with this board", name)
	case errors.Is(err, errNoAddress):
		return fmt.Errorf("%s was paired by a link, so %w: run goblins leave on %s, then goblins link remove %s here", name, err, name, name)
	case err != nil:
		return notLeft(name, err)
	}
	sayEach(leaving.Say, name, said)
	if err := b.Remove(name); err != nil {
		return err
	}
	leaving.Say(fmt.Sprintf("%s left this board.", name))
	return nil
}

// notLeft is why the machine named name did not leave, with how to cut it
// off from this board all the same.
func notLeft(name string, err error) error {
	return fmt.Errorf("%s did not leave and stays paired, and goblins link remove %s cuts it off from this board without it: %w", name, name, err)
}

// LeaveBoard forgets the board this home works for, so it beats no more,
// and returns that board's name, "" when it works for none, so a leave the
// board did not finish runs again. A record that cannot be read goes too.
func LeaveBoard(dir string) (string, error) {
	path := filepath.Join(dir, boardFile)
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var paired Paired
	if err := json.Unmarshal(data, &paired); err != nil || paired.Name == "" {
		paired.Name = "a board whose record could not be read"
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return paired.Name, nil
}
