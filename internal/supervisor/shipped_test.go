package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/release"
	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/shipped/shippedtest"
	"github.com/fpresta0607/code-goblins/internal/train"
)

const shippedCommit = "c0ffee0123456789abcdef"

// shippedService is a service with an empty store, which has no GitHub, so a
// test reads GitHub through the fake it passes the watch.
func shippedService(t *testing.T) *Service {
	t.Helper()
	store, _ := testStore(t)
	return &Service{Store: store}
}

// landCars tells the train engine each car landed, as a train's landing does.
func landCars(s *Service, landed train.Train, cars ...train.Car) {
	engine := s.trainEngine(nil, nil, landed.Repository)
	for _, car := range cars {
		car.State = train.CarLanded
		engine.Landed(context.Background(), landed, car)
	}
}

func pullOf(number int) string {
	return "https://github.com/o/site/pull/" + strconv.Itoa(number)
}

func shippedCar(number int, title string) train.Car {
	return train.Car{Number: number, URL: pullOf(number), Title: title}
}

// siteGitHub answers what GitHub holds of three landed pull requests, the
// train's own pull request 50 merged at shippedCommit, and a Vercel-style
// deploy of that commit that went live.
func siteGitHub() *shippedtest.GitHub {
	return &shippedtest.GitHub{Answers: map[string]any{
		"repos/o/site/pulls/11":                         map[string]any{"title": "feat(board): add a key row", "body": "## Summary\nx\n\n## For you\nOn a phone each terminal has a row of keys.\n"},
		"repos/o/site/pulls/12":                         map[string]any{"title": "fix(ui): center the copied pill (#3343)", "body": "no heading"},
		"repos/o/site/pulls/13":                         map[string]any{"title": "test(train): pin a case", "body": ""},
		"repos/o/site/pulls/50":                         map[string]any{"title": "Merge train", "body": "", "merge_commit_sha": shippedCommit},
		"repos/o/site/deployments?sha=" + shippedCommit: []any{map[string]any{"id": 5, "sha": shippedCommit, "ref": "main", "environment": "Production", "created_at": time.Now()}},
		"repos/o/site/deployments/5/statuses":           []any{map[string]any{"state": "success", "environment_url": "https://site-abc.vercel.app", "log_url": "https://github.com/o/site/actions/runs/9"}},
		"repos/o/site":                                  map[string]any{"homepage": "https://precisiondocs.ai"},
	}}
}

func watchedAt(t *testing.T, s *Service, github *shippedtest.GitHub, installed string, now time.Time) {
	t.Helper()
	if err := s.watchShippedWith(context.Background(), github, installed, now); err != nil {
		t.Fatalf("watch = %v, want none", err)
	}
}

func shippedAfter(s *Service) []Shipped { return s.Store.Snapshot().Shipped }

func TestALandedTrainMakesOneCardNamingItsProjectAndItsChangesInPlainWords(t *testing.T) {
	// Arrange: a train of three cars, one reported twice, deploys on merge and
	// its deploy of the merge commit succeeded.
	s := shippedService(t)
	landed := train.Train{ID: "site-1", Repository: "o/site", PR: pullOf(50), Base: "main"}
	revision := s.Revision()

	// Act
	landCars(s, landed, shippedCar(11, "feat(board): add a key row"), shippedCar(11, "feat(board): add a key row"), shippedCar(12, "fix(ui): center the copied pill (#3343)"), shippedCar(13, "test(train): pin a case"))
	pending := shippedAfter(s)
	watchedAt(t, s, siteGitHub(), "", time.Now())
	cards := shippedAfter(s)

	// Assert
	if len(pending) != 1 || pending[0].State != "pending" {
		t.Fatalf("after the landing the store holds %+v, want one pending card", pending)
	}
	if s.Revision() == revision {
		t.Error("the landing did not notify the board")
	}
	if len(cards) != 1 {
		t.Fatalf("cards = %+v, want exactly one", cards)
	}
	card := cards[0]
	want := []ShippedChange{
		{Line: "On a phone each terminal has a row of keys.", Number: 11, URL: pullOf(11)},
		{Line: "Center the copied pill", Number: 12, URL: pullOf(12)},
		{Line: "Pin a case", Behind: true, Number: 13, URL: pullOf(13)},
	}
	if card.ID != "train:site-1" || card.Project != "Site" || card.Repository != "o/site" || card.Train != "site-1" || card.Commit != shippedCommit || card.State != "open" || card.Identity == "" {
		t.Errorf("card = %+v, want train:site-1 of Site, open, with its commit and an identity", card)
	}
	if !slices.Equal(card.Changes, want) {
		t.Errorf("changes = %+v, want %+v", card.Changes, want)
	}
	if card.Kind != "on-merge" || card.Live != "live" || card.Status != "Live at precisiondocs.ai" || card.Tone != "on" || card.Address != "https://precisiondocs.ai" || card.Title != "3 changes are live on Site" {
		t.Errorf("words = %q %q %q %q %q, want live at precisiondocs.ai", card.Title, card.Status, card.Tone, card.Address, card.Kind)
	}
	if len(card.Details) == 0 || card.Details[0] != "Merge train site-1, merge commit c0ffee0" {
		t.Errorf("details = %q, want the train and its merge commit first", card.Details)
	}
}

