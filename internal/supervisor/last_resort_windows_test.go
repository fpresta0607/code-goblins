package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// A live Pi goblin whose session spent past the home's OpenRouter task stop
// is told once, in three readings, to stop at a safe point and ask whether to
// go on; one under the stop, or in a home with no cap, is told nothing
// (#3033).
func TestAPiGoblinPastTheTaskStopIsToldOnceToStopAndAsk(t *testing.T) {
	for _, test := range []struct {
		name     string
		costUSD  float64
		isCapped bool
		isTold   bool
	}{
		{name: "past the task stop", costUSD: 3.209, isCapped: true, isTold: true},
		{name: "under the task stop", costUSD: 1.5, isCapped: true},
		{name: "no cap set", costUSD: 3.209},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			userHome := t.TempDir()
			piGoblin(t, h.State, userHome, "task-1", "s1")
			liveNativeGoblin(t, h.State, "task-1")
			session := filepath.Join(userHome, ".pi", "agent", "sessions", "--C--work-task-1--", "20261006_213000_task-1-session.jsonl")
			spent := `{"type":"message","id":"a3","parentId":"a2","timestamp":"` + stampNow() + `","message":{"role":"assistant","provider":"openrouter","model":"stand-in/model","stopReason":"stop",` +
				`"usage":{"input":1000,"output":200,"cacheRead":0,"totalTokens":1200,"cost":{"total":` + strconv.FormatFloat(test.costUSD, 'f', -1, 64) + `}},"content":[{"type":"text","text":"Done."}]}}` + "\n"
			file, err := os.OpenFile(session, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString(spent); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if test.isCapped {
				writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), cappedFleet(t))
			}
			s := boardService(store)
			s.Options.CEO = &CEOConnection{State: h.State}
			s.Options.Tree = &fleettree.Reader{Home: userHome}
			s.Options.Dispatch = &Dispatch{Memory: func() (Memory, error) {
				return Memory{Available: 20 * gigabyte, CommitAvailable: 20 * gigabyte, Total: 32 * gigabyte}, nil
			}}
			notices := deliverNotices(t, nil)
			now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

			// Act
			for reading := range 3 {
				if err := s.checkFleet(context.Background(), now.Add(time.Duration(reading)*time.Minute)); err != nil {
					t.Fatal(err)
				}
			}

			// Assert
			if !test.isTold {
				if len(*notices) != 0 {
					t.Fatalf("notices = %q, want none", *notices)
				}
				return
			}
			want := "Your session has spent $3.21 over OpenRouter, past the $2.00 one task may spend. Stop at the next safe point"
			if len(*notices) != 1 || !strings.Contains((*notices)[0], want) {
				t.Fatalf("notices = %q, want one saying %q", *notices, want)
			}
		})
	}
}
