package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// settle waits out the file system clock's tick after a test's last write, so
// a kept read taken next is trusted until its files change, as one taken long
// after a write is. A read sooner opens its files again at the next look
// (#3000).
func settle() {
	time.Sleep(keptTick + time.Millisecond)
}

// A file rewritten at the same size within one tick of the file system's
// clock keeps its size and its modification time, so a kept read must still
// find its new contents (#3000). Linux stamps a file from a coarse kernel
// clock, and in one run six same-size writes in a row got one time. The test
// stamps both writes with one time ahead of the clock, as a read within the
// tick sees them however slow the machine is.
func TestAKeptReadSeesASameSizeRewriteWithinOneTick(t *testing.T) {
	cases := []struct {
		name    string
		rewrite func(path string, data []byte) error
	}{
		{"replaced whole", fsx.AtomicWriteFile},
		{"written in place", func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			path := filepath.Join(t.TempDir(), "observation.json")
			tick := time.Now().Add(time.Minute)
			if err := fsx.AtomicWriteFile(path, []byte("first")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, tick, tick); err != nil {
				t.Fatal(err)
			}
			reads := &keptReads{}
			read := func() (string, error) {
				data, err := os.ReadFile(path)
				return string(data), err
			}
			if got, err := kept(reads, "observation", []string{path}, read); err != nil || got != "first" {
				t.Fatalf("first read = %q, %v", got, err)
			}

			// Act
			if err := tc.rewrite(path, []byte("later")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, tick, tick); err != nil {
				t.Fatal(err)
			}
			got, err := kept(reads, "observation", []string{path}, read)

			// Assert
			if err != nil || got != "later" {
				t.Errorf("read after a same-size rewrite within one tick = %q, %v, want %q", got, err, "later")
			}
		})
	}
}

// A file last written well before it was read is read once for as long as it
// stays as it was: only a file written as late as the clock's last tick
// before its read is read again.
func TestAKeptReadOfAFileWrittenLongBeforeOpensItOnce(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "meta.json")
	if err := fsx.AtomicWriteFile(path, []byte("settled")); err != nil {
		t.Fatal(err)
	}
	written := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	reads, opened := &keptReads{}, 0
	read := func() (string, error) {
		opened++
		data, err := os.ReadFile(path)
		return string(data), err
	}

	// Act
	for range 3 {
		if got, err := kept(reads, "meta", []string{path}, read); err != nil || got != "settled" {
			t.Fatalf("read = %q, %v", got, err)
		}
	}

	// Assert
	if opened != 1 {
		t.Errorf("three reads of an unchanged file opened it %d times, want 1", opened)
	}
}

// A build keeps what it read of a file for the rest of the build, but a file
// the build itself rewrote at its size within one tick is read again for
// what was written (#3000).
func TestAKeptReadOfAFileTheBuildRewroteFindsWhatItWrote(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "queued-names.json")
	tick := time.Now().Add(time.Minute)
	if err := fsx.AtomicWriteFile(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, tick, tick); err != nil {
		t.Fatal(err)
	}
	reads := &keptReads{}
	read := func() (string, error) {
		data, err := os.ReadFile(path)
		return string(data), err
	}
	end := reads.begin()
	defer end()
	if got, err := kept(reads, "queued-names", []string{path}, read); err != nil || got != "first" {
		t.Fatalf("first read = %q, %v", got, err)
	}

	// Act
	if err := fsx.AtomicWriteFile(path, []byte("later")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, tick, tick); err != nil {
		t.Fatal(err)
	}
	got, err := keptWritten(reads, "queued-names", []string{path}, read)

	// Assert
	if err != nil || got != "later" {
		t.Errorf("read of what the build wrote = %q, %v, want %q", got, err, "later")
	}
}
