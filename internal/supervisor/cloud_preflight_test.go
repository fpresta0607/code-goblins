package supervisor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBoardAndSchedulerWaitOnTheCloudPreflight(t *testing.T) {
	for _, caller := range []string{"board start", "scheduler"} {
		t.Run(caller, func(t *testing.T) {
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", plainBrief)
			service := handler.Service
			checks := 0
			const reason = "Claude cloud launch is waiting for approval"
			service.Options.Dispatch.CloudPreflight = func(_ context.Context, id, project, brief string) (bool, error) {
				checks++
				if id != "next-task" || !strings.Contains(plainBrief, "\n"+project+"\n") || brief != plainBrief {
					t.Errorf("preflight got task %q, project %q, and an unexpected brief", id, project)
				}
				return false, errors.New(reason)
			}
			switch caller {
			case "board start":
				err := service.startQueued("next-task", true, "")
				var refusal StartRefusal
				if !errors.As(err, &refusal) || !refusal.Waits || refusal.Reason != reason {
					t.Fatalf("Start returned %v, want a waiting refusal", err)
				}
			case "scheduler":
				if err := service.checkFleet(t.Context(), time.Now().UTC()); err != nil {
					t.Fatal(err)
				}
				service.mu.Lock()
				waiting := service.scheduling.Waiting
				service.mu.Unlock()
				if len(waiting) != 1 || waiting[0].ID != "next-task" || waiting[0].Why != reason {
					t.Fatalf("scheduler waiting = %+v", waiting)
				}
			}
			if calls := spawner.recorded(); checks != 1 || len(calls) != 0 {
				t.Fatalf("preflight checked %d times, spawn called %d times", checks, len(calls))
			}
		})
	}
}
