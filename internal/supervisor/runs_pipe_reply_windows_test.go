package supervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/auth"
)

func replyPipe(t *testing.T, s *Service, ctx context.Context) (*os.File, <-chan struct{}) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(runPipeName(s.Store.Home.State))
	if err != nil {
		t.Fatal(err)
	}
	handle, _, callErr := procCreateNamedPipeW.Call(uintptr(unsafe.Pointer(name)), pipeAccessDuplex, pipeRejectRemoteClients, pipeUnlimitedInstances, 64<<10, 64<<10, 0, 0)
	if syscall.Handle(handle) == syscall.InvalidHandle {
		t.Fatal(callErr)
	}
	client, err := os.OpenFile(runPipeName(s.Store.Home.State), os.O_RDWR|syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		_ = syscall.CloseHandle(syscall.Handle(handle))
		t.Fatal(err)
	}
	if ok, _, callErr := procConnectNamedPipe.Call(handle, 0); ok == 0 && !errors.Is(callErr, errorPipeConnected) {
		_ = client.Close()
		_ = syscall.CloseHandle(syscall.Handle(handle))
		t.Fatalf("connect reply pipe: %v", callErr)
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleRunClient(ctx, syscall.Handle(handle), time.Now())
	}()
	t.Cleanup(func() {
		_ = client.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(time.Minute):
			t.Error("reply handler did not release its pipe after the client closed")
		}
	})
	if err := client.SetDeadline(time.Now().Add(runReplyTimeout + 5*time.Second)); err != nil {
		t.Fatal(err)
	}
	return client, done
}

func TestEveryPipeReplySurvivesAClientThatReadsAfterTheHandlerReplies(t *testing.T) {
	for _, test := range []struct {
		name, kind, refusal string
	}{
		{"run accepted", "", ""},
		{"run refused", "", "a run item's shell"},
		{"question accepted", "question", ""},
		{"question refused", "question", "registered CEO's own"},
		{"review accepted", "review", ""},
		{"review refused", "review", "registered CEO's own"},
		{"answer accepted", "answer", ""},
		{"answer refused", "answer", "its question is gone"},
		{"credential accepted", "credential", ""},
		{"credential refused", "credential", "registered CEO's own"},
		{"withdrawal accepted", "withdraw-run", ""},
		{"withdrawal refused", "withdraw-run", "no run"},
		{"AFK on accepted", "afk-on", ""},
		{"AFK on refused", "afk-on", "a goblin's terminal"},
		{"AFK off accepted", "afk-off", ""},
		{"AFK off refused", "afk-off", "a goblin's terminal"},
		{"AFK log accepted", "afk-log", ""},
		{"AFK log refused", "afk-log", "evidence"},
		{"report acknowledged", "reported", ""},
		{"unknown kind", "unknown", "takes no"},
		{"invalid JSON", "invalid-json", "not valid JSON"},
		{"incomplete request", "incomplete", "incomplete or over its size limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			_, identity, _, ceo := primaryFixture(t, store)
			t.Setenv(auth.StoreDirEnv, t.TempDir())
			s := &Service{Store: store, Options: Options{CEO: ceo, Credentials: auth.OpenStore}, looks: make(chan chan struct{})}
			asOverlordsTerminal(s)
			now := time.Now().UTC()
			question := Question{ID: "pipe-question", Identity: identity, Text: "Which store?", Options: []string{"SQLite", "Postgres"}, CreatedAt: now}
			req := runPipeRequest{Kind: test.kind, ID: "pipe-run", Title: "Run the proof", Shell: "powershell", Command: "Write-Output proof\n"}
			switch test.kind {
			case "":
				if test.refusal != "" {
					req.Shell = "unknown"
				}
			case "question":
				req.Question = &question
				if test.refusal != "" {
					question.Identity = "not-the-CEO"
				}
			case "review":
				req.Review = &Review{ID: "pipe-review", Identity: identity, Title: "Read the proof", State: "open", CreatedAt: now, UpdatedAt: now}
				if test.refusal != "" {
					req.Review.Identity = "not-the-CEO"
				}
			case "answer":
				if test.refusal == "" {
					if err := store.acceptQuestion(question); err != nil {
						t.Fatal(err)
					}
				}
				req.Answer = &ceoAnswer{QuestionID: question.ID, Option: "SQLite", Answer: "SQLite", At: now}
			case "credential":
				req.Credential = &CredentialRequest{ID: "cred-1234567890abcdef", Identity: identity, By: "ceo", Project: "throwaway", Names: []string{"DATABASE_URL"}, Why: "Run the proof", CreatedAt: now}
				if test.refusal != "" {
					req.Credential.Identity = "not-the-CEO"
				}
			case "withdraw-run":
				req.Reason = "Proof finished"
				if test.refusal == "" {
					readyRun(t, store, identity, req.ID, "powershell", false, now)
				}
			case "afk-on", "afk-off", "afk-log":
				if test.kind != "afk-on" {
					if _, _, err := afk.TurnOn(h.State, "test", nil, now); err != nil {
						t.Fatal(err)
					}
				}
				if test.kind == "afk-log" {
					req.AFK = &afk.Entry{Kind: afk.KindOther, What: "A test decision", Evidence: "The proof passed"}
					if test.refusal != "" {
						req.AFK.Evidence = ""
					}
				} else if test.refusal != "" {
					asGoblinsTerminal(s)
				}
			case "reported":
				go func() { close(<-s.looks) }()
			}
			client, released := replyPipe(t, s, context.Background())
			data, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			data = append(data, '\n')
			if test.kind == "invalid-json" {
				data = []byte("{\n")
			} else if test.kind == "incomplete" {
				data = []byte(strings.Repeat("x", maxRunRequest))
			}

			// Act
			written := time.Now()
			if _, err := client.Write(data); err != nil {
				t.Fatal(err)
			}
			select {
			case <-released:
				if held := time.Since(written); held >= runReplyTimeout {
					t.Fatalf("the handler held its pipe %s, to its reply deadline, for a reply its client had yet to read", held)
				}
			case <-time.After(time.Minute):
				t.Fatal("the handler held its pipe for a reply its client had yet to read")
			}
			line, readErr := bufio.NewReader(client).ReadBytes('\n')

			// Assert
			var reply struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(line, &reply); readErr != nil || err != nil {
				t.Fatalf("delayed reply = %q, read=%v, decode=%v; want intact JSON", line, readErr, err)
			}
			if test.refusal == "" && reply.Error != "" || test.refusal != "" && !strings.Contains(reply.Error, test.refusal) {
				t.Fatalf("reply error = %q, want %q", reply.Error, test.refusal)
			}
		})
	}
}

