package supervisor

import (
	"bytes"
	"context"
	"errors"
	"strings"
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
			isLooked <- true
			close(looked)
		case <-t.Context().Done():
		}
	}()

	// Act
	reply := s.answerRunRequest(t.Context(), 0, errors.New("socket is not connected"), time.Now(), []byte(`{"kind":"reported"}`+"\n"), nil)

	// Assert
	if reply.Error != "" {
		t.Fatalf("a report whose sender cannot be told = %q, want it taken", reply.Error)
	}
	select {
	case <-isLooked:
	default:
		t.Fatal("the supervisor's loop was not asked to look after a report whose sender cannot be told")
	}
}

// Only a report is taken without its sender told: every other kind acts for
// someone, and a report that cannot be read is refused before its kind is.
func TestARequestFromAProcessThatCannotBeToldIsRefusedUnlessItIsAReport(t *testing.T) {
	for _, test := range []struct {
		name    string
		line    string
		readErr error
		want    string
	}{
		{"a run", `{"command":"echo"}`, nil, "the supervisor could not tell which process sent the request: socket is not connected"},
		{"a quit", `{"kind":"quit"}`, nil, "the supervisor could not tell which process sent the request: socket is not connected"},
		{"an afk switch", `{"kind":"afk-on"}`, nil, "the supervisor could not tell which process sent the request: socket is not connected"},
		{"a recall", `{"kind":"recall"}`, nil, "the supervisor could not tell which process sent the request: socket is not connected"},
		{"a report that is not JSON", `{"kind":"reported"`, nil, "the run request is not valid JSON, and the supervisor could not tell which process sent it: socket is not connected"},
		{"a report cut short", `{"kind":"reported"}`, errors.New("unexpected EOF"), "the run request was incomplete or over its size limit, and the supervisor could not tell which process sent it: socket is not connected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			s := &Service{Store: store}

			// Act
			reply := s.answerRunRequest(t.Context(), 0, errors.New("socket is not connected"), time.Now(), []byte(test.line+"\n"), test.readErr)

			// Assert
			if reply.Error != test.want {
				t.Errorf("answerRunRequest = %q, want it refused with %q", reply.Error, test.want)
			}
		})
	}
}

// shorten sets *wait to length for the test.
func shorten(t *testing.T, wait *time.Duration, length time.Duration) {
	t.Helper()
	previous := *wait
	*wait = length
	t.Cleanup(func() { *wait = previous })
}

// pipeConn is a client's end of a connection to the supervisor, which
// answers with answer and keeps what it was sent.
type pipeConn struct {
	answer *strings.Reader
	sent   bytes.Buffer
}

func (c *pipeConn) Read(p []byte) (int, error)  { return c.answer.Read(p) }
func (c *pipeConn) Write(p []byte) (int, error) { return c.sent.Write(p) }
func (c *pipeConn) SetDeadline(time.Time) error { return nil }

// #3314: goblins restart ends a supervisor by its pid only when it is stuck,
// so a client tells a refusal the supervisor answered from a pipe that gave
// no answer, with the same words as before.
func TestARefusalOverThePipeIsToldFromAPipeThatGaveNoAnswer(t *testing.T) {
	for _, test := range []struct {
		name      string
		answer    string
		isRefusal bool
		want      string
	}{
		{"a refusal", `{"error":"Code Goblins is quitting already"}` + "\n", true, "Code Goblins is quitting already"},
		{"no answer", "", false, "the supervisor gave no answer to the run request"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			conn := &pipeConn{answer: strings.NewReader(test.answer)}

			// Act
			_, err := exchangeRunRequest(conn, runPipeRequest{Kind: "quit"})

			// Assert
			var refusal Refusal
			if err == nil || err.Error() != test.want || errors.As(err, &refusal) != test.isRefusal {
				t.Errorf("exchangeRunRequest = %v, a refusal %t; want %q, a refusal %t", err, errors.As(err, &refusal), test.want, test.isRefusal)
			}
		})
	}
}