func TestAChangeMergedButNotLiveSaysSo(t *testing.T) {
	notDeployed := func(listed ...any) map[string]any {
		return map[string]any{
			"repos/o/site/pulls/11":                         map[string]any{"title": "fix: a thing", "body": "", "merge_commit_sha": shippedCommit},
			"repos/o/site/deployments?sha=" + shippedCommit: []any{},
			"repos/o/site/deployments?per_page=30":          listed,
		}
	}
	installers := map[string]any{"id": 4, "sha": "aaa", "ref": "main", "environment": "installers", "created_at": time.Now().Add(-48 * time.Hour)}
	for _, test := range []struct {
		name       string
		repository string
		answers    map[string]any
		wantKind   string
		wantLive   string
		wantStatus string
		wantTone   string
		wantWhy    string
	}{
		{"a project that goes live by a later deploy", "o/site", notDeployed(installers), "later", "not-live", "Not live yet", "wait", "It goes live by a deploy step of its own. A card follows when it does."},
		{"code goblins waits on an install", release.Repository, notDeployed(), "install", "not-live", "Not on your PC yet", "wait", "It reaches your PC with the next Code Goblins update. A card follows when it is installed."},
		{"a project whose deploys the fleet cannot see", "o/site", notDeployed(), "unseen", "merged", "Merged", "off", "The fleet cannot see when this project goes live."},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s := shippedService(t)
			github := &shippedtest.GitHub{Answers: map[string]any{}}
			for path, answer := range test.answers {
				github.Set(strings.Replace(path, "o/site", test.repository, 1), answer)
			}
			car := train.Car{Number: 11, URL: "https://github.com/" + test.repository + "/pull/11", Title: "fix: a thing"}

			// Act
			landCars(s, train.Train{ID: "t-1", Repository: test.repository, Base: "main"}, car)
			watchedAt(t, s, github, "", time.Now())
			cards := shippedAfter(s)

			// Assert
			if len(cards) != 1 {
				t.Fatalf("cards = %+v, want one", cards)
			}
			if got := cards[0]; got.Kind != test.wantKind || got.Live != test.wantLive || got.Status != test.wantStatus || got.Tone != test.wantTone || got.Why != test.wantWhy || got.Address != "" || got.State != "open" {
				t.Errorf("card = %q %q %q %q %q, want %q %q %q %q %q", got.Kind, got.Live, got.Status, got.Tone, got.Why, test.wantKind, test.wantLive, test.wantStatus, test.wantTone, test.wantWhy)
			}
		})
	}
}

