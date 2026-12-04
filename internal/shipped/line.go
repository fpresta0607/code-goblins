// Package shipped holds the logic behind the Command Center's shipped card:
// the plain words for what changed, what GitHub records of a merge commit's
// deploy, and when a change counts as live. It reads GitHub through a small
// interface and keeps nothing, so the supervisor decides when to read and what
// to remember.
package shipped

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// behindTypes are the conventional commit types of a change to tests, docs or
// tooling, which the card counts in one Behind the scenes line.
var behindTypes = []string{"build", "chore", "ci", "docs", "refactor", "style", "test"}

var (
	headingPattern = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	// titlePrefix is a conventional commit prefix, type(scope)!: and the
	// space after it.
	titlePrefix = regexp.MustCompile(`^(\w+)(\([^)]*\))?!?:\s+`)
	// numberSuffix is the pull request number a squash merge adds to a title.
	numberSuffix = regexp.MustCompile(`\s*\(#\d+\)\s*$`)
)

// PlainLine is the plain-English line for one pull request: the first line
// under a heading named For you in its body, in any level and case, and
// otherwise its title without its conventional prefix and number, with a
// capital first letter. isBehind says the title's type names a change to
// tests, docs or tooling, whichever of the two the line came from: a goblin
// writes the For you line in words for the people who use the project, and its
// title still says what kind of change it is.
func PlainLine(title, body string) (line string, isBehind bool) {
	cleaned, kind := cleanedTitle(title)
	isBehind = slices.Contains(behindTypes, kind)
	if line, isFound := forYouLine(body); isFound {
		return line, isBehind
	}
	return cleaned, isBehind
}

// forYouLine reads the first non-empty line under body's For you heading,
// which ends at the next heading.
func forYouLine(body string) (line string, isFound bool) {
	isUnder := false
	for _, text := range strings.Split(body, "\n") {
		text = strings.TrimRight(text, "\r")
		if heading := headingPattern.FindStringSubmatch(text); heading != nil {
			if isUnder {
				return "", false
			}
			isUnder = strings.EqualFold(strings.TrimSpace(heading[1]), "for you")
			continue
		}
		if !isUnder {
			continue
		}
		text = strings.TrimSpace(text)
		text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "- "), "* "))
		if text != "" {
			return text, true
		}
	}
	return "", false
}

// cleanedTitle is title less its conventional prefix and number, capitalized,
// and the lower-cased type the prefix named.
func cleanedTitle(title string) (cleaned, kind string) {
	cleaned = strings.TrimSpace(title)
	if prefix := titlePrefix.FindStringSubmatch(cleaned); prefix != nil {
		kind = strings.ToLower(prefix[1])
		cleaned = cleaned[len(prefix[0]):]
	}
	cleaned = strings.TrimSpace(numberSuffix.ReplaceAllString(cleaned, ""))
	return capitalized(cleaned), kind
}

// capitalized is word with its first letter in capitals.
func capitalized(word string) string {
	first, size := utf8.DecodeRuneInString(word)
	if size == 0 {
		return word
	}
	return string(unicode.ToUpper(first)) + word[size:]
}

// ProjectName is the name the card shows for a repository, owner/name: its
// name, where an all lowercase one splits on its hyphens into capitalized
// words, and any other keeps its case, with hyphens turned to spaces.
func ProjectName(repository string) string {
	name := repository[strings.LastIndex(repository, "/")+1:]
	if name != strings.ToLower(name) {
		return strings.ReplaceAll(name, "-", " ")
	}
	words := strings.Split(name, "-")
	for i, word := range words {
		words[i] = capitalized(word)
	}
	return strings.Join(words, " ")
}
