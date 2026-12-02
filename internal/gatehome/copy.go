package gatehome

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// leftBehind are the files of the home a move does not carry, each made again
// where the home is next: what a running daemon keeps for itself alone, and
// update-check.json, the cache of no-mistakes' own update check, which a gate
// call's background check rewrites, as one did during a move's copy on
// 2026-11-19 (#2817).
var leftBehind = map[string]bool{"socket": true, "daemon.pid": true, "daemon.lock": true, "update-check.json": true}

// copyRounds is how many times a move copies a file whose source changed
// after it was copied, the first copy among them, before the move gives up.
const copyRounds = 3

// copyOne copies one file of the home, telling report each read; a test
// stands in for it to change a source as it is copied, or to stall.
var copyOne = copyFile

// moveMarker is the file a copy puts in the Dev Drive folder first and a move
// removes last, so a move ended outright, its terminal closed among other
// ways, leaves a copy the next move knows for its own and replaces.
const moveMarker = ".ceo-gate-home-move"

// makeLink makes a link at path that leads to target, of the kind given.
var makeLink = createLink

// copyPlan is what a move copies from the home into the Dev Drive folder.
type copyPlan struct {
	old, target string
	// mu guards made, which a copy ended for a stall may still add to while
	// the move undoes.
	mu sync.Mutex
	// kept are the places in target the home's links lead to, which a move
	// by hand put there and the move leaves where they are.
	kept []string
	// leftovers are what else is in target, relative to it: what a move by
	// hand copied there and the home holds newer. They are set aside in
	// aside while the move runs.
	leftovers []string
	aside     string
	isAside   bool
	// isMarked says the leftovers are the copy an earlier move left, which
	// its marker names: a copy of the home that the home holds newer, which
	// a failed move removes rather than puts back (#3025).
	isMarked bool
	// made are the places the copy made in target, the links it made again
	// among them, which a failed move removes.
	made []string
}

