package shipped

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// How a project goes live, as the card tells it.
const (
	// KindOnMerge goes live by a deploy GitHub records for the merge commit.
	KindOnMerge = "on-merge"
	// KindLater goes live by a later deploy step of its own.
	KindLater = "later"
	// KindInstall is Code Goblins itself, live once an update installs it.
	KindInstall = "install"
	// KindUnseen goes live by a step GitHub never records, or ships nothing.
	KindUnseen = "unseen"
)

// Whether a change is live.
const (
	LiveGoing  = "going-live"
	LiveLive   = "live"
	LiveFailed = "failed"
	LiveNot    = "not-live"
	LiveMerged = "merged"
)

// The tone of a card's status pill.
const (
	ToneOn   = "on"
	ToneWait = "wait"
	ToneBad  = "bad"
	ToneOff  = "off"
)

// Change is one pull request on a card.
type Change struct {
	Line   string
	Behind bool
	Number int
}

// Card is what the words of a shipped card are made from.
type Card struct {
	Project  string
	Kind     string
	Live     string
	IsFollow bool
	Changes  []Change
	// Address is where the change is live, Version the Code Goblins build
	// that holds it, Train the merge train that landed it and Commit its
	// merge commit.
	Address, Version, Train, Commit string
	// Environment and Page are the deploy's environment and its page on
	// GitHub.
	Environment, Page string
}

// Words are the plain words of a card. Details are the lines of its
// Technical details, the only place a pull request number, a commit or a tool
// is named.
type Words struct {
	Title, Status, Tone, Why string
	Details                  []string
}

// Describe puts a card into plain words.
func Describe(card Card) Words {
	words := Words{Title: title(card), Details: details(card)}
	switch {
	case card.Live == LiveLive && card.Kind == KindInstall:
		words.Status, words.Tone = "Live with Code Goblins "+card.Version, ToneOn
	case card.Live == LiveLive:
		words.Status, words.Tone = "Live", ToneOn
		if host := host(card.Address); host != "" {
			words.Status = "Live at " + host
		}
	case card.Live == LiveFailed:
		words.Status, words.Tone, words.Why = "Did not go live", ToneBad, "Its deploy failed on GitHub."
	case card.Live == LiveGoing:
		words.Status, words.Tone = "Going live", ToneWait
	case card.Live == LiveNot && card.Kind == KindInstall:
		words.Status, words.Tone, words.Why = "Not on your PC yet", ToneWait, "It reaches your PC with the next Code Goblins update. A card follows when it is installed."
	case card.Live == LiveNot:
		words.Status, words.Tone, words.Why = "Not live yet", ToneWait, "It goes live by a deploy step of its own. A card follows when it does."
	default:
		words.Status, words.Tone, words.Why = "Merged", ToneOff, "The fleet cannot see when this project goes live."
	}
	return words
}

// title is the card's heading: the one change a card holds that people feel,
// else how many changes it holds and where they are.
func title(card Card) string {
	var users []Change
	for _, change := range card.Changes {
		if !change.Behind {
			users = append(users, change)
		}
	}
	switch {
	case len(users) == 1:
		return strings.TrimSuffix(users[0].Line, ".")
	case len(users) == 0:
		return fmt.Sprintf("%d behind-the-scenes %s merged into %s", len(card.Changes), plural(len(card.Changes), "change", "changes"), card.Project)
	}
	count := len(card.Changes)
	switch {
	case card.Live == LiveLive && card.IsFollow && card.Kind == KindInstall:
		return fmt.Sprintf("%d changes are now on your PC", count)
	case card.Live == LiveLive && card.IsFollow:
		return fmt.Sprintf("%d changes are now live on %s", count, card.Project)
	case card.Live == LiveLive:
		return fmt.Sprintf("%d changes are live on %s", count, card.Project)
	}
	return fmt.Sprintf("%d changes merged into %s", count, card.Project)
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

// host is the host of address, which is empty when it is none.
func host(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// details are the lines of the card's Technical details.
func details(card Card) []string {
	var lines []string
	short := card.Commit[:min(len(card.Commit), 7)]
	switch {
	case card.Train != "" && short != "":
		lines = append(lines, "Merge train "+card.Train+", merge commit "+short)
	case card.Train != "":
		lines = append(lines, "Merge train "+card.Train)
	case short != "":
		lines = append(lines, "Merge commit "+short)
	}
	if len(card.Changes) > 0 {
		numbers := make([]string, len(card.Changes))
		for i, change := range card.Changes {
			numbers[i] = strconv.Itoa(change.Number)
		}
		lines = append(lines, plural(len(numbers), "Pull request ", "Pull requests ")+strings.Join(numbers, ", "))
	}
	if card.Environment != "" {
		line := "Deploy environment " + card.Environment
		if card.Page != "" {
			line += ", " + card.Page
		}
		lines = append(lines, line)
	}
	switch {
	case card.Kind == KindInstall && card.Live == LiveLive:
		lines = append(lines, "Installed "+card.Version+", which holds merge commit "+short+".")
	case card.Kind == KindInstall:
		lines = append(lines, "Live means installed by goblins update.")
	}
	return lines
}
