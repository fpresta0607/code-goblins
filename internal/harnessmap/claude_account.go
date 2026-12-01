package harnessmap

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// claudeShared are the folders a Claude account's folder shares with the
// owner's own Claude Code folder through a junction: his conversations and
// the record of each running session, which the board, the monitor and every
// resume read in his folder, and his skills, commands, agents, plugins, hooks
// and rules.
var claudeShared = []string{"projects", "sessions", "skills", "commands", "agents", "plugins", "hooks", "rules"}

// claudeCopied are the files a Claude account's folder holds a copy of from
// the owner's: his settings and his instructions. Claude Code replaces them
// rather than writing them in place, so a link to them would part at his
// next change.
var claudeCopied = []string{"settings.json", "CLAUDE.md"}

// PrepareClaudeAccount readies folder, the Claude Code folder a Claude
// account is signed in to, to run goblins as owner, the owner's own folder,
// does: each folder of claudeShared there is a junction to his, made where
// it is missing, and each file of claudeCopied there is his, copied where it
// differs. The sign-in Claude Code keeps in a folder, .credentials.json and
// .claude.json, is never copied, linked or touched, so each account is signed
// in only through its own folder. A folder that is owner's own is ready as it
// is. Something other than a junction to his where a shared folder belongs is
// refused by name, since Claude Code would read it in place of his.
func PrepareClaudeAccount(owner, folder string, link Linker) error {
	if sameDir(owner, folder) {
		return nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return fmt.Errorf("harnessmap: make the Claude account folder %s: %w", folder, err)
	}
	for _, name := range claudeShared {
		source, shared := filepath.Join(owner, name), filepath.Join(folder, name)
		if err := os.MkdirAll(source, 0o755); err != nil {
			return err
		}
		switch target, err := os.Readlink(shared); {
		case err == nil && sameDir(target, source):
		case errors.Is(err, fs.ErrNotExist):
			if err := link(shared, source); err != nil {
				return fmt.Errorf("harnessmap: link %s to %s: %w", shared, source, err)
			}
		default:
			return fmt.Errorf("harnessmap: %s is not a junction to %s, so Claude Code would read it in place of the owner's: move what it holds into %s and remove it", shared, source, source)
		}
	}
	for _, name := range claudeCopied {
		copied := filepath.Join(folder, name)
		data, err := fsx.ReadFile(filepath.Join(owner, name))
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Remove(copied); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if current, err := fsx.ReadFile(copied); err == nil && bytes.Equal(current, data) {
			continue
		}
		if err := fsx.AtomicWriteFile(copied, data); err != nil {
			return fmt.Errorf("harnessmap: copy %s into the Claude account folder %s: %w", name, folder, err)
		}
	}
	return nil
}
