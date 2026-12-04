package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/train"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// trainEvery is how often goblins pr train looks at its train's CI, and
// trainStepFailures how many steps in a row may fail before it stops waiting.
const (
	trainEvery        = time.Minute
	trainStepFailures = 5
)

// runPRTrain lands the green pull requests goblins finished in project with
// one CI run: it starts a merge train of them, or joins the one running
// there, and takes it a step every trainEvery until it is over. It exits 0
// once the train landed or stopped at the pull request that broke it, and 1
// when it failed.
func runPRTrain(args []string, stdout, stderr io.Writer, commands execx.Runner, runtime commandRuntime) int {
	fs := flag.NewFlagSet("pr-train", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "goblins pr train: <project> is required")
		return 2
	}
	checkout, err := runtime.resolveProject(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "goblins pr train: %v\n", err)
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	repository, err := supervisor.TrainRepository(ctx, commands, h.Data, checkout)
	if err != nil {
		fmt.Fprintf(stderr, "goblins pr train: %v\n", err)
		return 1
	}
	if _, err := afkAuthorityOf(runtime); err != nil {
		fmt.Fprintln(stderr, "goblins pr train: "+err.Error())
		return 1
	}
	engine := train.Engine{
		Commands: commands,
		GitHub:   runtime.githubAPI,
		StateDir: h.State,
		Now:      time.Now,
		Wait:     time.Sleep,
		TellGoblin: func(ctx context.Context, task, text string) error {
			if runtime.sendText == nil {
				return errors.New("this goblins cannot reach a goblin")
			}
			if err := runtime.sendText(ctx, h, task, text); err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
				return err
			}
			return nil
		},
		TellCEO: func(_ context.Context, identity, text string) error {
			if identity != "" {
				if err := wake.AppendFirstAndPublish(h.State, identity, "pr", "train:"+repository.Slug, text); err != nil {
					return err
				}
			}
			_, err := fmt.Fprintln(stdout, text)
			return err
		},
		// While AFK mode is on, what a train merges is logged as merged, with
		// the run that proved it, as goblins pr merge logs its own, but by the
		// supervisor, which reads the train's record and the pull request:
		// a train started detached does not run under the registered CEO,
		// which the log of a decision needs. The switch is read at each
		// merge, since a train can outlast it.
		// Each car it lands is filed for the supervisor's shipped card, as
		// the supervisor's own train records it.
		Landed: func(_ context.Context, t train.Train, car train.Car) {
			fileTrainLanding(h.State, t, car, stderr)
			away, err := afkAuthorityOf(runtime)
			if err != nil {
				fmt.Fprintf(stderr, "goblins pr train: %s merged, and %v: log it with goblins afk log --kind merge if AFK mode is on\n", car.URL, err)
				return
			}
			if away == nil {
				return
			}
			if err := runtime.trainLandingLogger()(h, t.ID, car.URL); err != nil {
				fmt.Fprintf(stderr, "goblins pr train: AFK mode's log did not take the merge of %s (%v): log it with goblins afk log --kind merge\n", car.URL, err)
			}
		},
		// Each test a passing run saw fail once is a root issue of the
		// train's repository, filed as goblins issue file files one.
		FailedOnce: func(ctx context.Context, t train.Train, tests []string) {
			for _, test := range tests {
				if _, err := fileRoot(ctx, runtime, t.Checkout, tickets.FailedOnceRoot(test, "Seen by merge train "+t.ID+" on "+t.PR+"."), time.Now()); err != nil {
					fmt.Fprintf(stderr, "goblins pr train: the root issue of %s was not filed (%v): file it with goblins issue file\n", test, err)
				}
			}
		},
	}
	every := runtime.trainEvery
	if every == 0 {
		every = trainEvery
	}
	var t train.Train
	for {
		trains, err := train.List(h.State)
		if err != nil {
			fmt.Fprintf(stderr, "goblins pr train: %v\n", err)
		}
		running, isRunning := train.Running(trains, repository.Slug)
		if isRunning {
			t = running
			fmt.Fprintf(stdout, "train %s is already running on %s (%s); waiting on it\n", t.ID, repository.Slug, t.PR)
			break
		}
		listed, err := train.ListPullRequests(ctx, runtime.githubAPI, repository.Slug, repository.Base, "")
		if err != nil {
			fmt.Fprintf(stderr, "goblins pr train: list the open pull requests of %s: %v\n", repository.Slug, err)
			return 1
		}
		open := make([]train.PullRequest, 0, len(listed))
		for _, pr := range listed {
			pr := pr.PullRequest()
			pr.LandsHeld = repository.LandsHeld
			open = append(open, pr)
		}
		viewer, err := supervisor.GitHubAccount(ctx, runtime.githubAPI)
		if err != nil {
			fmt.Fprintf(stderr, "goblins pr train: read the account GitHub's API works as: %v\n", err)
			return 1
		}
		riders, left := train.Riders(open, repository.Base, viewer, supervisor.TrainGoblins(h.State, checkout), trains)
		for _, why := range left {
			fmt.Fprintln(stdout, "stays off: "+why)
		}
		if len(riders) == 0 {
			fmt.Fprintf(stdout, "no green pull request a goblin finished waits on %s, so no train starts\n", repository.Base)
			return 0
		}
		t, err = engine.Start(ctx, repository, riders)
		switch {
		case errors.Is(err, train.ErrBusy) || errors.Is(err, train.ErrRunning):
			// The supervisor is starting a train on this repository at this
			// very moment: this one waits on it instead.
			time.Sleep(every)
			continue
		case err != nil && t.ID == "":
			fmt.Fprintf(stderr, "goblins pr train: %v\n", err)
			return 1
		case err != nil:
			fmt.Fprintf(stderr, "goblins pr train: %v; train %s is kept, and its next step builds it\n", err, t.ID)
		}
		break
	}
	said, failures := "", 0
	for !t.IsFinished() {
		if line := trainProgress(t); line != said && t.Head != "" {
			fmt.Fprintln(stdout, line)
			said = line
		}
		time.Sleep(every)
		next, err := engine.Advance(ctx, t.ID)
		if errors.Is(err, train.ErrBusy) {
			next, err = train.Read(h.State, t.ID)
		}
		if err != nil {
			// A failed step leaves the train as recorded and counts against
			// it, and the train stops itself once too many fail in a row.
			failures++
			fmt.Fprintf(stderr, "goblins pr train: %v; the train is kept for its next step\n", err)
			if failures > trainStepFailures {
				fmt.Fprintf(stderr, "goblins pr train: %d steps in a row failed; the supervisor keeps moving train %s, and goblins pr train %s waits on it again\n", failures, t.ID, fs.Arg(0))
				return 1
			}
			if next.ID == "" {
				continue
			}
		} else {
			failures = 0
		}
		t = next
	}
	if t.State == train.StateFailed {
		return 1
	}
	return 0
}

// trainProgress says in one line what a running train is testing.
func trainProgress(t train.Train) string {
	var riding []string
	for _, car := range t.Cars {
		if car.State == train.CarRiding {
			riding = append(riding, fmt.Sprintf("#%d", car.Number))
		}
	}
	line := fmt.Sprintf("run %d of train %s: CI tests %s on %s at %s (%s)", t.Runs, t.ID, strings.Join(riding, ", "), t.Base, t.BaseSHA[:min(len(t.BaseSHA), 7)], t.PR)
	if t.Note != "" {
		line += "; " + t.Note
	}
	return line
}

// fileTrainLanding files car, which t landed, in stateDir's inbox with its
// train, which the supervisor adds to the train's shipped card. The car is
// merged by now, so a landing that cannot be filed is said and changes
// nothing.
func fileTrainLanding(stateDir string, t train.Train, car train.Car, stderr io.Writer) {
	landing, err := shipped.NewLanding(car.URL, car.Title)
	if err == nil {
		landing.Train, landing.TrainPR = t.ID, t.PR
		err = shipped.WriteLanding(stateDir, landing)
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins pr train: the shipped card for %s was not filed (%v), so the Command Center will not show it\n", car.URL, err)
	}
}
