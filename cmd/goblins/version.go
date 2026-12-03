package main

import (
	"fmt"
	"io"
	"os"

	"github.com/fpresta0607/code-goblins/internal/update"
)

// runVersion prints the version the release build stamped, or with
// --sha256 the SHA-256 of this program, which tells apart two builds that
// print one version, as every source build prints dev.
func runVersion(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		fmt.Fprintf(stdout, "goblins %s\n", version)
		return 0
	case len(args) == 1 && args[0] == "--sha256":
		program, err := os.Executable()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		digest, err := update.HashFile(program)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, digest)
		return 0
	}
	fmt.Fprintln(stderr, "usage: goblins version [--sha256]")
	return 2
}
