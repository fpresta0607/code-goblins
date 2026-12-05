package proc

import (
	"errors"
	"fmt"
	"strings"
)

// CommandLine returns the command line pid was started with, its arguments
// joined as a POSIX shell would read them back (SplitCommandLine), so a
// process can be named by what it runs and not only by its program.
func CommandLine(pid int) (string, error) {
	arguments, err := Arguments(pid)
	if err != nil {
		return "", err
	}
	quoted := make([]string, len(arguments))
	for index, argument := range arguments {
		quoted[index] = shellQuoted(argument)
	}
	return strings.Join(quoted, " "), nil
}

// shellQuoted is argument as one word of a POSIX shell: as it is when it
// holds nothing a shell reads otherwise, and else in single quotes, with
// each single quote in it closed, escaped and opened again.
func shellQuoted(argument string) string {
	if argument != "" && strings.Trim(argument, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-") == "" {
		return argument
	}
	return "'" + strings.ReplaceAll(argument, "'", `'\''`) + "'"
}

// SplitCommandLine splits a command line into its arguments as a POSIX shell
// splits its words, with no expansion: blanks part them, single quotes keep
// everything to the next, double quotes keep everything to the next but a
// backslash before one of $ ` " \, and a backslash keeps the next character
// as it is.
func SplitCommandLine(line string) ([]string, error) {
	var arguments []string
	var word strings.Builder
	isInWord := false
	for index := 0; index < len(line); index++ {
		switch character := line[index]; {
		case character == ' ' || character == '\t' || character == '\n':
			if isInWord {
				arguments, isInWord = append(arguments, word.String()), false
				word.Reset()
			}
		case character == '\'':
			shut := strings.IndexByte(line[index+1:], '\'')
			if shut < 0 {
				return nil, fmt.Errorf("%w: %q leaves a single quote open", ErrCommandLineUnreadable, line)
			}
			word.WriteString(line[index+1 : index+1+shut])
			index, isInWord = index+1+shut, true
		case character == '"':
			index++
			for ; index < len(line) && line[index] != '"'; index++ {
				if line[index] == '\\' && index+1 < len(line) && strings.IndexByte("$`\"\\", line[index+1]) >= 0 {
					index++
				}
				word.WriteByte(line[index])
			}
			if index >= len(line) {
				return nil, fmt.Errorf("%w: %q leaves a double quote open", ErrCommandLineUnreadable, line)
			}
			isInWord = true
		case character == '\\':
			if index+1 >= len(line) {
				return nil, fmt.Errorf("%w: %q ends in a backslash", ErrCommandLineUnreadable, line)
			}
			index++
			word.WriteByte(line[index])
			isInWord = true
		default:
			word.WriteByte(character)
			isInWord = true
		}
	}
	if isInWord {
		arguments = append(arguments, word.String())
	}
	if len(arguments) == 0 {
		return nil, errors.Join(ErrCommandLineUnreadable, fmt.Errorf("%q names no program", line))
	}
	return arguments, nil
}
