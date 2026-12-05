package proc

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

// A process's command line splits back into the arguments it was started
// with, however they are quoted.
func TestACommandLineSplitsBackIntoTheArgumentsItWasStartedWith(t *testing.T) {
	// Arrange
	arguments := []string{"sh", "-c", "sleep 600; exit", "a name", "it's", "", "$HOME", `back\slash`, `"quoted"`, "tab\there", "line\nbreak", "ünïcode", "--flag=a,b"}
	child := exec.Command(arguments[0], arguments[1:]...)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})

	// Act
	line, err := CommandLine(child.Process.Pid)
	split, splitErr := SplitCommandLine(line)

	// Assert
	if err != nil || splitErr != nil || !slices.Equal(split, arguments) {
		t.Errorf("CommandLine = %q, %v, split back into %q, %v; want %q", line, err, split, splitErr, arguments)
	}
}

// A command line splits into its arguments as a POSIX shell splits its
// words, and one a shell could not read is refused.
func TestSplitCommandLineReadsAShellsQuoting(t *testing.T) {
	for _, test := range []struct {
		line string
		want []string
	}{
		{line: "node  server.js\t--port 3000", want: []string{"node", "server.js", "--port", "3000"}},
		{line: `sh -c 'echo "a b"; exit'`, want: []string{"sh", "-c", `echo "a b"; exit`}},
		{line: `printf "a \"quoted\" \$word and \\ and \n"`, want: []string{"printf", `a "quoted" $word and \ and \n`}},
		{line: `touch a\ b`, want: []string{"touch", "a b"}},
		{line: `echo '' x`, want: []string{"echo", "", "x"}},
		{line: `echo 'it'\''s' a''b`, want: []string{"echo", "it's", "ab"}},
		{line: "''", want: []string{""}},
	} {
		t.Run(test.line, func(t *testing.T) {
			// Act
			arguments, err := SplitCommandLine(test.line)

			// Assert
			if err != nil || !slices.Equal(arguments, test.want) {
				t.Errorf("SplitCommandLine(%q) = %q, %v; want %q", test.line, arguments, err, test.want)
			}
		})
	}
	for _, line := range []string{"", "  \t", "echo 'open", `echo "open`, `echo end\`} {
		t.Run("refused "+line, func(t *testing.T) {
			// Act
			arguments, err := SplitCommandLine(line)

			// Assert
			if !errors.Is(err, ErrCommandLineUnreadable) {
				t.Errorf("SplitCommandLine(%q) = %q, %v; want it refused as unreadable", line, arguments, err)
			}
		})
	}
}
