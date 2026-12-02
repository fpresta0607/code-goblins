package supervisor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/lock"
)

// runPipe serves run requests for s's home until the test ends, holding the
// home's watch lock the way the supervisor does, since clients send only to
// the process that holds it.
func runPipe(t *testing.T, s *Service) {
	t.Helper()
	if _, err := lock.AcquireExclusiveNamed(s.Store.Home.State, ".watch.lock"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.ReleaseExclusiveNamed(s.Store.Home.State, ".watch.lock") })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.serveRunRequests(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		// A card step taken over the pipe tells the CEO after it replies, so the test ends only once that work has written into state.
		s.credentialWork.Wait()
	})
}

// goblins notify hangs up as soon as its report is sent, and macOS then no
// longer names the process at the other end of the connection, so the
// supervisor could not tell who reported and looked at nothing (#3170). A
// look changes nothing and anyone may ask for one, so it is taken all the
// same.
func TestAReportFromAProcessThatCannotBeToldStillHasTheSupervisorLook(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	looks := make(chan chan struct{})
	s := &Service{Store: store, looks: looks}
	isLooked := make(chan bool, 1)
	go func() {
		select {
		case looked := <-looks:
			close(looked)
			isLooked <- true
		case <-t.Context().Done():
			isLooked <- false
		}
	}()

	// Act
	reply := s.answerRunRequest(t.Context(), 0, errors.New("socket is not connected"), time.Now(), []byte(`{"kind":"reported"}`+"\n"), nil)

	// Assert
	if reply.Error != "" {
		t.Fatalf("a report whose sender cannot be told = %q, want it taken", reply.Error)
	}
	if !<-isLooked {
		t.Fatal("the supervisor's loop was not asked to look after a report whose sender cannot be told")
	}
}

// shorten sets *wait to length for the test.
func shorten(t *testing.T, wait *time.Duration, length time.Duration) {
	t.Helper()
	previous := *wait
	*wait = length
	t.Cleanup(func() { *wait = previous })
}

