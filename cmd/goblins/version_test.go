package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"testing"
)

// goblins version --sha256 prints only the SHA-256 of the program that
// runs, in lowercase hex, which tells apart two builds that print one
// version, and goblins version refuses any other word.
func TestGoblinsVersionPrintsTheSHA256OfTheProgramThatRuns(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.New()
	_, err = io.Copy(sum, file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		args       []string
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{"the program's SHA-256", []string{"version", "--sha256"}, 0, hex.EncodeToString(sum.Sum(nil)) + "\n", ""},
		{"another word", []string{"version", "--sha1"}, 2, "", "usage: goblins version [--sha256]\n"},
		{"a word after --sha256", []string{"version", "--sha256", "again"}, 2, "", "usage: goblins version [--sha256]\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			var stdout, stderr bytes.Buffer

			// Act
			exit := run(test.args, &stdout, &stderr)

			// Assert
			if exit != test.wantExit || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr {
				t.Errorf("goblins %q: exit %d, stdout %q, stderr %q; want exit %d, stdout %q, stderr %q", test.args, exit, stdout.String(), stderr.String(), test.wantExit, test.wantStdout, test.wantStderr)
			}
		})
	}
}
