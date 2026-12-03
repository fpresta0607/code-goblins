package supervisor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/tickets"
)

// filedRoot is one filing a stub FileRoot was asked for.
type filedRoot struct {
	project string
	root    tickets.Root
}

// filingBoard is a service whose FileRoot sends every filing it is asked
// for to the channel it returns, and answers with refused. It waits out the
// filings it was asked for before its folder goes, since a refused one
// writes its wake there after the test saw it (#2965).
func filingBoard(t *testing.T, refused error) (*Service, chan filedRoot) {
	t.Helper()
	handler, _ := orderBoard(t)
	t.Cleanup(handler.Service.rootFilings.Wait)
	filings := make(chan filedRoot, 10)
	handler.Service.Options.FileRoot = func(_ context.Context, project string, root tickets.Root) (tickets.FiledRoot, error) {
		filings <- filedRoot{project, root}
		return tickets.FiledRoot{Number: 1}, refused
	}
	return handler.Service, filings
}

// A filing runs away from the cycle that found its root, so a refused one
// still wrote its wake into the state folder as t.TempDir removed it (#2965).
// A board that files waits out its filings before its folder goes.
func TestAFilingBoardWaitsOutItsFilingsBeforeItsFolderGoes(t *testing.T) {
	// Arrange: a filing that is refused a second after it was asked for.
	returned := make(chan struct{})
	t.Run("a board", func(t *testing.T) {
		service, filings := filingBoard(t, errors.New("refused: the issue would go on acme/widgets, which is public"))
		file := service.Options.FileRoot
		service.Options.FileRoot = func(ctx context.Context, project string, root tickets.Root) (tickets.FiledRoot, error) {
			filed, err := file(ctx, project, root)
			time.Sleep(time.Second)
			close(returned)
			return filed, err
		}

		// Act: the test ends once the filing was asked for.
		service.fileFoundRoot(service.Store.Home.Root, tickets.RedMainRoot("go", "job go (rest)", "run 9"))
		nextFiling(t, filings)
	})

	// Assert
	select {
	case <-returned:
	default:
		t.Error("the test's folder went while its filing still ran, want the filing waited out first")
		<-returned
	}
}

// nextFiling is the next filing, or fails the test when none comes.
func nextFiling(t *testing.T, filings chan filedRoot) filedRoot {
	t.Helper()
	select {
	case filing := <-filings:
		return filing
	case <-time.After(time.Minute):
		t.Fatal("no root was filed")
	}
	return filedRoot{}
}

func TestARepeatingSupervisorErrorIsFiledOnceOnTheHomesRepository(t *testing.T) {
	// Arrange
	service, filings := filingBoard(t, nil)
	first := time.Date(2026, 10, 14, 18, 0, 0, 0, time.UTC)
	met := func(pid string, at time.Time) {
		service.fileRepeatedErrors(errors.New("reap: pid "+pid+" exited before it was read\nsomething else at once"), at)
	}

	// Act: met, met again within the hour, then past it, then again.
	met("4012", first)
	met("977", first.Add(30*time.Minute))
	met("31", first.Add(time.Hour))
	met("8", first.Add(2*time.Hour))

	// Assert: each of the two classes once, on the home's repository.
	keys := map[string]filedRoot{}
	for range 2 {
		filing := nextFiling(t, filings)
		keys[filing.root.RootKey()] = filing
	}
	filing, isFiled := keys["error:reap: pid n exited before it was read"]
	if _, isOther := keys["error:something else at once"]; !isFiled || !isOther || filing.project != service.Store.Home.Root {
		t.Fatalf("filings = %+v, want each class filed on the home's repository", keys)
	}
	if !strings.Contains(filing.root.Evidence, "First met 2026-10-14 18:00Z, met again 2026-10-14 19:00Z.") {
		t.Fatalf("evidence = %q", filing.root.Evidence)
	}
	select {
	case again := <-filings:
		t.Fatalf("filed again: %+v, want one filing a class in a run", again)
	case <-time.After(100 * time.Millisecond): // stall-accepted: no second filing is meant to arrive, so a stall only makes the wait longer.
	}
}

