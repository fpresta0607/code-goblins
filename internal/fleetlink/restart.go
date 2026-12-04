package fleetlink

import (
	"context"
	"errors"
	"fmt"
)

// Restart starts Code Goblins again on a paired machine, as Restart on its
// row asks: over his SSH the machine runs its own goblins restart, which
// saves each goblin's place for at most a minute, ends what is stuck and
// starts Code Goblins there again. The machine stays paired. Only a machine
// added by its address left the board one to reach it by.
func (b *Board) Restart(ctx context.Context, name string, restarting Reaching) error {
	said, err := b.runThere(ctx, name, "goblins restart", restarting.SSH)
	switch {
	case errors.Is(err, errNotPaired):
		return fmt.Errorf("no machine named %q is paired with this board", name)
	case errors.Is(err, errNoAddress):
		return fmt.Errorf("%s was paired by a link, so %w: run goblins restart on %s", name, err, name)
	case err != nil:
		return fmt.Errorf("%s did not restart: %w", name, err)
	}
	sayEach(restarting.Say, name, said)
	return nil
}
