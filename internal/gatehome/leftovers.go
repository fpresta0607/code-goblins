package gatehome

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// MoveLock is the file in the fleet home's state that one move of the gate's
// home holds for its whole run, whichever gate home it reads, so a move the
// board or a terminal starts while another runs waits on it, and the janitor
// sweeps nothing a move may be making.
const MoveLock = "gate-home-move.lock"

// Swept is one place an earlier move of the gate's home left on the Dev
// Drive, with its bytes before SweepLeftovers removed it, and why it could
// not when it could not.
type Swept struct {
	Path  string
	Bytes int64
	Err   error
}

// SweepLeftovers removes what earlier moves of the gate's home at old left in
// the Dev Drive folder devDrive and no gate home uses (#3025): the copy a move
// ended outright or undone left in the gate's home there, which the move's
// marker names, less every place a link of the home at old leads, and the
// folders moves set aside beside it. It holds lock, the file every move holds
// for its whole run, while it reads and removes, so no move starts meanwhile,
// and removes nothing while a move holds it, saying so with isMoving. It
// removes nothing while the gate's home is on the Dev Drive or is a link to
// it, where the copy is the home, and keeps a copy with no marker, which a
// move by hand may have made. measure is told each place before it goes; a
// link in it goes as a link alone, never what it leads to, and the marker
// goes last, so a sweep cut short leaves a copy the next one still knows.
func SweepLeftovers(old, devDrive, lock string, measure func(path string) int64) (swept []Swept, isMoving bool, err error) {
	if devDrive == "" || isUnder(old, devDrive) {
		return nil, false, nil
	}
	if _, isLink := linkTarget(old); isLink {
		return nil, false, nil
	}
	unlock, isTaken, err := lockFile(lock)
	if err != nil {
		return nil, false, err
	}
	if !isTaken {
		return nil, true, nil
	}
	defer func() { err = errors.Join(err, unlock()) }()
	places, err := leftovers(old, devDrive)
	if err != nil {
		return nil, false, err
	}
	for _, path := range places {
		item := Swept{Path: path, Bytes: measure(path)}
		item.Err = removeTree(path)
		swept = append(swept, item)
	}
	return swept, false, nil
}

// leftovers are the places SweepLeftovers removes, the marker last.
func leftovers(old, devDrive string) ([]string, error) {
	var places []string
	target := Target(devDrive)
	marker := filepath.Join(target, moveMarker)
	_, err := os.Lstat(marker)
	isMarked := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if isMarked {
		plan, err := planCopy(old, target, devDrive, time.Time{})
		if err != nil {
			return nil, err
		}
		for _, relative := range plan.leftovers {
			if path := filepath.Join(target, relative); !sameFolder(path, marker) {
				places = append(places, path)
			}
		}
	}
	asides, err := filepath.Glob(filepath.Join(devDrive, DevDriveFolder+".left-*"))
	if err != nil {
		return nil, err
	}
	places = append(places, asides...)
	if isMarked {
		places = append(places, marker)
	}
	return places, nil
}
