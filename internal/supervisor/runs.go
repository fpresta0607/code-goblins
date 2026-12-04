package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/connections"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// maxRuns bounds the run list. An item still waiting or running is never
// dropped to make room: a new one is refused.
const maxRuns = 64

// runLifetime is how long an item waits for the Overlord to run it.
const runLifetime = 24 * time.Hour

// finishedRunRetention is how long a finished or expired item stays listed.
const finishedRunRetention = 7 * 24 * time.Hour

// maxRunCommand bounds the command an item carries, and maxRunOutput the
// output it keeps: the end, which says how the run went.
const (
	maxRunCommand = 64 << 10
	maxRunOutput  = 64 << 10
)

// runShells are the shells an item can name: Windows PowerShell 5.1,
// PowerShell 7 and Git Bash. Run launches exactly the one named.
var runShells = []string{"powershell", "pwsh", "bash"}

// Run is a command the CEO needs the Overlord to run, which he runs with one
// click from the Command Center. The registered primary CEO can create one,
// and a goblin its own through its notify; the board can also create a
// connection repair bound to a task generation.
// Its command is the exact text of a script file under state/runs, and Run
// executes that file, never anything the browser sends.
type Run struct {
	ID       string `json:"id"`
	Identity string `json:"identity"`
	// Made is the identity the item was made under, once it has followed the
	// CEO to another registration: its directory stays named after it.
	Made string `json:"made,omitempty"`
	// By is "ceo" on an item the registered CEO published over the pipe. Only
	// such an item follows the CEO and waits to tell it how it ended.
	By      string `json:"by,omitempty"`
	Title   string `json:"title"`
	Shell   string `json:"shell"`
	Admin   bool   `json:"admin"`
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	// ScriptSum is the SHA-256 of the script file Run executes: Run refuses
	// a file that changed, and the audit line records it.
	ScriptSum string `json:"script_sum,omitempty"`
	State     string `json:"state"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Output    string `json:"output,omitempty"`
	Reason    string `json:"reason,omitempty"`
	// RunAction is the board action that ran the item; PID and Started name
	// the process it runs under, so a window closed early ends the item.
	RunAction  string     `json:"run_action,omitempty"`
	PID        int        `json:"pid,omitempty"`
	Started    *time.Time `json:"started,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RanAt      *time.Time `json:"ran_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`

	// ConnectionProject is the project whose connection this repair is for,
	// which is checked again when the repair ends.
	ConnectionProject string         `json:"connection_project,omitempty"`
	Billing           *BillingRepair `json:"billing,omitempty"`
	// Untold is how the item ended, in the words the CEO is told, while no
	// CEO has been told yet: one that was closed when the item ended hears it
	// once it runs again.
	Untold string `json:"untold,omitempty"`
	// CredentialRequest is the credential request whose card opened this
	// terminal, and CredentialNames the names it stores.
	CredentialRequest string   `json:"credential_request,omitempty"`
	CredentialNames   []string `json:"credential_names,omitempty"`

	// Task is the goblin whose own command this is, empty for the CEO's.
	Task string `json:"task,omitempty"`
	// Terminal is whether the item's terminal runs, which its card draws:
	// from Run on, and for an administrator's item once Windows started it
	// elevated.
	Terminal bool `json:"terminal,omitempty"`
	// Update is the release an Update Code Goblins item installs: the board
	// made the item, it waits until a newer release or this build replaces
	// it, only the Overlord runs it, and its window stays out of sight while
	// its card shows how it goes.
	Update *ReleaseOffer `json:"update,omitempty"`
	// DevDrive is the Dev Drive step the board made this item for: create,
	// attach, trust or move.
	DevDrive string `json:"dev_drive,omitempty"`
	// Reply is where in a session's reply the board read the code block
	// whose Run made this item: the session, the reply, its text block and
	// the fence in it. A block whose run still runs is not run again.
	Reply string `json:"reply,omitempty"`
	// RemoteFix is the row of the Remote access setting, tailscale or
	// scrawl, whose mending command the Overlord ran from it: the setting
	// draws its terminal, and it is never a Command Center item.
	RemoteFix string `json:"remote_fix,omitempty"`
	// ForMachine is the machine a Devices tab run acts on with goblins
	// link: the address its Add adds, or the name of the machine its Restart
	// restarts or its Leave makes leave. The tab draws its terminal, and it
	// is never a Command Center item.
	ForMachine string `json:"for_machine,omitempty"`
	// CEOUnwoken is the oldest wake the supervisor could not type into the
	// CEO, for the item that offers the Overlord its restart.
	CEOUnwoken int `json:"ceo_unwoken,omitempty"`
	// CEOStopped marks the item that tells the Overlord the supervisor
	// stopped bringing back a CEO that kept ending, or could not bring it
	// back, and offers him Reopen.
	CEOStopped bool `json:"ceo_stopped,omitempty"`
	// Mail is a message the item gives him to send himself, such as an
	// email, which his card copies with one click.
	Mail *Mail `json:"mail,omitempty"`
}

// UnmarshalJSON reads a run as the board keeps it. Until #3314's Leave, the
// board kept the machine of a Devices tab run, Add's alone then, as
// machine_add: such a run read again is still the Devices tab's.
func (r *Run) UnmarshalJSON(data []byte) error {
	type kept Run
	var run struct {
		kept
		MachineAdd string `json:"machine_add"`
	}
	if err := json.Unmarshal(data, &run); err != nil {
		return err
	}
	*r = Run(run.kept)
	if r.ForMachine == "" {
		r.ForMachine = run.MachineAdd
	}
	return nil
}

// RunRequest is what goblins run-request asks for; CommandFile and MessageFile
// are each read once.
type RunRequest struct {
	ID, Title, Shell, Cwd, CommandFile, MessageFile string
	Admin                                           bool
}

// RunLauncher starts a run item in a terminal the supervisor hosts, which the
// item's card draws. Launch returns once the process the item runs under has
// started; the service finishes the item from what the run leaves in its
// directory.
type RunLauncher interface {
	Launch(ctx context.Context, l RunLaunch) (RunStarted, error)
}

// OSRunLauncher starts a run item in a native terminal hosted the way a
// goblin's is, HostCommand being what runs a host (goblins.exe host), so the
// item's card draws it and no window opens. An admin item's host starts
// through Windows UAC: a hidden Windows PowerShell helper asks Windows to
// start it elevated and out of sight, so Windows itself asks the Overlord,
// and then waits for it, so the helper lives as long as the run. An Update
// item runs with no terminal at all.
type OSRunLauncher struct {
	HostCommand []string
}

// RunLaunch is one item to start: its shell, whether it runs elevated, the
// script to execute, the directory its terminal is recorded in and the run
// writes exit.txt to, and the folder it runs in.
type RunLaunch struct {
	Shell  string
	Admin  bool
	Script string
	Dir    string
	Cwd    string
	// Hidden runs it with no terminal, keeping its output in output.log as
	// it goes, for an item whose card shows how it goes.
	Hidden bool
}

// RunStarted is the process a launched item runs under, and whether its
// terminal runs already: an administrator's runs once Windows started it.
type RunStarted struct {
	PID      int
	Start    time.Time
	Terminal bool
}

// runTerminal is the id of a run item's terminal, which is recorded in the
// item's own directory, apart from the CEO's and every goblin's.
const runTerminal = "run"

func validRun(r Run) error {
	switch {
	case !reviewID.MatchString(r.ID):
		return errors.New("a run item needs an ID of 8 to 128 letters, digits, dots, dashes or underscores")
	case len(r.Identity) != 64:
		return errors.New("a run item needs the CEO's identity")
	case strings.TrimSpace(r.Title) == "" || len(r.Title) > 2000:
		return errors.New("a run item needs a title of at most 2000 characters saying why it should run")
	case !slices.Contains(runShells, r.Shell):
		return errors.New("a run item's shell is powershell, pwsh or bash")
	case strings.TrimSpace(r.Command) == "" || len(r.Command) > maxRunCommand || !utf8.ValidString(r.Command) || strings.ContainsRune(r.Command, 0):
		return fmt.Errorf("a run item's command is UTF-8 text of at most %d KiB", maxRunCommand>>10)
	case !filepath.IsAbs(r.Cwd):
		return errors.New("a run item's folder is an absolute path")
	case r.CreatedAt.IsZero() || r.CreatedAt.After(time.Now().Add(5*time.Minute)):
		return errors.New("a run item needs its creation time")
	}
	return mailProblem(r.Mail)
}

func sameRun(a, b Run) bool {
	return a.Identity == b.Identity && a.Task == b.Task && a.Title == b.Title && a.Shell == b.Shell && a.Admin == b.Admin && a.Command == b.Command && a.Cwd == b.Cwd && sameMail(a.Mail, b.Mail)
}

// runDir holds one item's script and what its run leaves behind. Its name is
// the item's own digest, so a later item with the same ID never shares it.
func runDir(stateDir string, r Run) string {
	sum := sha256.Sum256([]byte(r.ID + "\n" + madeUnder(r.Made, r.Identity) + "\n" + strconv.FormatInt(r.CreatedAt.UnixNano(), 10)))
	return filepath.Join(stateDir, "runs", hex.EncodeToString(sum[:]))
}

// runScript is the file Run executes: the command exactly as the CEO wrote
// it. A PowerShell script starts with a UTF-8 byte order mark, without which
// Windows PowerShell 5.1 reads it in the ANSI code page.
func runScript(r Run) (name string, data []byte) {
	if r.Shell == "bash" {
		return "command.sh", []byte(r.Command)
	}
	return "command.ps1", append([]byte("\xef\xbb\xbf"), r.Command...)
}

func runDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PublishRun hands a command for the Overlord to run to the supervisor over
// its pipe. It reads the command file, and any message file, once. The
// supervisor proves the calling process runs under the registered primary
// CEO and writes the script file Run executes itself, so nothing written
// straight into the state directory ever reaches the board.
func PublishRun(h home.Home, req RunRequest) error {
	command, err := ReadRunCommand(req.CommandFile)
	if err != nil {
		return err
	}
	if err := CheckRunCommand(req.Shell, command); err != nil {
		return err
	}
	var mail *Mail
	if req.MessageFile != "" {
		if mail, err = ReadMail(req.MessageFile); err != nil {
			return err
		}
	}
	return sendPipeRequest(h.State, runPipeRequest{ID: req.ID, Title: req.Title, Shell: req.Shell, Admin: req.Admin, Cwd: req.Cwd, Command: command, Mail: mail})
}

// WithdrawRun takes a run item nobody ran off the board for the registered
// primary CEO, with its reason, over the supervisor's pipe.
func WithdrawRun(h home.Home, id, reason string) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: "withdraw-run", ID: id, Reason: reason})
}

// runPipeRequest is one request over the supervisor's pipe: a run item as goblins
// run-request sends it, or, named by Kind, an item only the registered CEO
// may put on the board (a question, a review record, an answer or a
// credential request), a run item it withdraws or a decision it logs under
// AFK mode, which the supervisor records only once the sending process is
// proven to be the CEO. AFK mode's switch (afk-on, afk-off) is the one kind
// the CEO may not send: the supervisor makes it only for a process proven to
// be the Overlord's own terminal. A helper is a goblin's ask for a helper
// goblin, which its own terminal proved before sending.
type runPipeRequest struct {
	Kind       string             `json:"kind,omitempty"`
	ID         string             `json:"id"`
	Reason     string             `json:"reason,omitempty"`
	Title      string             `json:"title"`
	Shell      string             `json:"shell"`
	Admin      bool               `json:"admin"`
	Cwd        string             `json:"cwd"`
	Command    string             `json:"command"`
	Mail       *Mail              `json:"mail,omitempty"`
	Question   *Question          `json:"question,omitempty"`
	Review     *Review            `json:"review,omitempty"`
	Answer     *ceoAnswer         `json:"answer,omitempty"`
	Credential *CredentialRequest `json:"credential,omitempty"`
	// AFK is a decision the CEO logs under AFK mode's authority.
	AFK *afk.Entry `json:"afk,omitempty"`
	// Asked is the Overlord's words when the CEO asks for his AFK switch at
	// his ask, as the CEO quotes them.
	Asked   string          `json:"asked,omitempty"`
	Helper  *HelperRequest  `json:"helper,omitempty"`
	Browser *BrowserRequest `json:"browser,omitempty"`
	// Step is a card's asker, or the CEO, acting on the card.
	Step *CredentialStep `json:"step,omitempty"`
	// Train is a landing a merge train asks to be logged as merged.
	Train *trainLanding `json:"train,omitempty"`
	// Recall is a question of the memory index.
	Recall *memory.RecallQuery `json:"recall,omitempty"`
}

// pipeReply is the supervisor's answer to one request over its pipe: why it
// was refused, or, for a helper, the helper it is starting.
type pipeReply struct {
	Error   string               `json:"error,omitempty"`
	Helper  *HelperStart         `json:"helper,omitempty"`
	Browser *BrowserLease        `json:"browser,omitempty"`
	Recall  *memory.RecallResult `json:"recall,omitempty"`
}

// acceptRunRequest records a run item that came over the pipe from process
// pid, connected at connected, once that process is proven to run under the
// registered primary CEO.
// Republishing an ID with the same content while its item still waits changes
// nothing; any other reuse of the ID is refused.
func (s *Service) acceptRunRequest(pid int, connected time.Time, req runPipeRequest) error {
	if s.Options.CEO == nil {
		return errors.New("this supervisor cannot verify the CEO")
	}
	identity, release, err := s.Options.CEO.identityOf(pid, connected)
	if err != nil {
		return err
	}
	defer release()
	cwd := req.Cwd
	if cwd == "" {
		cwd = s.Store.Home.Root
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return fmt.Errorf("the run's folder %s is not a directory", cwd)
	}
	now := time.Now().UTC()
	r := Run{ID: req.ID, Identity: identity, By: "ceo", Title: req.Title, Shell: req.Shell, Admin: req.Admin, Command: req.Command, Cwd: cwd, State: "ready", CreatedAt: now, ExpiresAt: now.Add(runLifetime), Mail: req.Mail}
	if err := validRun(r); err != nil {
		return err
	}
	runs := s.Store.Snapshot().Runs
	if i := slices.IndexFunc(runs, func(prior Run) bool { return prior.ID == r.ID }); i >= 0 {
		if prior := runs[i]; sameRun(prior, r) && prior.State == "ready" && now.Before(prior.ExpiresAt) {
			return nil
		}
		return errors.New("run ID already used; a re-run needs a new ID")
	}
	if err := s.Store.admitRun(r); errors.Is(err, ErrDeferred) {
		return fmt.Errorf("the board already holds %d run items waiting or running", maxRuns)
	} else if err != nil {
		return err
	}
	return nil
}

// ReadRunCommand reads the command a run item carries from its file, once.
func ReadRunCommand(path string) (string, error) {
	f, err := fsx.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRunCommand+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxRunCommand {
		return "", fmt.Errorf("the command file is over %d KiB", maxRunCommand>>10)
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}

func (s *Store) acceptRun(r Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validRun(r); err != nil {
		return err
	}
	if i := slices.IndexFunc(s.db.Runs, func(prior Run) bool { return prior.ID == r.ID }); i >= 0 {
		if !sameRun(s.db.Runs[i], r) {
			return errors.New("run ID already used")
		}
		return nil
	}
	// The script on disk must be exactly the command the CEO published.
	name, script := runScript(r)
	data, err := fsx.ReadFile(filepath.Join(runDir(s.Home.State, r), name))
	if err != nil || r.ScriptSum != runDigest(script) || runDigest(data) != r.ScriptSum {
		return errors.New("the run item's script file is missing or changed")
	}
	if len(s.db.Runs) >= maxRuns {
		done := slices.IndexFunc(s.db.Runs, func(old Run) bool { return old.State != "ready" && old.State != "running" })
		if done < 0 {
			return ErrDeferred
		}
		if err := fsx.RemoveAll(runDir(s.Home.State, s.db.Runs[done])); err != nil {
			return err
		}
		s.db.Runs = slices.Delete(s.db.Runs, done, done+1)
	}
	r.State, r.ExpiresAt = "ready", r.CreatedAt.Add(runLifetime)
	r.ExitCode, r.Output, r.Reason, r.RunAction, r.PID, r.Started, r.RanAt, r.FinishedAt = nil, "", "", "", 0, nil, nil, nil
	s.db.Runs = append(s.db.Runs, r)
	return s.save()
}

// withdrawRun takes the run item id, which nobody ran yet, off the board for
// the registered CEO, or a goblin's own once the goblin moved past it,
// keeping its reason on the item and in state/runs.audit;
// Run on it is refused from then on. Replacing an item is withdrawing it and
// publishing the new command under a new ID. An item the board made for the
// Overlord, a connection repair, a credential request's terminal or a Remote
// access fix, is not the CEO's to withdraw.
func (s *Store) withdrawRun(id, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 1900 {
		return errors.New("a withdrawal needs a reason of at most 1900 characters")
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return errors.New("no run item with that ID to withdraw")
	}
	r := &s.db.Runs[i]
	now := time.Now().UTC()
	switch {
	case r.ConnectionProject != "":
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the connection repair the Overlord asked for on %s; it is not the CEO's to withdraw", r.ID, r.ConnectionProject)
	case r.CredentialRequest != "":
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the terminal the Overlord opened for a credential request; it is not the CEO's to withdraw", r.ID)
	case r.RemoteFix != "":
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the command the Overlord ran from Remote access; it is not the CEO's to withdraw", r.ID)
	case r.ForMachine != "":
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the run the Overlord started from Devices for %s; it is not the CEO's to withdraw", r.ID, r.ForMachine)
	case r.Billing != nil:
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the GitHub billing consent the Overlord asked for; it is not the CEO's to withdraw", r.ID)
	case r.Update != nil:
		s.mu.Unlock()
		return fmt.Errorf("run item %s is the Overlord's Update to Code Goblins %s; it is not the CEO's to withdraw", r.ID, r.Update.To)
	case r.State != "ready":
		s.mu.Unlock()
		return fmt.Errorf("the run item is already %s, so it cannot be withdrawn", r.State)
	case !now.Before(r.ExpiresAt):
		s.mu.Unlock()
		return errors.New("the run item expired, so it cannot be withdrawn")
	}
	r.State, r.Reason, r.FinishedAt = "withdrawn", reason, &now
	withdrawn := *r
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := appendRunAudit(s.Home.State, withdrawn, "withdrawn "+reason, now); err != nil {
		return fmt.Errorf("the run item was withdrawn, but state/runs.audit was not written: %w", err)
	}
	return nil
}

// declineRun tells the asker of a command he skipped, or answered in words
// instead of running it, which the board closed as it took his press: a
// goblin in its own terminal, the CEO as a message. The close is recorded in
// state/runs.audit as a withdrawal is.
func (s *Service) declineRun(ctx context.Context, a Action) (Evaluation, error) {
	i := slices.IndexFunc(s.Store.Snapshot().Runs, func(r Run) bool { return r.ID == a.RunID && r.RunAction == a.ID })
	if i < 0 {
		return Evaluation{}, fmt.Errorf("%w: the run item is gone", ErrRejected)
	}
	r := s.Store.Snapshot().Runs[i]
	if err := appendRunAudit(s.Store.Home.State, r, "withdrawn "+r.Reason, time.Now().UTC()); err != nil {
		s.publish(err)
	}
	text := "The Overlord skipped your command " + r.ID + " (" + r.Title + ") from the Command Center. Go on without it."
	his := a.Kind == "run_answer"
	if his {
		text = "The Overlord answered your command " + r.ID + " (" + r.Title + ") instead of running it: " + a.Text
	}
	if r.Task == "" {
		if err := s.tellCEO(ctx, text, his); err != nil {
			return Evaluation{Reason: "Closed. The CEO could not be told: " + bounded(err.Error(), 300)}, nil
		}
		return Evaluation{Reason: "Closed, and the CEO was told."}, nil
	}
	if s.Options.CEO == nil {
		return Evaluation{Reason: "Closed. " + r.Task + " could not be told: message transport is unavailable."}, nil
	}
	deliver := s.Options.CEO.SendGoblin
	if his {
		deliver = s.Options.CEO.SendGoblinHis
	}
	if _, err := deliver(ctx, r.Task, r.Identity, text); err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
		return Evaluation{Reason: "Closed. " + r.Task + " could not be told: " + bounded(err.Error(), 300)}, nil
	}
	return Evaluation{Reason: "Closed, and " + r.Task + " was told."}, nil
}

// withdrawCEOUnwoken takes back the item that offers the Overlord the CEO's
// restart, while nobody ran it, once the CEO was told of its wakes.
func (s *Store) withdrawCEOUnwoken(reason string) error {
	var open []string
	s.mu.Lock()
	for _, r := range s.db.Runs {
		if r.CEOUnwoken != 0 && r.State == "ready" {
			open = append(open, r.ID)
		}
	}
	s.mu.Unlock()
	var err error
	for _, id := range open {
		// One the Overlord started, or that expired, since it was read is
		// no longer the supervisor's to take back.
		if withdrawErr := s.withdrawRun(id, reason); withdrawErr != nil && s.runReady(id) {
			err = errors.Join(err, withdrawErr)
		}
	}
	return err
}

// withdrawCEOStopped takes back the item that offers the Overlord to reopen a
// CEO the supervisor left stopped, while nobody acted on it, once a CEO runs
// again.
func (s *Store) withdrawCEOStopped(reason string) error {
	var open []string
	s.mu.Lock()
	for _, r := range s.db.Runs {
		if r.CEOStopped && r.State == "ready" {
			open = append(open, r.ID)
		}
	}
	s.mu.Unlock()
	var err error
	for _, id := range open {
		if withdrawErr := s.withdrawRun(id, reason); withdrawErr != nil && s.runReady(id) {
			err = errors.Join(err, withdrawErr)
		}
	}
	return err
}

// offersCEOReopen reports whether an item offering to reopen a CEO the
// supervisor left stopped still waits.
func (s *Store) offersCEOReopen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.db.Runs, func(r Run) bool { return r.CEOStopped && r.State == "ready" && time.Now().Before(r.ExpiresAt) })
}

// runReady reports whether run item id waits to be run.
func (s *Store) runReady(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.State == "ready" && time.Now().Before(r.ExpiresAt) })
}

// offeredCEORestart reports whether an item offers the CEO's restart for the
// untyped wake oldest now: one waiting or running, or one that ended within
// ceoWakeStuckAfter, so a restart that did not help is offered again only
// after as long a wait as the first, and an expired one at once.
func (s *Store) offeredCEORestart(oldest int, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.db.Runs, func(r Run) bool {
		if r.CEOUnwoken != oldest {
			return false
		}
		isRecent := r.FinishedAt != nil && now.Sub(*r.FinishedAt) < ceoWakeStuckAfter && r.State != "expired"
		return r.State == "ready" || r.State == "running" || isRecent
	})
}

// expireRuns closes each item nobody ran within its lifetime.
func (s *Store) expireRuns(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i := range s.db.Runs {
		// An Update item waits until a newer release or this build
		// replaces it.
		if r := &s.db.Runs[i]; r.State == "ready" && r.Update == nil && !now.Before(r.ExpiresAt) {
			r.State, r.Reason = "expired", "nobody ran it within 24 hours"
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save()
}

// pruneRuns drops finished, expired and withdrawn items, with their
// directories, a set time after they ended.
func (s *Store) pruneRuns(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.db.Runs[:0:0]
	for _, r := range s.db.Runs {
		ended := r.ExpiresAt
		if r.FinishedAt != nil {
			ended = *r.FinishedAt
		}
		if r.State == "ready" || r.State == "running" || now.Sub(ended) < finishedRunRetention {
			kept = append(kept, r)
			continue
		}
		if err := fsx.RemoveAll(runDir(s.Home.State, r)); err != nil {
			return err
		}
	}
	if len(kept) == len(s.db.Runs) {
		return nil
	}
	s.db.Runs = kept
	return s.save()
}

func (s *Store) markRunStarted(id, action string, started RunStarted) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.RunAction == action && r.State == "running" })
	if i < 0 {
		return fmt.Errorf("the running item %s is gone", id)
	}
	s.db.Runs[i].PID, s.db.Runs[i].Started, s.db.Runs[i].Terminal = started.PID, &started.Start, started.Terminal
	return s.save()
}

// markRunTerminal records that a running item's terminal runs, once Windows
// started an administrator's.
func (s *Store) markRunTerminal(id, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.RunAction == action && r.State == "running" })
	if i < 0 || s.db.Runs[i].Terminal {
		return nil
	}
	s.db.Runs[i].Terminal = true
	return s.save()
}

// finishRun records how a running item ended, in state, once: it reports
// false when the item already ended.
func (s *Store) finishRun(id, action, state string, code *int, output, reason string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.RunAction == action })
	if i < 0 || s.db.Runs[i].State != "running" {
		return false, nil
	}
	now := time.Now().UTC()
	r := &s.db.Runs[i]
	r.State, r.ExitCode, r.Output, r.Reason, r.FinishedAt = state, code, output, reason, &now
	return true, s.save()
}

// untoldRun records what the CEO is still to be told of how an item ended,
// or with text empty that it was told.
func (s *Store) untoldRun(id, action, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.RunAction == action })
	if i < 0 || s.db.Runs[i].Untold == text {
		return nil
	}
	s.db.Runs[i].Untold = text
	return s.save()
}

// noteRun adds a note to how an item ended.
func (s *Store) noteRun(id, action, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == id && r.RunAction == action })
	if i < 0 {
		return nil
	}
	if r := &s.db.Runs[i]; r.Reason == "" {
		r.Reason = note
	} else {
		r.Reason += "; " + note
	}
	return s.save()
}

// startRun starts the item the Overlord pressed Run on, in a terminal of
// exactly the shell it names, and returns once it is launched; finishRuns
// ends it.
func (s *Service) startRun(ctx context.Context, a Action) (Evaluation, error) {
	runs := s.Store.Snapshot().Runs
	i := slices.IndexFunc(runs, func(r Run) bool { return r.ID == a.RunID && r.Identity == a.Generation && r.RunAction == a.ID })
	if i < 0 {
		return Evaluation{}, fmt.Errorf("%w: the run item changed; nothing ran", ErrRejected)
	}
	r := runs[i]
	dir := runDir(s.Store.Home.State, r)
	name, _ := runScript(r)
	script := filepath.Join(dir, name)
	var started RunStarted
	data, err := fsx.ReadFile(script)
	switch {
	case err != nil || runDigest(data) != r.ScriptSum:
		err = errors.New("its script file is missing or changed")
	case s.Options.Runs == nil:
		err = errors.New("this supervisor cannot start run terminals")
	case r.Update != nil:
		// The command an Update item runs reads this grant as the
		// Overlord's click, which no terminal of his opened.
		if err = grantUpdate(s.Store.Home.State, r); err == nil {
			started, err = s.Options.Runs.Launch(ctx, RunLaunch{Shell: r.Shell, Script: script, Dir: dir, Cwd: r.Cwd, Hidden: true})
		}
	default:
		started, err = s.Options.Runs.Launch(ctx, RunLaunch{Shell: r.Shell, Admin: r.Admin, Script: script, Dir: dir, Cwd: r.Cwd})
	}
	if err != nil {
		reason := "it could not start: " + err.Error()
		return Evaluation{}, errors.Join(fmt.Errorf("%w: nothing ran, %s", ErrRejected, reason), s.completeRun(ctx, r, nil, reason))
	}
	if err := s.Store.markRunStarted(r.ID, r.RunAction, started); err != nil {
		return Evaluation{}, err
	}
	return Evaluation{Reason: "The run started."}, nil
}

// finishRuns ends each running item whose command finished, keeping what its
// terminal shows, whose terminal closed before it did, or whose elevation
// Windows did not start, and one whose Run ended without recording a launch.
// It marks an administrator's item's terminal running once Windows started
// it, and closes the terminal of an item that ended, on the pass after it
// ended: the boards hear how the item ended first, so a card shows its end
// rather than its terminal closing under it.
func (s *Service) finishRuns(ctx context.Context) error {
	var errs error
	d := s.Store.Snapshot()
	for _, r := range d.Runs {
		if r.State != "running" {
			if r.Started != nil && r.Update == nil {
				if terminal, err := host.ReadRecord(runDir(s.Store.Home.State, r), runTerminal); err == nil && host.Running(terminal) {
					errs = errors.Join(errs, closeRunTerminal(terminal))
				}
			}
			continue
		}
		if r.Started == nil {
			if !slices.ContainsFunc(d.Actions, func(a Action) bool { return a.ID == r.RunAction && (a.Status == "queued" || a.Status == "running") }) {
				errs = errors.Join(errs, s.completeRun(ctx, r, nil, "its start was interrupted, so whether its terminal opened is unknown"))
			}
			continue
		}
		dir := runDir(s.Store.Home.State, r)
		// A terminal that runs is the item's process: an administrator's
		// helper only waits for it.
		terminal, terminalErr := host.ReadRecord(dir, runTerminal)
		alive := runProcessAlive(r.PID, *r.Started)
		if terminalErr == nil {
			alive = host.Running(terminal)
		}
		if code, ok := readRunExit(dir); ok {
			if terminalErr == nil {
				errs = errors.Join(errs, keepRunScreen(dir, terminal))
			}
			errs = errors.Join(errs, s.completeRun(ctx, r, &code, ""))
		} else if declined, err := fsx.ReadFile(filepath.Join(dir, "declined.txt")); err == nil {
			errs = errors.Join(errs, s.completeRun(ctx, r, nil, "Windows did not start it elevated: "+bounded(strings.TrimSpace(string(declined)), 300)))
		} else if !alive {
			// The run may have written its exit code just before it ended.
			if code, ok := readRunExit(dir); ok {
				errs = errors.Join(errs, s.completeRun(ctx, r, &code, ""))
			} else {
				errs = errors.Join(errs, s.completeRun(ctx, r, nil, "its terminal closed before the command finished"))
			}
		} else if terminalErr == nil && !r.Terminal {
			errs = errors.Join(errs, s.Store.markRunTerminal(r.ID, r.RunAction))
		}
	}
	return errs
}

// keepRunScreen keeps what an item's terminal shows as the item's output:
// once its command ended, while its runner waits for that, or as he stops it.
func keepRunScreen(dir string, terminal host.Record) error {
	rows, err := host.ReadScreen(terminal)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(filepath.Join(dir, "output.log"), []byte(host.ScreenTail(rows, 0)))
}

// closeRunTerminal asks an item's terminal to end everything in it, without
// waiting for its host to go.
func closeRunTerminal(terminal host.Record) error {
	client, err := host.Dial(terminal)
	if err != nil {
		return err
	}
	return errors.Join(client.CloseTerminal(), client.Close())
}

// stopRun ends the command the Overlord pressed Stop on: it keeps what its
// terminal shows and records the item stopped, and finishRuns closes the
// terminal and everything in it on its next pass. A command that finished
// meanwhile keeps its exit code.
func (s *Service) stopRun(ctx context.Context, a Action) (Evaluation, error) {
	runs := s.Store.Snapshot().Runs
	i := slices.IndexFunc(runs, func(r Run) bool { return r.ID == a.RunID && r.Identity == a.Generation && r.State == "running" })
	if i < 0 {
		return Evaluation{}, fmt.Errorf("%w: the command already ended", ErrRejected)
	}
	r := runs[i]
	dir := runDir(s.Store.Home.State, r)
	terminal, err := host.ReadRecord(dir, runTerminal)
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: its terminal is not running", ErrRejected)
	}
	kept := keepRunScreen(dir, terminal)
	var ended error
	if code, ok := readRunExit(dir); ok {
		ended = s.completeRun(ctx, r, &code, "")
	} else {
		ended = s.endRun(ctx, r, "stopped", nil, "the Overlord stopped it")
	}
	return Evaluation{Reason: "Stopped."}, errors.Join(kept, ended)
}

func runProcessAlive(pid int, start time.Time) bool {
	entries, err := proc.Ancestry(pid, 1)
	return err == nil && len(entries) == 1 && entries[0].Start.Equal(start)
}

// completeRun records how an item ended by its exit code, or failed with
// reason when it has none.
func (s *Service) completeRun(ctx context.Context, r Run, code *int, reason string) error {
	state := "failed"
	if code != nil && *code == 0 {
		state = "succeeded"
	}
	return s.endRun(ctx, r, state, code, reason)
}

// endRun records how an item ended, in state, appends its audit line and
// hands the result to the CEO as its answer, so the CEO continues without
// asking whether it worked. The full output stays on the item.
func (s *Service) endRun(ctx context.Context, r Run, state string, code *int, reason string) error {
	// A credential request takes no save between its terminal ending and the
	// terminal's rows being checked.
	if r.CredentialRequest != "" {
		s.credentialSaves.Lock()
		defer s.credentialSaves.Unlock()
	}
	output := readRunOutput(runDir(s.Store.Home.State, r))
	ended, err := s.Store.finishRun(r.ID, r.RunAction, state, code, output, reason)
	if err != nil || !ended {
		return err
	}
	exit := "none"
	if code != nil {
		exit = strconv.Itoa(*code)
	}
	err = appendRunAudit(s.Store.Home.State, r, exit, time.Now().UTC())
	if r.Billing != nil {
		s.finishBillingRepair(r, state)
		return err
	}
	// A credential request's terminal tells the CEO the names it stored.
	if r.CredentialRequest != "" {
		s.credentialTerminalEnded(r, code)
		return err
	}
	// A Remote access fix ends on the setting that ran it, which reads its
	// row again; nobody asked for it, so nobody is told.
	if r.RemoteFix != "" {
		return err
	}
	if r.ConnectionProject != "" {
		// A project the snapshots no longer list has nothing to check again.
		_ = s.connectors().Refresh(connections.RefreshProject, r.ConnectionProject)
	}
	// An update that did not install gets an item of its own again while
	// its release is still the newest.
	if r.Update != nil && (code == nil || *code != 0) {
		s.lookAgain()
	}
	// The Dev Drive's next step follows the one that ended.
	if r.DevDrive != "" {
		s.devDriveAgain()
	}
	// A goblin's own command answers the goblin that asked for it.
	if r.Task != "" {
		why := bounded(strings.Join(strings.Fields(r.Title), " "), 200)
		text := fmt.Sprintf("The Overlord ran your command (%s), and it did not finish: %s.", why, reason)
		if code != nil {
			text = fmt.Sprintf("The Overlord ran your command (%s); it finished with exit code %d.", why, *code)
		}
		delivery := errors.New("no goblin transport")
		if s.Options.CEO != nil {
			_, delivery = s.Options.CEO.SendGoblin(ctx, r.Task, r.Identity, text)
		}
		if delivery != nil && !errors.Is(delivery, fleet.ErrQueuedForToolCall) {
			err = errors.Join(err, s.Store.noteRun(r.ID, r.RunAction, "the goblin could not be told: "+bounded(delivery.Error(), 300)))
		}
		return err
	}
	text := fmt.Sprintf("Run item %s (%s) did not finish: %s.", r.ID, r.Title, reason)
	if code != nil {
		text = fmt.Sprintf("Run item %s (%s) finished with exit code %d.", r.ID, r.Title, *code)
	}
	if output != "" {
		text += " The output ends: " + tail(output, 1500)
	}
	if r.By == "ceo" && !s.Store.ceoLive() {
		return errors.Join(err, s.Store.untoldRun(r.ID, r.RunAction, text))
	}
	delivery := s.tellCEO(ctx, text, false)
	if r.By == "ceo" && (errors.Is(delivery, ErrRejected) || errors.Is(delivery, ErrDeferred)) {
		return errors.Join(err, s.Store.untoldRun(r.ID, r.RunAction, text))
	}
	if delivery != nil {
		err = errors.Join(err, s.Store.noteRun(r.ID, r.RunAction, "the CEO could not be told: "+bounded(delivery.Error(), 300)))
	}
	return err
}

// retellRuns tells the CEO, while one runs, how each of its items ended that
// no CEO was told of. A result stays untold only while nothing of it was
// sent: one that may have reached the CEO is noted and never typed again.
func (s *Service) retellRuns(ctx context.Context) error {
	var errs error
	for _, r := range s.Store.Snapshot().Runs {
		if r.By != "ceo" || r.Untold == "" {
			continue
		}
		delivery := s.tellCEO(ctx, r.Untold, false)
		if errors.Is(delivery, ErrDeferred) {
			continue
		}
		if errors.Is(delivery, ErrRejected) {
			return errors.Join(errs, delivery)
		}
		if delivery != nil {
			errs = errors.Join(errs, s.Store.noteRun(r.ID, r.RunAction, "the CEO could not be told: "+bounded(delivery.Error(), 300)))
		}
		errs = errors.Join(errs, s.Store.untoldRun(r.ID, r.RunAction, ""))
	}
	return errs
}

// tellCEO sends a run's result to the CEO registered now, which may have
// restarted since it created the item. A result submitted behind the CEO's
// turn is told: the CEO takes it when the turn ends, and until then the board
// keeps it among the notices that turn's queue holds (holdsUnrecorded). An
// error that is ErrRejected sent nothing; any other may have reached the CEO.
func (s *Service) tellCEO(ctx context.Context, text string, his bool) error {
	told, err := s.sendToCEO(ctx, text, his)
	if err == nil && told.Awaiting != nil && told.Awaiting.IsHeld {
		// The notice was told whether or not that record is saved.
		if heldErr := s.Store.holdNotice(*told.Awaiting); heldErr != nil {
			s.publish(heldErr)
		}
	}
	return err
}

// sendToCEO is tellCEO for a delivery that keeps how it went, such as one the
// CEO takes as its turn ends. One from him keeps his mark on the terminal the
// CEO's next screen is bound to.
func (s *Service) sendToCEO(ctx context.Context, text string, his bool) (Evaluation, error) {
	if s.Options.CEO == nil {
		return Evaluation{}, errors.New("no CEO transport")
	}
	file, err := openPrimary(filepath.Join(s.Store.Home.State, "primary.json"))
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: no CEO is registered", ErrRejected)
	}
	_, identity, err := decodePrimary(file)
	_ = file.Close()
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: the CEO registration is unreadable", ErrRejected)
	}
	if his {
		return s.Options.CEO.Send(ctx, identity, text)
	}
	return s.Options.CEO.SendNotice(ctx, identity, text)
}

func tail(text string, n int) string {
	if len(text) <= n {
		return text
	}
	text = text[len(text)-n:]
	for len(text) > 0 && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return "..." + text
}

// readRunExit reads the exit code a run writes when its command finishes.
func readRunExit(dir string) (int, bool) {
	data, err := fsx.ReadFile(filepath.Join(dir, "exit.txt"))
	if err != nil {
		return 0, false
	}
	code, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(data), "\xef\xbb\xbf")))
	return code, err == nil
}

// runOutput answers what a run printed so far, so its card shows the command
// as it runs; a run that ended answers the output it kept.
func (h *HTTP) runOutput(w http.ResponseWriter, r *http.Request) {
	id, found := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/runs/"), "/output")
	if !found || id == "" || strings.Contains(id, "/") {
		apiError(w, 404, "Unknown run")
		return
	}
	for _, run := range h.Service.Store.Snapshot().Runs {
		if run.ID != id {
			continue
		}
		if run.Billing != nil && offMachine(r, h.Host) != "" {
			apiError(w, http.StatusForbidden, "GitHub billing consent output stays on this PC.")
			return
		}
		output := run.Output
		if run.State == "running" {
			output = readRunOutput(runDir(h.Service.Store.Home.State, run))
		}
		respond(w, 200, struct {
			Output string `json:"output"`
			State  string `json:"state"`
		}{output, run.State})
		return
	}
	apiError(w, 404, "Unknown run")
}

// readRunOutput reads the end of what a run printed.
func readRunOutput(dir string) string {
	f, err := fsx.Open(filepath.Join(dir, "output.log"))
	if err != nil {
		return ""
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxRunOutput {
		if _, err := f.Seek(info.Size()-maxRunOutput, io.SeekStart); err != nil {
			return ""
		}
	}
	data, _ := io.ReadAll(io.LimitReader(f, maxRunOutput))
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	for len(text) > 0 && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return strings.ToValidUTF8(text, "?")
}

// appendRunAudit records how a run item ended in state/runs.audit: when, the
// item, the SHA-256 of exactly its script file, and its outcome: the exit
// code, none when it did not finish, or withdrawn and the CEO's reason.
func appendRunAudit(stateDir string, r Run, outcome string, now time.Time) error {
	f, err := fsx.OpenAppend(filepath.Join(stateDir, "runs.audit"), 0600)
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintf(f, "%s %s %s %s\n", now.Format(time.RFC3339), r.ID, r.ScriptSum, strings.Join(strings.Fields(outcome), " "))
	return errors.Join(werr, f.Close())
}

// runShellPath finds exactly the shell an item names, never another one:
// Windows PowerShell 5.1 under SystemRoot, PowerShell 7 as pwsh on PATH, and
// Git Bash as the bash.exe Git for Windows installs beside its git.exe. The
// bash.exe under SystemRoot is WSL and never runs an item.
func runShellPath(shell string, lookPath func(string) (string, error), exists func(string) bool, systemRoot string) (string, error) {
	switch shell {
	case "powershell":
		path := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if systemRoot == "" || !exists(path) {
			return "", errors.New("Windows PowerShell 5.1 is not installed")
		}
		return path, nil
	case "pwsh":
		path, err := lookPath("pwsh")
		if err != nil {
			return "", errors.New("PowerShell 7 (pwsh) is not on PATH")
		}
		return path, nil
	case "bash":
		git, err := lookPath("git")
		if err != nil {
			return "", errors.New("Git Bash is not installed: git is not on PATH")
		}
		// git.exe sits in cmd, bin or mingw64\bin under the Git folder.
		root := filepath.Dir(filepath.Dir(git))
		if strings.EqualFold(filepath.Base(root), "mingw64") {
			root = filepath.Dir(root)
		}
		path := filepath.Join(root, "bin", "bash.exe")
		inSystemRoot := systemRoot != "" && fsx.HasPathPrefix(path, filepath.Clean(systemRoot)+string(filepath.Separator))
		if inSystemRoot || !exists(path) {
			return "", fmt.Errorf("Git Bash is not installed beside %s", git)
		}
		return path, nil
	}
	return "", fmt.Errorf("unknown shell %q", shell)
}