func TestALaterDeployOfANewerCommitThatHoldsAChangeMakesItsOwnFollowCard(t *testing.T) {
	// Arrange: a change merged and waiting on a later deploy step.
	s := shippedService(t)
	const newer = "feedface99999999"
	github := &shippedtest.GitHub{Answers: map[string]any{
		"repos/o/site/pulls/11":                         map[string]any{"title": "fix: a thing", "body": "", "merge_commit_sha": shippedCommit},
		"repos/o/site/deployments?sha=" + shippedCommit: []any{},
		"repos/o/site/deployments?per_page=30":          []any{map[string]any{"id": 4, "sha": "aaa", "ref": "main", "environment": "installers", "created_at": time.Now().Add(-48 * time.Hour)}},
	}}
	landCars(s, train.Train{ID: "t-1", Repository: "o/site", Base: "main"}, shippedCar(11, "fix: a thing"))
	start := time.Now()
	watchedAt(t, s, github, "", start)

	// Act: the installers deploy of a newer commit that holds it succeeds.
	github.Set("repos/o/site/deployments?per_page=30", []any{map[string]any{"id": 8, "sha": newer, "ref": "main", "environment": "installers", "created_at": start.Add(time.Minute)}})
	github.Set("repos/o/site/deployments/8/statuses", []any{map[string]any{"state": "success", "environment_url": "https://site.example/app"}})
	github.Set("repos/o/site/compare/"+shippedCommit+"..."+newer, map[string]any{"status": "ahead"})
	github.Set("repos/o/site", map[string]any{"homepage": ""})
	watchedAt(t, s, github, "", start.Add(11*time.Minute))
	watchedAt(t, s, github, "", start.Add(22*time.Minute))
	cards := shippedAfter(s)

	// Assert
	if len(cards) != 2 {
		t.Fatalf("cards = %+v, want the original and one follow card", cards)
	}
	original, follow := cards[0], cards[1]
	if original.ID != "train:t-1" || original.Live != "not-live" || original.Status != "Not live yet" {
		t.Errorf("original = %q %q %q, want it left as it was", original.ID, original.Live, original.Status)
	}
	if follow.ID != "live:train:t-1" || follow.Follows != "train:t-1" || follow.Live != "live" || follow.Status != "Live at site.example" || follow.Address != "https://site.example/app" || follow.State != "open" || follow.Identity == original.Identity || follow.Title != "A thing" {
		t.Errorf("follow = %+v, want a live card of its own that follows the original", follow)
	}
}

func TestAnInstalledVersionThatHoldsTheMergeMakesTheInstallFollowCard(t *testing.T) {
	// Arrange: a change to Code Goblins, merged and not installed.
	s := shippedService(t)
	repository := release.Repository
	github := &shippedtest.GitHub{Answers: map[string]any{
		"repos/" + repository + "/pulls/11":                         map[string]any{"title": "fix: a thing", "body": "## For you\nThe window opens inside your screen.", "merge_commit_sha": shippedCommit},
		"repos/" + repository + "/deployments?sha=" + shippedCommit: []any{},
	}}
	landCars(s, train.Train{ID: "t-1", Repository: repository, Base: "main"}, train.Car{Number: 11, URL: "https://github.com/" + repository + "/pull/11", Title: "fix: a thing"})
	start := time.Now()
	watchedAt(t, s, github, "0.5.22", start)
	github.Set("repos/"+repository+"/compare/"+shippedCommit+"...v0.5.22", map[string]any{"status": "behind"})
	watchedAt(t, s, github, "0.5.22", start.Add(3*time.Minute))
	beforeInstall := len(shippedAfter(s))

	// Act: the update installs 0.5.23, which holds the merge.
	github.Set("repos/"+repository+"/compare/"+shippedCommit+"...v0.5.23", map[string]any{"status": "ahead"})
	watchedAt(t, s, github, "0.5.23", start.Add(6*time.Minute))
	watchedAt(t, s, github, "0.5.23", start.Add(9*time.Minute))
	cards := shippedAfter(s)

	// Assert
	if beforeInstall != 1 || len(cards) != 2 {
		t.Fatalf("cards before %d and after the install %d, want 1 then 2", beforeInstall, len(cards))
	}
	original, follow := cards[0], cards[1]
	if original.Status != "Not on your PC yet" || original.Version != "0.5.23" {
		t.Errorf("original = %q (version %q), want it left not on your PC and the version recorded", original.Status, original.Version)
	}
	if follow.ID != "live:train:t-1" || follow.Kind != "install" || follow.Live != "live" || follow.Status != "Live with Code Goblins 0.5.23" || follow.Tone != "on" || follow.Title != "The window opens inside your screen" || follow.Follows != "train:t-1" {
		t.Errorf("follow = %q %q %q %q %q, want the install follow card", follow.ID, follow.Kind, follow.Live, follow.Status, follow.Title)
	}
}

