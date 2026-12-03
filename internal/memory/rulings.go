package memory

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/lock"
)

// The Overlord, 2026-12-02, answering the card on the next speedups (#3173):
// the CEO answers the same kinds of goblin question again and again, so
// every answer to a goblin's question is kept as a ruling in one store the
// whole fleet shares, beside the lessons. A goblin looks
// its case up before it asks, and names the ruling it relies on when it
// does, which the supervisor then applies at once in the CEO's place. The CEO
// overrules it like any answer, and retires a ruling that no longer holds.

const rulingsDir = "rulings"

// MaxRulingMatches is how many rulings a lookup shows, the best first.
const MaxRulingMatches = 5

// RoutineKind is the kind of a question a ruling may settle. Every other
// kind names why a question always waits for the CEO, such as a defect.
const RoutineKind = "routine"

// Ruling is one answer to a goblin's question, kept so the next goblin with
// the same case can rely on it.
type Ruling struct {
	ID string `json:"id"`
	// Kind is RoutineKind or why the question always waits for the CEO,
	// read from the question's words when it was answered.
	Kind       string   `json:"kind"`
	Question   string   `json:"question"`
	Options    []string `json:"options,omitempty"`
	Choice     string   `json:"choice"`
	Reason     string   `json:"reason,omitempty"`
	By         string   `json:"by"`
	QuestionID string   `json:"question_id"`
	Task       string   `json:"task"`
	Project    string   `json:"project,omitempty"`
	// AnsweredAt is when the answer was given, a change of it included.
	AnsweredAt    time.Time `json:"answered_at"`
	RetiredAt     time.Time `json:"retired_at,omitzero"`
	RetiredReason string    `json:"retired_reason,omitempty"`
}

// IsLive reports whether the ruling may still settle a question: it is not
// retired, and its own question was one a ruling may settle.
func (ruling Ruling) IsLive() bool {
	return ruling.RetiredAt.IsZero() && ruling.Kind == RoutineKind
}

// RulingID names the ruling of the question with that id, so a changed
// answer to the same question is the same ruling.
func RulingID(questionID string) string {
	sum := sha256.Sum256([]byte(questionID))
	return "ruling-" + hex.EncodeToString(sum[:])[:12]
}

var rulingIDPattern = regexp.MustCompile(`^ruling-[0-9a-f]{12}$`)

// rulingMarker is the line a goblin's question names its ruling with.
var rulingMarker = regexp.MustCompile(`(?:^|\s)- By ruling (ruling-[0-9a-f]{12}):`)

// RulingLine is the detail line a goblin's question carries when it relies
// on ruling, which its status line and every reader of it then show.
func RulingLine(ruling Ruling) string {
	return fmt.Sprintf("- By ruling %s: %s, as answered on %s to: %s", ruling.ID, ruling.Choice, FormatDate(ruling.AnsweredAt), ruling.Question)
}

// NamedRuling is the ruling id a goblin's question names, or empty.
func NamedRuling(question string) string {
	match := rulingMarker.FindStringSubmatch(question)
	if match == nil {
		return ""
	}
	return match[1]
}

func rulingPath(stateDir, id string) string {
	return filepath.Join(stateDir, rulingsDir, id+".json")
}

// rulingLockName is the lock in the home's state that every writer of a
// ruling holds across its read and its write. It is the rulings' own, not
// the memory catalog's: the board records a ruling while it holds its own
// lock, so it never waits behind a memory sync.
const rulingLockName = ".rulings.lock"

// writingRulings serializes the writers within one process, which the named
// lock lets in again.
var writingRulings sync.Mutex

// lockRulings takes the rulings' lock, waiting out another writer, and
// returns what gives it back.
func lockRulings(stateDir string) (func() error, error) {
	writingRulings.Lock()
	if _, err := lock.AcquireNamedOwnerWithin(stateDir, rulingLockName, os.Getpid(), "rulings", lessonLockWait); err != nil {
		writingRulings.Unlock()
		if errors.Is(err, lock.ErrHeld) {
			return nil, fmt.Errorf("another ruling is still being written, so this one was not: %w", err)
		}
		return nil, fmt.Errorf("the rulings' lock could not be taken, so no ruling was written: %w", err)
	}
	return func() error {
		defer writingRulings.Unlock()
		return lock.ReleaseNamed(stateDir, rulingLockName)
	}, nil
}

func writeRuling(stateDir string, ruling Ruling) error {
	encoded, err := json.MarshalIndent(ruling, "", "  ")
	if err != nil {
		return err
	}
	path := rulingPath(stateDir, ruling.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, append(encoded, '\n'))
}