// On 2026-11-02 one progress-read timeout opened 13 ops-root issues, one for
// each goblin it met, since each line named its own goblin (#1950). A line
// met on one goblin and an hour later on another is one class met again.
func TestOneErrorMetOnTwoGoblinsIsOneRoot(t *testing.T) {
	// Arrange
	service, filings := filingBoard(t, nil)
	h := service.Store.Home
	liveGoblin(t, h, "cg-remote-toggle", h.Root)
	liveGoblin(t, h, "cg-goblin-typing-and-header", h.Root)
	first := time.Date(2026, 11, 3, 15, 59, 0, 0, time.UTC)

	// Act
	service.fileRepeatedErrors(errors.New("progress for cg-remote-toggle: context deadline exceeded"), first)
	service.fileRepeatedErrors(errors.New("progress for cg-goblin-typing-and-header: context deadline exceeded"), first.Add(time.Hour))

	// Assert
	if filing := nextFiling(t, filings); filing.root.RootKey() != "error:progress for task: context deadline exceeded" {
		t.Fatalf("filing = %+v, want one root that names no goblin", filing)
	}
}

func TestALostConnectionMetAgainLaterIsNoRoot(t *testing.T) {
	// Arrange: what gh says when this machine is offline, as issues #1549
	// and #1550 carried it.
	service, filings := filingBoard(t, nil)
	first := time.Date(2026, 10, 26, 15, 42, 0, 0, time.UTC)
	offline := errors.New("root issues of code-goblins: gh api GET repos/acme/code-goblins/issues?labels=ops-root&state=open&per_page=100&page=1: error connecting to api.github.com\ncheck your internet connection or https://githubstatus.com")

	// Act
	service.fileRepeatedErrors(offline, first)
	service.fileRepeatedErrors(offline, time.Date(2026, 10, 26, 20, 57, 0, 0, time.UTC))

	// Assert
	select {
	case filing := <-filings:
		t.Fatalf("filed %q, want no root for a lost connection", filing.root.Title)
	case <-time.After(100 * time.Millisecond): // stall-accepted: no filing is meant to arrive, so a stall only makes the wait longer.
	}
}

func TestAFilingThatFailsTellsTheCEOAndIsNoErrorOfTheSupervisors(t *testing.T) {
	// Arrange
	service, filings := filingBoard(t, errors.New("refused: the issue would go on acme/widgets, which is public, and it names a path on this machine"))

	// Act
	service.fileFoundRoot(service.Store.Home.Root, tickets.RedMainRoot("go", "job go (rest)", "run 9"))
	nextFiling(t, filings)

	// Assert
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		for _, record := range fleetWakeRecords(t, service.Store.Home, "check") {
			if strings.HasPrefix(record.Detail, "root_unfiled: go is red on the default branch: job go (rest) was not filed: refused:") {
				service.mu.Lock()
				lastError := service.lastError
				service.mu.Unlock()
				if lastError != "" {
					t.Fatalf("the failed filing became a supervisor error: %s", lastError)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the CEO was not told the root was not filed")
}

func TestNoRootIsFiledWithoutAFilingPath(t *testing.T) {
	handler, _ := orderBoard(t)
	handler.Service.fileRepeatedErrors(errors.New("x"), time.Now())
	handler.Service.fileFoundRoot("p", tickets.Root{Title: "x"})
	if handler.Service.errorClassesMet != nil {
		t.Fatal("classes were kept for a board that files nothing")
	}
}

func TestTheSupervisorsErrorWakeFilesALineMetAgainAnHourLater(t *testing.T) {
	// Arrange
	service, filings := filingBoard(t, nil)
	first := time.Date(2026, 10, 14, 18, 0, 0, 0, time.UTC)

	// Act
	service.wakeForNewErrors(errors.New("page sweep: read 3 pages failed"), first)
	service.wakeForNewErrors(errors.New("page sweep: read 5 pages failed"), first.Add(time.Hour))

	// Assert
	if filing := nextFiling(t, filings); filing.root.RootKey() != "error:page sweep: read n pages failed" {
		t.Fatalf("filing = %+v", filing)
	}
}
