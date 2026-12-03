package fleetlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// boardFile is, in a home that works for a board, that board: its private
// address on the tailnet, its name and its key, which each of its answers
// is checked against, and this machine's name as the board knows it.
const boardFile = "board.json"

// beatEvery is how often a home that works for a board tells it how it
// stands.
const beatEvery = 10 * time.Second

// Paired is the board this home works for.
type Paired struct {
	Origin  string `json:"origin"`
	Name    string `json:"name"`
	Key     []byte `json:"key"`
	Machine string `json:"machine"`
}

// client calls the board directly: a proxy in the environment reaches no
// tailnet address, and would learn the board's name.
var client = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Join pairs this home, self on the tailnet, with the board whose link
// goblins link printed, and keeps the board's key once it matches the one
// the link names. The board must be one of the owner's own machines on the
// tailnet. A nil caller calls the board directly.
func Join(ctx context.Context, dir, link string, self remoteaccess.Self, caller *http.Client) (Paired, error) {
	origin, host, token, print, err := parseLink(link)
	if err != nil {
		return Paired{}, err
	}
	if !slices.Contains(self.Peers, host) {
		return Paired{}, errors.New("the board in this link is not one of your own machines online on this machine's tailnet; sign both in to Tailscale with the same account")
	}
	key, err := deviceKey(dir)
	if err != nil {
		return Paired{}, err
	}
	call := joinCall{Token: token, Host: self.Host, Key: key.Public().(ed25519.PublicKey), Proof: sign(key, "goblins-join", token, self.Host)}
	body, err := json.Marshal(call)
	if err != nil {
		return Paired{}, err
	}
	data, signature, err := post(ctx, caller, origin+remoteaccess.LinkPath+"join", nil, body)
	if err != nil {
		return Paired{}, err
	}
	var joined joinAnswer
	if json.Unmarshal(data, &joined) != nil || fingerprint(joined.Key) != print || joined.Host != host || !signedBy(joined.Key, signature, "goblins-answer", call.Proof, bodyHash(data)) {
		return Paired{}, errors.New("the board answered with another key than its link names, so this machine kept nothing; run goblins link remove " + shortName(self.Host) + " on the board's PC")
	}
	paired := Paired{Origin: origin, Name: joined.Name, Key: joined.Key, Machine: shortName(self.Host)}
	data, err = json.Marshal(paired)
	if err != nil {
		return Paired{}, err
	}
	return paired, fsx.AtomicWriteFile(filepath.Join(dir, boardFile), data)
}

// Worker is a home's side of its link with the board it works for. Read
// says how this home stands, Admit is this home's own start check, which
// says why it has no room for another goblin, "" when it has, or an error
// when it cannot tell, which leaves the task's own start to say why, and
// Spawn runs this home's own goblins with args, as its supervisor starts a
// queued task, for a task placed on it, whose brief it keeps under DataDir
// and whose record StateDir holds. Report, given tasks it started for the
// board that the board follows, with when each was placed, says how each
// stands here, by id, leaving out one it cannot say yet.
// Reply takes the Overlord's reply, given on the board, to a card one of
// those tasks raised here, as this home's own board takes his press.
type Worker struct {
	Dir      string
	DataDir  string
	StateDir string
	Read     func() Reading
	Admit    func() (string, error)
	Spawn    func(ctx context.Context, args []string) (string, error)
	Report   func(started map[string]time.Time) (map[string]Report, error)
	Reply    func(task string, action json.RawMessage) error
	Now      func() time.Time
	Caller   *http.Client
	mu       sync.Mutex
	answer   beatAnswer
	replied  []Replied
	running  string
	// board is the fingerprint of the board this home works for now: a
	// task it took for another board is not this one's.
	board string
}

// errUntold marks what kept this machine, once the board heard its beat,
// from telling the board how the tasks it started for it stand.
var errUntold = errors.New("this machine could not say how its tasks stand")

// ErrNotYet marks a reply this machine cannot take for a moment, such as
// one its own board failed to save, which the board sends again at the
// next beat rather than keep as refused.
var ErrNotYet = errors.New("this machine cannot take the reply yet")