// RecordRuling keeps ruling, its ID named by its question's. A changed
// answer replaces the choice, the reason and who gave it, and a retired
// ruling stays retired.
func RecordRuling(stateDir string, ruling Ruling) (err error) {
	unlock, err := lockRulings(stateDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	ruling.ID = RulingID(ruling.QuestionID)
	ruling.AnsweredAt = ruling.AnsweredAt.UTC()
	kept, err := ReadRuling(stateDir, ruling.ID)
	switch {
	case err == nil:
		ruling.RetiredAt, ruling.RetiredReason = kept.RetiredAt, kept.RetiredReason
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return writeRuling(stateDir, ruling)
}

// ReadRuling reads one ruling by its id.
func ReadRuling(stateDir, id string) (Ruling, error) {
	if !rulingIDPattern.MatchString(id) {
		return Ruling{}, fmt.Errorf("%q is no ruling id; a ruling id reads ruling-<12 hex digits>", id)
	}
	content, err := fsx.ReadFile(rulingPath(stateDir, id))
	if err != nil {
		return Ruling{}, err
	}
	var ruling Ruling
	if err := json.Unmarshal(content, &ruling); err != nil {
		return Ruling{}, fmt.Errorf("ruling %s: %w", id, err)
	}
	return ruling, nil
}

// Rulings is every ruling kept, the newest answer first.
func Rulings(stateDir string) ([]Ruling, error) {
	paths, err := filepath.Glob(filepath.Join(stateDir, rulingsDir, "ruling-*.json"))
	if err != nil {
		return nil, err
	}
	rulings := make([]Ruling, 0, len(paths))
	for _, path := range paths {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		if !rulingIDPattern.MatchString(id) {
			// A copy of a ruling's file, such as one an editor left, is no
			// ruling and never stops a lookup.
			continue
		}
		ruling, err := ReadRuling(stateDir, id)
		if err != nil {
			return nil, err
		}
		rulings = append(rulings, ruling)
	}
	slices.SortFunc(rulings, func(left, right Ruling) int { return right.AnsweredAt.Compare(left.AnsweredAt) })
	return rulings, nil
}

// MatchRulings is the live rulings whose questions share words with
// question, the best match first and at most MaxRulingMatches, scored the
// way memory recall scores: the question counts as the title.
func MatchRulings(stateDir, question string) ([]Ruling, error) {
	ranked, err := rankRulings(stateDir, question)
	return ranked[:min(len(ranked), MaxRulingMatches)], err
}

// RulingFits reports whether the ruling id is live and its question shares
// words with question, however many rulings match it better: a ruling about
// another case never settles a question whose choices happen to name its
// choice.
func RulingFits(stateDir, id, question string) (bool, error) {
	ranked, err := rankRulings(stateDir, question)
	return slices.ContainsFunc(ranked, func(ruling Ruling) bool { return ruling.ID == id }), err
}

// OwnWords is a goblin's question without the line naming the ruling it
// relies on, which quotes that ruling's question.
func OwnWords(question string) string {
	at := rulingMarker.FindStringIndex(question)
	if at == nil {
		return question
	}
	// The ruling's line ends where the goblin's next detail line starts, on a
	// line of its own or, as the wake queue keeps it, after " - ".
	rest := question[at[1]:]
	end := len(rest)
	for _, boundary := range []string{"\n", " - "} {
		if i := strings.Index(rest, boundary); i >= 0 && i < end {
			end = i
		}
	}
	return question[:at[0]] + rest[end:]
}

// rankRulings is every live ruling whose question shares words with
// question, the best match first and the newest of equal ones.
func rankRulings(stateDir, question string) ([]Ruling, error) {
	rulings, err := Rulings(stateDir)
	if err != nil {
		return nil, err
	}
	rulings = slices.DeleteFunc(rulings, func(ruling Ruling) bool { return !ruling.IsLive() })
	index := &Index{postings: map[string][]posting{}}
	for _, ruling := range rulings {
		// Only the ruling's question tells its case: every ruling taken by
		// default gives the same reason.
		index.Items = append(index.Items, Item{ID: ruling.ID, Title: ruling.Question})
	}
	index.post()
	scores := index.score(Terms(question), func(int) bool { return true })
	var matches []int
	for position := range scores {
		matches = append(matches, position)
	}
	slices.SortFunc(matches, func(left, right int) int {
		if compared := cmp.Compare(scores[right], scores[left]); compared != 0 {
			return compared
		}
		return left - right
	})
	found := make([]Ruling, 0, len(matches))
	for _, position := range matches {
		found = append(found, rulings[position])
	}
	return found, nil
}

// RetireRuling ends a ruling so it settles no question again, with why.
func RetireRuling(stateDir, id, reason string, now time.Time) (err error) {
	if strings.TrimSpace(reason) == "" {
		return errors.New("a retirement says why")
	}
	unlock, err := lockRulings(stateDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	ruling, err := ReadRuling(stateDir, id)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no ruling %s is kept", id)
	}
	if err != nil {
		return err
	}
	if !ruling.RetiredAt.IsZero() {
		return fmt.Errorf("ruling %s was already retired on %s", id, FormatDate(ruling.RetiredAt))
	}
	ruling.RetiredAt, ruling.RetiredReason = now.UTC(), strings.TrimSpace(reason)
	return writeRuling(stateDir, ruling)
}