// planCopy refuses, before the daemon is touched, a home that is itself a
// link, a link of the home into target that leads anywhere but its own place
// there, and a target that holds something no link of the home explains.
// Every other link of the home is carried as a link.
func planCopy(old, target, devDrive string, now time.Time) (*copyPlan, error) {
	if linked, isLink := linkTarget(old); isLink {
		return nil, fmt.Errorf("gate home: %s is a junction to %s, and the move carries only a junction to %s; nothing moved", old, linked, target)
	}
	plan := &copyPlan{old: old, target: target, aside: filepath.Join(devDrive, DevDriveFolder+".left-"+now.UTC().Format("20060102T150405Z"))}
	err := walkLinks(context.Background(), old, func(string) {}, func(path, linked string) error {
		if !isUnder(linked, target) {
			return nil
		}
		relative, err := filepath.Rel(old, path)
		if err != nil {
			return err
		}
		if want := filepath.Join(target, relative); !sameFolder(linked, want) {
			return fmt.Errorf("gate home: %s is a link to %s, not to %s, so the move cannot carry it; nothing moved", path, linked, want)
		}
		plan.kept = append(plan.kept, filepath.Join(target, relative))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		return plan, nil
	}
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == target {
			return err
		}
		switch {
		case slices.ContainsFunc(plan.kept, func(kept string) bool { return sameFolder(kept, path) }):
		case slices.ContainsFunc(plan.kept, func(kept string) bool { return isUnder(kept, path) }):
			return nil
		default:
			relative, err := filepath.Rel(target, path)
			if err != nil {
				return err
			}
			plan.leftovers = append(plan.leftovers, relative)
		}
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The marker is set aside last, so a set-aside that fails partway leaves
	// it beside what stayed, and the janitor and the next move still know
	// that copy.
	if i := slices.Index(plan.leftovers, moveMarker); i >= 0 {
		plan.leftovers = append(slices.Delete(plan.leftovers, i, i+1), moveMarker)
	}
	_, markerErr := os.Lstat(filepath.Join(target, moveMarker))
	plan.isMarked = markerErr == nil
	if len(plan.leftovers) > 0 && len(plan.kept) == 0 && markerErr != nil {
		return nil, fmt.Errorf("gate home: %s already holds %s, and no link of %s leads there, so the move does not copy over it; nothing moved", target, plan.leftovers[0], old)
	}
	return plan, nil
}

// setAside moves the leftovers out of target into aside, on the same drive.
func (p *copyPlan) setAside() error {
	for _, relative := range p.leftovers {
		into := filepath.Join(p.aside, relative)
		if err := os.MkdirAll(filepath.Dir(into), 0o700); err != nil {
			return err
		}
		p.isAside = true
		if err := os.Rename(filepath.Join(p.target, relative), into); err != nil {
			return err
		}
	}
	return nil
}

// restore puts the leftovers back where they were, all but an earlier
// move's copy, which goes: putting it back left a second copy of the gate's
// home on the Dev Drive that every failed move kept (#3025).
func (p *copyPlan) restore() error {
	if !p.isAside {
		return nil
	}
	if p.isMarked {
		return removeTree(p.aside)
	}
	var errs []error
	for _, relative := range p.leftovers {
		from := filepath.Join(p.aside, relative)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		errs = append(errs, os.Rename(from, filepath.Join(p.target, relative)))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return removeTree(p.aside)
}

// done removes the move's marker and the leftovers once the move is done.
func (p *copyPlan) done() error {
	err := os.Remove(filepath.Join(p.target, moveMarker))
	if !p.isAside {
		return err
	}
	return errors.Join(err, removeTree(p.aside))
}

// sync makes target hold what the home holds, less the files it leaves behind
// and the links a move by hand made into target: it copies each file target
// lacks or holds in another size or time than the home and proves it holds
// the same bytes, copying again a file whose source changed since, makes each
// folder, makes each link again as its own kind and proves it leads where it
// should, and removes what target holds that the home no longer does. A file
// it proved keeps its source's time, so the next sync passes it by.
//
// While the gate still serves, the home changes under it, so a file that
// vanished, was held open by another program or kept changing is left for
// the next sync, which is strict once the daemon is stopped. report is told
// each place it works on, each time it moves bytes. It stops once ctx ends.
func (p *copyPlan) sync(ctx context.Context, isStrict bool, report func(path string)) error {
	if _, err := os.Lstat(p.target); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(p.target, 0o700); err != nil {
			return err
		}
		p.addMade(p.target)
	}
	marker := filepath.Join(p.target, moveMarker)
	if _, err := os.Lstat(marker); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(marker, []byte("a gate home move copies here; the next move replaces what it left\n"), 0o600); err != nil {
			return err
		}
		p.addMade(marker)
	}
	err := p.walk(isStrict, func(source, destination string, entry fs.DirEntry, linked string, isLink bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		report(source)
		err := p.carry(ctx, source, destination, entry, linked, isLink, report)
		if !isStrict && isPassing(err) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	return p.prune(ctx, report)
}

// isPassing is an error of a sync while the gate serves that the next sync
// mends: a file that vanished, one another program holds, or one that kept
// changing.
func isPassing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, errKeptChanging) || isHeld(err)
}

// errKeptChanging is a file whose source changed after each of its copies.
var errKeptChanging = errors.New("kept changing")

// carry makes destination hold what source holds.
func (p *copyPlan) carry(ctx context.Context, source, destination string, entry fs.DirEntry, linked string, isLink bool, report func(path string)) error {
	there, err := os.Lstat(destination)
	isThere := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	switch {
	case isLink:
		if isThere && p.sameLink(source, destination, linked) == nil {
			return nil
		}
	case entry.IsDir():
		if isThere && there.IsDir() && !isLinkMode(there) {
			return nil
		}
	default:
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		if isThere && there.Mode().IsRegular() && there.Size() == info.Size() && there.ModTime().Equal(info.ModTime()) {
			return nil
		}
	}
	if isThere {
		if err := removeTree(destination); err != nil {
			return err
		}
	}
	p.addMade(destination)
	switch {
	case isLink:
		if err := p.copyLink(source, destination, linked); err != nil {
			return err
		}
		return p.sameLink(source, destination, linked)
	case entry.IsDir():
		return os.Mkdir(destination, 0o700)
	}
	if err := copyOne(ctx, source, destination, report); err != nil {
		return err
	}
	return proveFile(ctx, source, destination, report)
}