func TestPipeReplyDeadlineReleasesASilentClientWithoutHoldingUpOtherCallers(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	_, _, _, ceo := primaryFixture(t, store)
	s := &Service{Store: store, Options: Options{CEO: ceo}}
	asGoblinsTerminal(s)
	silent, released := replyPipe(t, s, context.Background())
	silentWritten := time.Now()
	if _, err := silent.Write([]byte(`{"kind":"afk-off"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	overBuffer, err := json.Marshal(runPipeRequest{Kind: strings.Repeat("x", 256<<10)})
	if err != nil {
		t.Fatal(err)
	}
	unread, held := replyPipe(t, s, context.Background())
	started := time.Now()
	if _, err := unread.Write(append(overBuffer, '\n')); err != nil {
		t.Fatal(err)
	}

	// Act
	other, finished := replyPipe(t, s, context.Background())
	if err := other.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Write([]byte(`{"kind":"afk-off"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(other).ReadBytes('\n')

	// Assert
	if err != nil || !strings.Contains(string(line), "a goblin's terminal") {
		t.Fatalf("another caller's reply = %q, %v; want its refusal without waiting for the silent client", line, err)
	}
	select {
	case <-held:
		t.Fatal("another caller's reply came only once the handler of a reply its client never read let go")
	default:
	}
	_ = other.Close()
	select {
	case <-finished:
	case <-time.After(time.Minute):
		t.Fatal("the caller that read its reply did not release its handler")
	}
	select {
	case <-released:
		if kept := time.Since(silentWritten); kept >= runReplyTimeout {
			t.Fatalf("the silent client's unread refusal kept its handler %s, to its reply deadline", kept)
		}
	case <-time.After(time.Minute):
		t.Fatal("the silent client's unread refusal kept its handler")
	}
	refusal, err := bufio.NewReader(silent).ReadBytes('\n')
	var reply struct {
		Error string `json:"error"`
	}
	if decodeErr := json.Unmarshal(refusal, &reply); err != nil || decodeErr != nil || !strings.Contains(reply.Error, "a goblin's terminal") {
		t.Fatalf("refusal read after the handler closed = %q, read=%v, decode=%v; want the whole goblin refusal", refusal, err, decodeErr)
	}
	select {
	case <-held:
		if elapsed := time.Since(started); elapsed < runReplyTimeout {
			t.Fatalf("the reply larger than the buffer released in %s, want its write waiting for a reader until the deadline", elapsed)
		}
	case <-time.After(runReplyTimeout + time.Minute):
		t.Fatal("a reply write its client never read outlived its deadline")
	}
}

func TestPipeReplyTeardownStopsOnShutdownEvenWhileAReplyWriteWaits(t *testing.T) {
	for _, isLarge := range []bool{false, true} {
		t.Run(map[bool]string{false: "unread reply", true: "blocked reply write"}[isLarge], func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			_, _, _, ceo := primaryFixture(t, store)
			s := &Service{Store: store, Options: Options{CEO: ceo}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client, released := replyPipe(t, s, ctx)
			kind := "unknown"
			if isLarge {
				kind = strings.Repeat("x", 256<<10)
			}
			data, err := json.Marshal(runPipeRequest{Kind: kind})
			if err != nil {
				t.Fatal(err)
			}
			written := time.Now()
			if _, err := client.Write(append(data, '\n')); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(client)
			if isLarge {
				if _, err := reader.ReadByte(); err != nil {
					t.Fatalf("the reply larger than the buffer never started: %v", err)
				}
				select {
				case <-released:
					t.Fatal("the handler finished a reply larger than the buffer before its client read it")
				default:
				}
			} else {
				select {
				case <-released:
					if kept := time.Since(written); kept >= runReplyTimeout {
						t.Fatalf("an unread reply that fits the buffer kept its handler %s, to its reply deadline", kept)
					}
				case <-time.After(time.Minute):
					t.Fatal("an unread reply that fits the buffer kept its handler")
				}
			}

			// Act
			cancel()

			// Assert
			select {
			case <-released:
				if kept := time.Since(written); kept >= runReplyTimeout {
					t.Fatalf("shutdown left the reply handler waiting on its client %s, to its reply deadline", kept)
				}
			case <-time.After(time.Minute):
				t.Fatal("shutdown left the reply handler waiting on its client")
			}
			if isLarge {
				return
			}
			line, readErr := reader.ReadBytes('\n')
			var reply struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(line, &reply); readErr != nil || err != nil || !strings.Contains(reply.Error, "takes no") {
				t.Fatalf("reply read after shutdown = %q, read=%v, decode=%v; want the whole refusal", line, readErr, err)
			}
		})
	}
}

func TestPipeReplyLargerThanItsBufferReachesItsClientWhole(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	_, _, _, ceo := primaryFixture(t, store)
	s := &Service{Store: store, Options: Options{CEO: ceo}}
	client, released := replyPipe(t, s, context.Background())
	kind := strings.Repeat("x", 256<<10)
	data, err := json.Marshal(runPipeRequest{Kind: kind})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	if _, err := client.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
	line, readErr := bufio.NewReader(client).ReadBytes('\n')

	// Assert
	var reply struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &reply); readErr != nil || err != nil || !strings.Contains(reply.Error, kind) {
		t.Fatalf("reply larger than the buffer = %d bytes, read=%v, decode=%v; want whole JSON naming the kind", len(line), readErr, err)
	}
	select {
	case <-released:
	case <-time.After(time.Minute):
		t.Fatal("the handler did not release its pipe once the whole reply was read")
	}
}

func TestPipeReportClientReleasesItsHandlerWithoutReadingAReply(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	s := &Service{Store: store, looks: make(chan chan struct{})}
	client, released := replyPipe(t, s, context.Background())
	go func() { close(<-s.looks) }()

	// Act
	if _, err := client.Write([]byte(`{"kind":"reported"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = client.Close()

	// Assert
	select {
	case <-released:
	case <-time.After(time.Minute):
		t.Fatal("the fire-and-forget report left its handler waiting for a reader")
	}
}

func TestAFKRefusalSurvivesAClientThatReadsAfterTheHandlerReplies(t *testing.T) {
	store, h := testStore(t)
	if _, _, err := afk.TurnOn(h.State, "test", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: store}
	asGoblinsTerminal(s)
	runPipe(t, s)
	var client *os.File
	var err error
	deadline := time.Now().Add(time.Minute)
	for {
		client, err = os.OpenFile(runPipeName(h.State), os.O_RDWR|syscall.FILE_FLAG_OVERLAPPED, 0)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte(`{"kind":"afk-off"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	line, readErr := bufio.NewReader(client).ReadBytes('\n')
	if switched, err := afk.Read(h.State); err != nil || !switched.On {
		t.Fatalf("AFK state = %+v, %v; want still on", switched, err)
	}
	t.Log("AFK remains on after the refused request")
	var reply struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &reply); readErr != nil || err != nil || !strings.Contains(reply.Error, "a goblin's terminal") {
		t.Fatalf("refusal after delayed read = %q, read=%v, decode=%v; want the goblin refusal", line, readErr, err)
	}
}