// Run beats now and every beatEvery until ctx ends, while this home works
// for a board, so it joins without a restart. It says each new failure
// once, and when it clears.
func (w *Worker) Run(ctx context.Context, say func(string)) {
	tick := time.NewTicker(beatEvery)
	defer tick.Stop()
	last, cleared := "", ""
	for {
		problem, clears := "", ""
		switch err := w.Beat(ctx); {
		case errors.Is(err, errUntold):
			problem, clears = "link: "+err.Error(), "link: this machine says how its tasks stand again"
		case err != nil:
			problem, clears = "link: the board did not hear this machine: "+err.Error(), "link: the board hears this machine again"
		}
		switch {
		case problem != "" && problem != last:
			say(problem)
		case problem == "" && last != "":
			say(cleared)
		}
		last, cleared = problem, clears
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Beat tells the board this home works for how it stands, takes the next
// task waiting for it once it starts no other, and starts the task it took.
// A home that works for no board does nothing. A report, record or reply
// of this home that fails once the board heard the beat is said as
// errUntold.
func (w *Worker) Beat(ctx context.Context) error {
	data, err := fsx.ReadFile(filepath.Join(w.Dir, boardFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var paired Paired
	if err := json.Unmarshal(data, &paired); err != nil {
		return fmt.Errorf("the board this machine works for cannot be read; run goblins join with a new link: %w", err)
	}
	w.mu.Lock()
	w.board = fingerprint(paired.Key)
	w.mu.Unlock()
	call, reportErr, err := w.beatCall()
	if err != nil {
		return err
	}
	body, err := json.Marshal(call)
	if err != nil {
		return err
	}
	data, err = w.call(ctx, paired, "beat", body)
	if err != nil {
		return err
	}
	var answer beatAnswer
	if err := json.Unmarshal(data, &answer); err != nil {
		return fmt.Errorf("the board's answer cannot be read: %w", err)
	}
	for _, placement := range answer.Taken {
		if state.ValidTaskID(placement.ID) != nil || !auth.ValidProjectName(placement.Project) || strings.HasPrefix(placement.Project, "-") {
			return fmt.Errorf("the board's answer names the task %q of the project %q, which this machine cannot take", placement.ID, placement.Project)
		}
	}
	for _, id := range slices.Concat(answer.Waiting, answer.Following) {
		if state.ValidTaskID(id) != nil {
			return fmt.Errorf("the board's answer names %q, which is not a task's name", id)
		}
	}
	for _, reply := range answer.Replies {
		if state.ValidTaskID(reply.Task) != nil || reply.ID == "" || len(reply.ID) > 128 {
			return fmt.Errorf("the board's answer holds a reply %q to %q, which this machine cannot take", bounded(reply.ID), reply.Task)
		}
	}
	// The board heard what this home did with the replies it last sent, so
	// what it does with these is what the next beat says.
	replied, replyErr := w.reply(answer.Replies)
	w.mu.Lock()
	w.answer, w.replied = answer, replied
	w.mu.Unlock()
	if err := errors.Join(w.startTaken(), reportErr, replyErr); err != nil {
		return fmt.Errorf("%w: %w", errUntold, err)
	}
	return nil
}

// reply takes each of replies, the Overlord's replies to the cards the
// tasks this home started for the board raised here, and says how each
// went. One that cannot be checked now is left for the board to send again.
func (w *Worker) reply(replies []Reply) ([]Replied, error) {
	results := []Replied{}
	var errs []error
	for _, reply := range replies {
		record, err := w.record(reply.Task)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		result := Replied{ID: reply.ID}
		switch {
		case record == nil || !record.IsDone || record.Error != "":
			result.Error = "this machine did not start " + reply.Task + " for the board"
		case w.Reply == nil:
			result.Error = "this machine takes no replies"
		default:
			err := w.Reply(reply.Task, reply.Action)
			if errors.Is(err, ErrNotYet) {
				errs = append(errs, err)
				continue
			}
			if err != nil {
				result.Error = bounded(err.Error())
			}
		}
		results = append(results, result)
	}
	return results, errors.Join(errs...)
}

// beatCall is how this home stands, the waiting task it takes when it
// starts no other and its start check finds room, how the starts of the
// tasks the board last said it took went, and how the tasks it started that
// the board follows stand. A start check that finds no room takes nothing,
// so the task waits on the board for room here rather than fails. A report
// that cannot be read leaves the beat to go without it, and is said as
// reportErr.
func (w *Worker) beatCall() (call beatCall, reportErr error, err error) {
	call = beatCall{Reading: w.Read()}
	started, reportErr, err := w.standing(&call)
	if err != nil || w.Report == nil || len(started) == 0 {
		return call, reportErr, err
	}
	reports, err := w.Report(started)
	if err != nil {
		return call, errors.Join(reportErr, err), nil
	}
	for _, id := range slices.Sorted(maps.Keys(started)) {
		if report, isReported := reports[id]; isReported {
			report.ID, report.PlacedAt = id, started[id]
			call.Reports = append(call.Reports, report)
		}
	}
	return call, reportErr, nil
}

// standing adds to call how the starts of the tasks the board last said
// this home took went, the waiting task it takes when it starts no other
// and its start check finds room, and what it did with the replies the
// board last sent, and returns when each task it started that the board
// follows was placed. A record that cannot be read leaves its task out, and
// is said as unread.
func (w *Worker) standing(call *beatCall) (started map[string]time.Time, unread error, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	call.Replied = slices.Clone(w.replied)
	isBusy := w.running != ""
	for _, placement := range w.answer.Taken {
		record, err := w.took(placement)
		switch {
		case err != nil:
			unread = errors.Join(unread, fmt.Errorf("this machine's record of %s cannot be read: %w", placement.ID, err))
			isBusy = true
		case record == nil || !record.IsDone:
			isBusy = true
		default:
			call.Results = append(call.Results, Result{ID: placement.ID, PlacedAt: placement.PlacedAt, Error: record.Error})
		}
	}
	if !isBusy && len(w.answer.Waiting) > 0 {
		if short, err := w.Admit(); short != "" && err == nil {
			call.IsFull = true
		} else {
			call.Take = w.answer.Waiting[:1]
		}
	}
	started = map[string]time.Time{}
	for _, id := range w.answer.Following {
		record, err := w.record(id)
		if err != nil {
			unread = errors.Join(unread, fmt.Errorf("this machine's record of %s cannot be read: %w", id, err))
			continue
		}
		if record != nil && record.IsDone && record.Error == "" {
			started[id] = record.PlacedAt
		}
	}
	return started, unread, nil
}

// tookDir holds, in a home that works for a board, one record for each task
// placed on it that it took, so it starts each once.
const tookDir = "took"

// tookRecord is how the start of a task this home took went, and the
// fingerprint of the board it took it for.
type tookRecord struct {
	PlacedAt time.Time `json:"placed_at"`
	IsDone   bool      `json:"done"`
	Error    string    `json:"error,omitempty"`
	Board    string    `json:"board"`
}

// took is this home's record of placement, or nil before it took it.
func (w *Worker) took(placement Placement) (*tookRecord, error) {
	record, err := w.record(placement.ID)
	if record == nil || !record.PlacedAt.Equal(placement.PlacedAt) {
		return nil, err
	}
	return record, nil
}

// record is this home's record of the last placement of task id it took
// for the board it works for now, or nil.
func (w *Worker) record(id string) (*tookRecord, error) {
	data, err := fsx.ReadFile(filepath.Join(w.Dir, tookDir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record tookRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}
	if record.Board != w.board {
		return nil, nil
	}
	return &record, nil
}

// startTaken starts the task the board says this home took, once: a start
// a stop of this home cut short counts as started when the task's record
// is here, and failed otherwise. A task whose record cannot be read is
// left alone, which standing says.
func (w *Worker) startTaken() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, placement := range w.answer.Taken {
		record, err := w.took(placement)
		if err != nil {
			continue
		}
		switch {
		case record != nil && record.IsDone:
		case record != nil && w.running != placement.ID:
			result := tookRecord{PlacedAt: placement.PlacedAt, IsDone: true}
			if _, err := os.Stat(state.TaskMetaPath(w.StateDir, placement.ID)); err != nil {
				result.Error = "Code Goblins on this machine stopped while it started the task"
			}
			if err := w.keep(placement.ID, result); err != nil {
				return err
			}
		case record == nil && w.running == "":
			if err := w.keep(placement.ID, tookRecord{PlacedAt: placement.PlacedAt}); err != nil {
				return err
			}
			w.running = placement.ID
			go w.start(placement)
		}
	}
	return nil
}

// start runs this home's own goblins spawn for placement to its end, which
// confirms the goblin works before it returns, so it is never cut short.
func (w *Worker) start(placement Placement) {
	result := tookRecord{PlacedAt: placement.PlacedAt, IsDone: true}
	if output, err := w.spawn(placement); err != nil {
		result.Error = bounded(output + "\n" + err.Error())
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.running = ""
	// A record that cannot be written leaves the start to count as cut
	// short, by the task's record, at the next beat.
	_ = w.keep(placement.ID, result)
}

// spawn keeps placement's brief in this home and runs its goblins spawn.
func (w *Worker) spawn(placement Placement) (string, error) {
	if _, err := os.Stat(state.TaskMetaPath(w.StateDir, placement.ID)); err == nil {
		return "", fmt.Errorf("this machine has a task named %s already", placement.ID)
	}
	brief := filepath.Join(w.DataDir, placement.ID, "brief.md")
	if err := os.MkdirAll(filepath.Dir(brief), 0o755); err != nil {
		return "", err
	}
	if err := fsx.AtomicWriteFile(brief, []byte(placement.Brief)); err != nil {
		return "", err
	}
	args := []string{"spawn", placement.ID, "--project", placement.Project, "--brief", brief}
	for _, flag := range [][2]string{{"title", placement.Title}, {"harness", placement.Harness}, {"model", placement.Model}, {"effort", placement.Effort}, {"class", placement.Class}, {"mode", placement.Mode}, {"overlap-ok", placement.OverlapOK}} {
		if flag[1] != "" {
			args = append(args, "--"+flag[0]+"="+flag[1])
		}
	}
	if placement.IsYolo {
		args = append(args, "--yolo")
	}
	return w.Spawn(context.Background(), args)
}

// keep writes this home's record of the task id it took for the board it
// works for. The caller holds w.mu.
func (w *Worker) keep(id string, record tookRecord) error {
	record.Board = w.board
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	dir := filepath.Join(w.Dir, tookDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(filepath.Join(dir, id+".json"), data)
}

// call sends body to the board's name call, signed with this home's key,
// and returns the board's answer once the board's key signed it.
func (w *Worker) call(ctx context.Context, paired Paired, name string, body []byte) ([]byte, error) {
	key, err := deviceKey(w.Dir)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	path := remoteaccess.LinkPath + name
	at := strconv.FormatInt(now().Unix(), 10)
	signature := sign(key, "goblins-call", "POST", path, at, bodyHash(body))
	headers := map[string]string{machineHeader: paired.Machine, signedAtHeader: at, signatureHeader: signature}
	data, answered, err := post(ctx, w.Caller, paired.Origin+path, headers, body)
	if err != nil {
		return nil, err
	}
	if !signedBy(paired.Key, answered, "goblins-answer", signature, bodyHash(data)) {
		return nil, errors.New("the board's answer was not signed with its key")
	}
	return data, nil
}

// post sends body to url and returns the answer and its signature, or the
// board's refusal in its own words.
func post(ctx context.Context, caller *http.Client, url string, headers map[string]string, body []byte) ([]byte, string, error) {
	if caller == nil {
		caller = client
	}
	request, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := caller.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("the board is out of reach: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxBody {
		return nil, "", errors.New("the board's answer is too large")
	}
	if response.StatusCode != http.StatusOK {
		said := strings.TrimSpace(string(data))
		if len(said) > 300 || said == "" {
			said = response.Status
		}
		return nil, "", errors.New(said)
	}
	return data, response.Header.Get(signatureHeader), nil
}