func TestATrainThatDidNotLandMakesNoCard(t *testing.T) {
	// Arrange: a train record that stopped with its car the culprit, so its
	// engine never called Landed.
	s := shippedService(t)
	stopped := train.Train{Schema: train.Schema, ID: "site-2", Repository: "o/site", Base: "main", State: train.StateStopped, Finished: time.Now(), Cars: []train.Car{{Number: 11, URL: pullOf(11), State: train.CarCulprit}}}
	data, err := json.Marshal(stopped)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(train.Dir(s.Store.Home.State), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(train.Dir(s.Store.Home.State), stopped.ID+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	keepErr := s.keepTrains(time.Now())
	watchedAt(t, s, siteGitHub(), "", time.Now())

	// Assert
	if cards := shippedAfter(s); keepErr != nil || len(cards) != 0 {
		t.Errorf("cards = %+v (%v), want none for a train that landed nothing", cards, keepErr)
	}
}

func TestAPullRequestMergedOnItsOwnMakesACardFromTheInbox(t *testing.T) {
	// Arrange: goblins pr merge filed the landing.
	s := shippedService(t)
	if err := shipped.WriteLanding(s.Store.Home.State, shipped.Landing{Repository: "o/site", Number: 12, URL: pullOf(12), Title: "fix(ui): center the copied pill (#3343)"}); err != nil {
		t.Fatal(err)
	}
	github := siteGitHub()
	github.Set("repos/o/site/pulls/12", map[string]any{"title": "fix(ui): center the copied pill (#3343)", "body": "", "merge_commit_sha": shippedCommit})

	// Act
	if err := s.takeShippedInbox(time.Now()); err != nil {
		t.Fatalf("taking the inbox = %v, want none", err)
	}
	watchedAt(t, s, github, "", time.Now())
	cards := shippedAfter(s)
	left, readErr := shipped.ReadInbox(s.Store.Home.State)

	// Assert
	if len(cards) != 1 || cards[0].ID != "pr:o/site#12" || cards[0].Title != "Center the copied pill" || cards[0].Status != "Live at precisiondocs.ai" || cards[0].Train != "" {
		t.Fatalf("cards = %+v, want the one pull request's live card", cards)
	}
	if readErr != nil || len(left) != 0 {
		t.Errorf("inbox still holds %+v (%v), want its landing taken", left, readErr)
	}
}

func TestAnUnreadableLandingIsReportedOnceAndTakenOutOfTheInbox(t *testing.T) {
	// Arrange
	s := shippedService(t)
	broken := filepath.Join(shipped.Inbox(s.Store.Home.State), "broken.json")
	if err := os.MkdirAll(filepath.Dir(broken), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act: the fleet poll holds back a read of GitHub until it failed
	// failingPasses times, but the file is gone after the first poll, so it is
	// told at once.
	w := &fleetWakes{}
	first := s.watchShipped(context.Background(), w, time.Now())
	second := s.watchShipped(context.Background(), w, time.Now())

	// Assert
	if first == nil || !strings.Contains(first.Error(), "broken.json") || second != nil {
		t.Errorf("first = %v, second = %v, want the file named once and then nothing", first, second)
	}
}

func TestATrainThatGoblinsPRTrainLandedMakesItsCardFromTheInbox(t *testing.T) {
	// Arrange: goblins pr train landed two cars in its own process.
	s := shippedService(t)
	for _, number := range []int{11, 12} {
		landing := shipped.Landing{Repository: "o/site", Number: number, URL: pullOf(number), Title: "a title", Train: "site-1", TrainPR: pullOf(50)}
		if err := shipped.WriteLanding(s.Store.Home.State, landing); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	if err := s.takeShippedInbox(time.Now()); err != nil {
		t.Fatalf("taking the inbox = %v, want none", err)
	}
	watchedAt(t, s, siteGitHub(), "", time.Now())
	cards := shippedAfter(s)

	// Assert
	if len(cards) != 1 || cards[0].ID != "train:site-1" || cards[0].Train != "site-1" || len(cards[0].Changes) != 2 || cards[0].Commit != shippedCommit || cards[0].State != "open" {
		t.Fatalf("cards = %+v, want the train's one open card holding both cars at its pull request's merge commit", cards)
	}
}

func TestACarATrainLandsAfterItsCardOpenedMakesACardOfItsOwn(t *testing.T) {
	// Arrange: the train's first run landed #11 and he saw its card. A later
	// run, by pull request 51, lands #12.
	s := shippedService(t)
	github := siteGitHub()
	github.Set("repos/o/site/pulls/51", map[string]any{"title": "Merge train", "body": "", "merge_commit_sha": shippedCommit})
	firstRun := train.Train{ID: "site-1", Repository: "o/site", PR: pullOf(50), Base: "main"}
	landCars(s, firstRun, shippedCar(11, "feat(board): add a key row"))
	start := time.Now()
	watchedAt(t, s, github, "", start)
	seen := shippedAfter(s)[0]
	if _, err := s.Store.Queue(Action{ID: "clear", Kind: "shipped_clear", ShippedID: seen.ID, Generation: seen.Identity}); err != nil {
		t.Fatal(err)
	}
	laterRun := firstRun
	laterRun.PR = pullOf(51)

	// Act
	landCars(s, laterRun, shippedCar(12, "fix(ui): center the copied pill (#3343)"))
	watchedAt(t, s, github, "", start.Add(time.Minute))
	cards := shippedAfter(s)

	// Assert
	if len(cards) != 2 {
		t.Fatalf("cards = %+v, want the seen card and one for the later run", cards)
	}
	if cards[0].ID != seen.ID || cards[0].Identity != seen.Identity || cards[0].State != "seen" || len(cards[0].Changes) != 1 {
		t.Errorf("first card = %+v, want it left as he saw it", cards[0])
	}
	later := cards[1]
	if later.ID == seen.ID || later.Identity == seen.Identity || later.Train != "site-1" || later.State != "open" || len(later.Changes) != 1 || later.Changes[0].Number != 12 || later.Title != "Center the copied pill" {
		t.Errorf("later card = %+v, want an open card of its own holding #12", later)
	}
}

func TestACardWhoseReadsFailStaysPendingThenOpensAsUnseenAfterAnHour(t *testing.T) {
	// Arrange
	s := shippedService(t)
	refused := errors.New("GitHub answered 502")
	github := &shippedtest.GitHub{Failing: map[string]error{"repos/o/site/pulls/11": refused}}
	landCars(s, train.Train{ID: "t-1", Repository: "o/site", Base: "main"}, shippedCar(11, "fix(ui): center the copied pill"))
	made := shippedAfter(s)[0].CreatedAt

	// Act
	soon := s.watchShippedWith(context.Background(), github, "", made.Add(5*time.Minute))
	stillPending := shippedAfter(s)[0]
	late := s.watchShippedWith(context.Background(), github, "", made.Add(61*time.Minute))
	opened := shippedAfter(s)[0]

	// Assert
	if !errors.Is(soon, refused) || stillPending.State != "pending" {
		t.Errorf("after 5 minutes: %v, state %s, want the refusal reported and the card pending", soon, stillPending.State)
	}
	if late != nil && !errors.Is(late, refused) {
		t.Errorf("after an hour: %v", late)
	}
	if opened.State != "open" || opened.Kind != "unseen" || opened.Live != "merged" || opened.Status != "Merged" || opened.Title != "Center the copied pill" {
		t.Errorf("after an hour the card = %q %q %q %q %q, want it open as unseen with the cleaned title", opened.State, opened.Kind, opened.Live, opened.Status, opened.Title)
	}
}

func TestANotLiveCardIsReadAtMostEveryTenMinutesAndNoMoreAfterFourteenDays(t *testing.T) {
	// Arrange: a card that is not live yet.
	s := shippedService(t)
	github := &shippedtest.GitHub{Answers: map[string]any{
		"repos/o/site/pulls/11":                         map[string]any{"title": "fix: a thing", "body": "", "merge_commit_sha": shippedCommit},
		"repos/o/site/deployments?sha=" + shippedCommit: []any{},
		"repos/o/site/deployments?per_page=30":          []any{map[string]any{"id": 4, "sha": "aaa", "ref": "main", "environment": "installers", "created_at": time.Now().Add(-48 * time.Hour)}},
	}}
	landCars(s, train.Train{ID: "t-1", Repository: "o/site", Base: "main"}, shippedCar(11, "fix: a thing"))
	start := shippedAfter(s)[0].CreatedAt
	watchedAt(t, s, github, "", start)
	reads := func() int { return len(github.Asked()) }
	afterFill := reads()

	// Act
	watchedAt(t, s, github, "", start.Add(9*time.Minute))
	withinTenMinutes := reads()
	watchedAt(t, s, github, "", start.Add(10*time.Minute+time.Second))
	afterTenMinutes := reads()
	watchedAt(t, s, github, "", start.Add(14*24*time.Hour+time.Minute))
	afterFourteenDays := reads()

	// Assert
	if withinTenMinutes != afterFill {
		t.Errorf("a watch nine minutes on read GitHub %d more times, want none", withinTenMinutes-afterFill)
	}
	if afterTenMinutes == withinTenMinutes {
		t.Error("a watch after ten minutes read nothing, want the card read again")
	}
	if afterFourteenDays != afterTenMinutes {
		t.Errorf("a watch after fourteen days read GitHub %d more times, want none", afterFourteenDays-afterTenMinutes)
	}
}

func TestSeenCardsOlderThanThirtyDaysAreDropped(t *testing.T) {
	// Arrange
	s := shippedService(t)
	now := time.Now().UTC()
	old, recent := now.Add(-31*24*time.Hour), now.Add(-29*24*time.Hour)
	s.Store.mu.Lock()
	s.Store.db.Shipped = []Shipped{
		{ID: "a", Identity: "1", State: "seen", SeenAt: &old, CreatedAt: old},
		{ID: "b", Identity: "2", State: "seen", SeenAt: &recent, CreatedAt: old},
		{ID: "c", Identity: "3", State: "open", Live: "merged", Kind: "unseen", CreatedAt: old},
	}
	err := s.Store.save()
	s.Store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// Act
	watchedAt(t, s, &shippedtest.GitHub{}, "", now)

	// Assert
	var ids []string
	for _, card := range shippedAfter(s) {
		ids = append(ids, card.ID)
	}
	if !slices.Equal(ids, []string{"b", "c"}) {
		t.Errorf("cards kept = %q, want b and c", ids)
	}
}

func TestShippedClearClosesTheCardAndRefusesAStaleIdentity(t *testing.T) {
	// Arrange
	s := shippedService(t)
	landCars(s, train.Train{ID: "t-1", Repository: "o/site", PR: pullOf(50), Base: "main"}, shippedCar(11, "fix(ui): center the copied pill"))
	watchedAt(t, s, siteGitHub(), "", time.Now())
	card := shippedAfter(s)[0]
	clear := func(id, generation string) Action {
		return Action{ID: "clear-" + generation, Kind: "shipped_clear", ShippedID: id, Generation: generation}
	}

	// Act
	_, staleErr := s.Store.Queue(clear(card.ID, "stale"))
	_, unknownErr := s.Store.Queue(clear("train:nothing", card.Identity))
	untouched := shippedAfter(s)[0]
	queued, clearErr := s.Store.Queue(clear(card.ID, card.Identity))
	closed := shippedAfter(s)[0]
	_, againErr := s.Store.Queue(clear(card.ID, card.Identity+"-again"))
	evaluation, executeErr := s.execute(context.Background(), queued)

	// Assert
	if staleErr == nil || unknownErr == nil || untouched.State != "open" {
		t.Errorf("stale clear = %v, unknown clear = %v, card %s, want both refused and the card still open", staleErr, unknownErr, untouched.State)
	}
	if clearErr != nil || queued.Status != "queued" || closed.State != "seen" || closed.SeenAt == nil {
		t.Errorf("clear = %v (%s), card %s seen at %v, want it closed at once", clearErr, queued.Status, closed.State, closed.SeenAt)
	}
	if againErr == nil {
		t.Error("a second clear of a seen card was taken, want it refused")
	}
	if executeErr != nil || evaluation.Reason != "Got it." {
		t.Errorf("execute = %+v (%v), want Got it.", evaluation, executeErr)
	}
}

func TestAClearNeedsOnlyTheShippedIDAndTheIdentity(t *testing.T) {
	for _, test := range []struct {
		name   string
		action Action
	}{
		{"no card named", Action{ID: "c1", Kind: "shipped_clear", Generation: "x"}},
		{"a card named by another kind of action", Action{ID: "c2", Kind: "review_clear", ShippedID: "train:t-1", ReviewID: "r", Generation: "x"}},
		{"text with it", Action{ID: "c3", Kind: "shipped_clear", ShippedID: "train:t-1", Generation: "x", Text: "words"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := shippedService(t)
			if _, err := s.Store.Queue(test.action); err == nil {
				t.Errorf("Queue(%+v) = nil, want a refusal", test.action)
			}
		})
	}
}

func TestThePendingCardIsNeverSentAndTheWatcherKeepsItsNotesToItself(t *testing.T) {
	// Arrange
	now := time.Now().UTC()
	hourAgo, twoHoursAgo, old := now.Add(-time.Hour+time.Minute), now.Add(-2*time.Hour), now.Add(-72*time.Hour)
	d := Database{Shipped: []Shipped{
		{ID: "pending", Identity: "1", State: "pending"},
		{ID: "open", Identity: "2", State: "open", Checked: now, Version: "0.5.23", MergePR: "https://github.com/o/r/pull/1", CreatedAt: old},
		{ID: "recent", Identity: "3", State: "seen", SeenAt: &hourAgo, CreatedAt: old},
		{ID: "older", Identity: "4", State: "seen", SeenAt: &twoHoursAgo, CreatedAt: old},
	}}

	// Act
	board := boardItems(d)
	sent := recentItems(board, now)
	listed := history(board)

	// Assert
	var sentIDs, historyIDs []string
	for _, card := range sent.Shipped {
		sentIDs = append(sentIDs, card.ID)
	}
	for _, card := range listed.Shipped {
		historyIDs = append(historyIDs, card.ID)
	}
	if len(board.Shipped) != 3 {
		t.Errorf("board holds %d cards, want the pending one left out", len(board.Shipped))
	}
	if open := board.Shipped[0]; !open.Checked.IsZero() || open.Version != "" || open.MergePR != "" {
		t.Errorf("open card = %+v, want its bookkeeping blanked", open)
	}
	if !slices.Equal(sentIDs, []string{"open", "recent"}) {
		t.Errorf("sent = %q, want the open card and the one seen an hour ago", sentIDs)
	}
	if !slices.Equal(historyIDs, []string{"recent", "older"}) || sent.HistoryCount != 2 {
		t.Errorf("history = %q with count %d, want both seen cards", historyIDs, sent.HistoryCount)
	}
}

func TestShippedCardsAreSentAsTheBoardReadsThem(t *testing.T) {
	// Arrange
	seen := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)
	card := Shipped{ID: "train:t-1", Identity: "42", Repository: "o/site", Project: "Site", Changes: []ShippedChange{{Line: "A.", Behind: true, Number: 1, URL: "u"}}, Kind: "on-merge", Live: "live", Title: "T", Status: "S", Tone: "on", State: "seen", SeenAt: &seen}

	// Act
	data, err := json.Marshal(Items{Shipped: []Shipped{card}})
	var read struct {
		Shipped []map[string]any `json:"shipped"`
	}
	readErr := json.Unmarshal(data, &read)

	// Assert
	if err != nil || readErr != nil || len(read.Shipped) != 1 {
		t.Fatalf("items JSON = %s (%v, %v), want a shipped list", data, err, readErr)
	}
	for _, key := range []string{"id", "identity", "repository", "project", "changes", "kind", "live", "title", "status", "tone", "state", "created_at", "updated_at", "seen_at"} {
		if _, isThere := read.Shipped[0][key]; !isThere {
			t.Errorf("shipped JSON has no %q: %s", key, data)
		}
	}
	for _, key := range []string{"checked", "version", "merge_pr", "why", "address", "details", "follows", "train", "commit"} {
		if _, isThere := read.Shipped[0][key]; isThere {
			t.Errorf("shipped JSON carries %q while it is empty: %s", key, data)
		}
	}
	if change := read.Shipped[0]["changes"].([]any)[0].(map[string]any); change["line"] != "A." || change["behind"] != true || change["number"] != float64(1) || change["url"] != "u" {
		t.Errorf("change JSON = %v", change)
	}
}
