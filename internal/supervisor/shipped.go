package supervisor

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/train"
)

// A shipped card tells the Overlord, in plain words, that a landing is live:
// one for each merge train that landed and each pull request merged on its
// own. It needs no answer, so Got it closes it to History, and it raises no
// alert, since alerts are for what waits on him. The supervisor fills it from
// GitHub (shipped_watch.go).

// shippedSeenFor is how long a card he closed is kept before it is dropped.
const shippedSeenFor = 30 * 24 * time.Hour

// *githubapi.Client is what the card reads GitHub through.
var _ shipped.Getter = (*githubapi.Client)(nil)

// ShippedChange is one pull request on a shipped card.
type ShippedChange struct {
	// Line is the plain line: the pull request body's For you line, else the
	// cleaned title.
	Line string `json:"line"`
	// Behind says it is a change to tests, docs or tooling, which the card
	// counts in one Behind the scenes line.
	Behind bool   `json:"behind"`
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Shipped is a landing as the Command Center's shipped card shows it. A card
// is pending while the supervisor reads what GitHub holds of it, and the board
// is sent it only once it is open.
type Shipped struct {
	// ID is train:<train id>, pr:<owner/repo>#<number>, or for the card that
	// follows another, live:<that card's id>. Identity is unique to the card,
	// so a clear names the card it was made for.
	ID         string          `json:"id"`
	Identity   string          `json:"identity"`
	Repository string          `json:"repository"`
	Project    string          `json:"project"`
	Train      string          `json:"train,omitempty"`
	Commit     string          `json:"commit,omitempty"`
	Changes    []ShippedChange `json:"changes"`
	Kind       string          `json:"kind"`
	Live       string          `json:"live"`
	Title      string          `json:"title"`
	Status     string          `json:"status"`
	Tone       string          `json:"tone"`
	Why        string          `json:"why,omitempty"`
	// Address is where the change is live, which the card links to only
	// while Live is live.
	Address string   `json:"address,omitempty"`
	Details []string `json:"details,omitempty"`
	// Follows is the card a follow card follows.
	Follows   string     `json:"follows,omitempty"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	SeenAt    *time.Time `json:"seen_at,omitempty"`
	// The rest is the watcher's, and the board is never sent it: Checked is
	// when the card was last read, Version the build of Code Goblins last
	// compared with an install card, and MergePR the pull request whose merge
	// commit holds the landing, which a train's own pull request names.
	Checked time.Time `json:"checked,omitzero"`
	Version string    `json:"version,omitempty"`
	MergePR string    `json:"merge_pr,omitempty"`
}

func (c Shipped) isOpen() bool { return c.State == "open" }

func (c Shipped) closedAt() time.Time { return *cmp.Or(c.SeenAt, &c.UpdatedAt) }

func (c Shipped) clone() Shipped {
	c.Changes, c.Details = slices.Clone(c.Changes), slices.Clone(c.Details)
	if c.SeenAt != nil {
		seen := *c.SeenAt
		c.SeenAt = &seen
	}
	return c
}

// words puts the card into plain words from what it holds, with the deploy
// the words name: its environment and page.
func (c *Shipped) words(environment, page string) {
	changes := make([]shipped.Change, len(c.Changes))
	for i, change := range c.Changes {
		changes[i] = shipped.Change{Line: change.Line, Behind: change.Behind, Number: change.Number}
	}
	words := shipped.Describe(shipped.Card{Project: c.Project, Kind: c.Kind, Live: c.Live, IsFollow: c.Follows != "", Changes: changes, Address: c.Address, Version: c.Version, Train: c.Train, Commit: c.Commit, Environment: environment, Page: page})
	c.Title, c.Status, c.Tone, c.Why, c.Details = words.Title, words.Status, words.Tone, words.Why, words.Details
}

// newShipped is a card for repository's landing that waits to be filled, made
// at now.
func newShipped(id, repository string, now time.Time) Shipped {
	return Shipped{ID: id, Identity: shippedIdentity(now), Repository: repository, Project: shipped.ProjectName(repository), State: "pending", CreatedAt: now, UpdatedAt: now}
}

// shippedIdentity is the identity of a card made at now.
func shippedIdentity(now time.Time) string { return strconv.FormatInt(now.UnixNano(), 10) }

// recordTrainLanding adds car, which a merge train landed, to its train's
// pending card, made when the train has none, and says whether it changed
// anything. A car its train's cards already hold changes nothing. A train
// that lands its cars in several runs makes a card for each run whose card
// opened before the next run landed, so a card he saw never changes. A
// pending card's merge commit is that of the last run's pull request, which
// holds the runs before it.
func (s *Store) recordTrainLanding(landed train.Train, car train.Car, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change := ShippedChange{Line: car.Title, Number: car.Number, URL: car.URL}
	mergePR := cmp.Or(landed.PR, car.URL)
	var runs []int
	for i, card := range s.db.Shipped {
		if card.Train == landed.ID && card.Follows == "" {
			runs = append(runs, i)
		}
	}
	if slices.ContainsFunc(runs, func(i int) bool {
		return slices.ContainsFunc(s.db.Shipped[i].Changes, func(held ShippedChange) bool { return held.Number == car.Number })
	}) {
		return false, nil
	}
	if i := slices.IndexFunc(runs, func(i int) bool { return s.db.Shipped[i].State == "pending" }); i >= 0 {
		card := &s.db.Shipped[runs[i]]
		card.Changes, card.MergePR, card.UpdatedAt = append(card.Changes, change), mergePR, now
		return true, s.save()
	}
	// A seen card that was dropped leaves its name free, so the name counts
	// on until it is.
	id := "train:" + landed.ID
	for run := len(runs) + 1; slices.ContainsFunc(s.db.Shipped, func(held Shipped) bool { return held.ID == id }); run++ {
		id = fmt.Sprintf("train:%s/%d", landed.ID, run)
	}
	card := newShipped(id, landed.Repository, now)
	card.Train, card.Changes, card.MergePR = landed.ID, []ShippedChange{change}, mergePR
	s.db.Shipped = append(s.db.Shipped, card)
	return true, s.save()
}

// recordLanding makes a pending card of a pull request merged on its own, and
// says whether it was new.
func (s *Store) recordLanding(landing shipped.Landing, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("pr:%s#%d", landing.Repository, landing.Number)
	if slices.ContainsFunc(s.db.Shipped, func(card Shipped) bool { return card.ID == id }) {
		return false, nil
	}
	card := newShipped(id, landing.Repository, now)
	card.Changes, card.MergePR = []ShippedChange{{Line: landing.Title, Number: landing.Number, URL: landing.URL}}, landing.URL
	s.db.Shipped = append(s.db.Shipped, card)
	return true, s.save()
}

// updateShipped changes the card named id, when change says it did, and saves
// it. A card that is gone is left gone.
func (s *Store) updateShipped(id string, change func(*Shipped) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Shipped, func(card Shipped) bool { return card.ID == id })
	if i < 0 || !change(&s.db.Shipped[i]) {
		return false, nil
	}
	return true, s.save()
}

// addFollow adds card, the one that follows another, unless one with its id
// is there.
func (s *Store) addFollow(card Shipped) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.db.Shipped, func(held Shipped) bool { return held.ID == card.ID }) {
		return false, nil
	}
	s.db.Shipped = append(s.db.Shipped, card)
	return true, s.save()
}

// dropOldShipped forgets the cards he closed more than shippedSeenFor before
// now.
func (s *Store) dropOldShipped(now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := slices.DeleteFunc(slices.Clone(s.db.Shipped), func(card Shipped) bool {
		return card.State == "seen" && now.Sub(card.closedAt()) >= shippedSeenFor
	})
	if len(kept) == len(s.db.Shipped) {
		return false, nil
	}
	s.db.Shipped = kept
	return true, s.save()
}

// recordShippedLanding is what a merge train's landing of car makes of it.
// The slow part, reading GitHub, waits for the next fleet poll.
func (s *Service) recordShippedLanding(landed train.Train, car train.Car) {
	isNew, err := s.Store.recordTrainLanding(landed, car, time.Now().UTC())
	if err != nil {
		s.publish(fmt.Errorf("shipped card: record the landing of %s by train %s: %w", car.URL, landed.ID, err))
		return
	}
	if isNew {
		s.notify()
	}
}

var errNoMergeCommit = errors.New("GitHub names no merge commit for it yet")