// prune removes what target holds that the home no longer does, less the
// move's marker and the places the home's links lead to there.
func (p *copyPlan) prune(ctx context.Context, report func(path string)) error {
	marker := filepath.Join(p.target, moveMarker)
	return filepath.WalkDir(p.target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == p.target || sameFolder(path, marker) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		report(path)
		if slices.ContainsFunc(p.kept, func(kept string) bool { return isUnder(path, kept) }) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(p.target, path)
		if err != nil {
			return err
		}
		_, isLink := linkTarget(path)
		_, sourceErr := os.Lstat(filepath.Join(p.old, relative))
		switch {
		case errors.Is(sourceErr, fs.ErrNotExist) || leftBehind[relative]:
			if err := removeTree(path); err != nil {
				return err
			}
		case sourceErr != nil:
			return sourceErr
		case !isLink:
			return nil
		}
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
}

// addMade records a place the copy made in target, which a failed move
// removes, unless a place it made already holds it.
func (p *copyPlan) addMade(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.ContainsFunc(p.made, func(made string) bool { return isUnder(path, made) }) {
		p.made = append(p.made, path)
	}
}

// proveFile proves destination holds source's bytes, copying source again
// when it changed after it was copied, up to copyRounds copies in all, so
// one stray write to the home does not undo the whole copy. A proved
// destination takes the time source had before the proof, so a later sync
// passes it by until source changes again.
func proveFile(ctx context.Context, source, destination string, report func(path string)) error {
	for round := 1; ; round++ {
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		isSame, err := isSameFile(ctx, source, destination, report)
		switch {
		case err != nil:
			return err
		case isSame:
			return os.Chtimes(destination, info.ModTime(), info.ModTime())
		case round == copyRounds:
			return fmt.Errorf("%s does not hold the bytes of %s, which %w through %d copies", destination, source, errKeptChanging, copyRounds)
		}
		if err := os.Remove(destination); err != nil {
			return err
		}
		if err := copyOne(ctx, source, destination, report); err != nil {
			return err
		}
	}
}

// walk calls visit for each folder, file and link of the home the copy
// carries, with where it goes in target and, for a link, where it leads. It
// never walks into a link, and leaves out the links a move by hand made into
// target, which stay where they lead. Unless isStrict, a place that vanished
// while it walked is passed by.
func (p *copyPlan) walk(isStrict bool, visit func(source, destination string, entry fs.DirEntry, linked string, isLink bool) error) error {
	return filepath.WalkDir(p.old, func(path string, entry fs.DirEntry, err error) error {
		if err != nil && path != p.old && !isStrict && isPassing(err) {
			return nil
		}
		if err != nil || path == p.old {
			return err
		}
		relative, err := filepath.Rel(p.old, path)
		if err != nil {
			return err
		}
		if leftBehind[relative] {
			return nil
		}
		linked, isLink := linkTarget(path)
		if !isLink || !isUnder(linked, p.target) {
			err = visit(path, filepath.Join(p.target, relative), entry, linked, isLink)
		}
		if err == nil && isLink && entry.IsDir() {
			return fs.SkipDir
		}
		return err
	})
}

// copyLink makes the link at source again at destination as its own kind.
func (p *copyPlan) copyLink(source, destination, linked string) error {
	isJunction, isDirectory, err := linkKind(source)
	if err != nil {
		return err
	}
	if err := makeLink(destination, carried(p.old, p.target, linked), isJunction, isDirectory); err != nil {
		return fmt.Errorf("the link %s could not be made again at %s: %w", source, destination, err)
	}
	return nil
}

// carried is where a link that leads to linked leads once the home at old is
// carried to target: a link to a place in the home leads to the same place in
// target, and any other keeps where it leads, a relative one as it is
// written.
func carried(old, target, linked string) string {
	if filepath.IsAbs(linked) && isUnder(linked, old) {
		if relative, err := filepath.Rel(old, linked); err == nil {
			return filepath.Join(target, relative)
		}
	}
	return linked
}

// sameLink proves destination is a link of source's kind that leads where
// the copy carries source's.
func (p *copyPlan) sameLink(source, destination, linked string) error {
	want := carried(p.old, p.target, linked)
	got, isLink := linkTarget(destination)
	if !isLink || !sameFolder(got, want) {
		return fmt.Errorf("%s does not lead to %s, where the copy carries the link %s", destination, want, source)
	}
	isSourceJunction, _, err := linkKind(source)
	if err != nil {
		return err
	}
	isJunction, _, err := linkKind(destination)
	if err != nil {
		return err
	}
	if isJunction != isSourceJunction {
		return fmt.Errorf("%s is not the same kind of link as %s", destination, source)
	}
	return nil
}

// discard removes what the copy made in target.
func (p *copyPlan) discard() error {
	p.mu.Lock()
	made := slices.Clone(p.made)
	p.mu.Unlock()
	var errs []error
	for _, made := range slices.Backward(made) {
		errs = append(errs, removeTree(made))
	}
	return errors.Join(errs...)
}

// removeTree removes path and all below it without following a link: each
// link, proved a link, goes as a link alone first, then the rest.
func removeTree(path string) error {
	if _, isLink := linkTarget(path); isLink {
		return removeLink(path)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := walkLinks(context.Background(), path, func(string) {}, func(link, _ string) error { return removeLink(link) }); err != nil {
		return err
	}
	return fsx.RemoveAll(path)
}

// removeLink removes the link at path alone, once Lstat proves it a link.
func removeLink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !isLinkMode(info) {
		return fmt.Errorf("%s is no link, so it is not removed as one", path)
	}
	return os.Remove(path)
}

// isLinkMode is a symbolic link, a junction or another reparse point.
func isLinkMode(info fs.FileInfo) bool {
	return info.Mode().Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

func copyFile(ctx context.Context, source, destination string, report func(path string)) error {
	in, err := fsx.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := fsx.CreateNew(destination, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, reading{ctx: ctx, from: in, path: source, report: report})
	return errors.Join(copyErr, out.Sync(), out.Close())
}

// reading reads a file of the move and tells report each read, so a step
// that reads no byte for long is seen to stall, and stops once ctx ends.
type reading struct {
	ctx    context.Context
	from   io.Reader
	path   string
	report func(path string)
}

func (r reading) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	read, err := r.from.Read(buffer)
	r.report(r.path)
	return read, err
}

// isSameFile says whether destination holds source's bytes, by SHA-256.
func isSameFile(ctx context.Context, source, destination string, report func(path string)) (bool, error) {
	want, err := hashOf(ctx, source, report)
	if err != nil {
		return false, err
	}
	got, err := hashOf(ctx, destination, report)
	if err != nil {
		return false, err
	}
	return bytes.Equal(want, got), nil
}

func hashOf(ctx context.Context, path string, report func(path string)) ([]byte, error) {
	file, err := fsx.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, reading{ctx: ctx, from: file, path: path, report: report}); err != nil {
		return nil, err
	}
	return hash.Sum(nil), nil
}

// walkLinks calls visit for each link below root, a junction among them,
// with the folder it leads to, and does not walk into it. report is told
// each place it walks. It stops once ctx ends.
func walkLinks(ctx context.Context, root string, report func(path string), visit func(path, linked string) error) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		report(path)
		if entry.Type().IsRegular() {
			return nil
		}
		linked, isLink := linkTarget(path)
		if !isLink {
			return nil
		}
		if err := visit(path, linked); err != nil {
			return err
		}
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
}

func sameFolder(left, right string) bool {
	return fsx.EqualPath(filepath.Clean(left), filepath.Clean(right))
}
