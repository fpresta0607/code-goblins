package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// AFK mode is the Overlord's switch for running the fleet while he is away.
// The supervisor is the only writer of it: it turns the switch for a process
// it has proven is his own terminal, and for one it has proven is the
// registered CEO when the request carries the words he asked for it with,
// logs a decision for a process it has proven is the registered CEO, records
// each item that waits on him as held, and hands the board nothing to
// announce while the switch is on (announce.go).
//
// The proof names its adversary: an agent that follows its contract and tries
// the command, the pipe or a wrapper around either. Every process of this
// Windows user can still write state/afk.json itself, which is the same
// boundary the board's other items have (docs/native-board.md).
//
// A switch at his ask proves who asks, never whose words those are: the CEO
// quotes them, and the supervisor cannot tell an ask of his from one the CEO
// misread or was handed by a goblin, a page or a tool's output. The CEO's
// contract stands there, and the switch, the log, the board and the report
// keep the words, so he sees what it was switched for.

// gateAgentVariable is set by no-mistakes on every agent it starts for a gate
// step.
const gateAgentVariable = "NO_MISTAKES_GATE"

// agentHarnesses are the programs an agent runs as, by executable name: each
// harness the fleet starts, kimi, which it no longer starts but which is still
// an agent wherever it runs, and node, which runs the ones installed as npm
// scripts.
var agentHarnesses = []string{string(harness.Claude), string(harness.Codex), string(harness.Pi), "kimi", "node"}

// agentVariables are environment variables a harness sets for every command
// it runs: Claude Code's own, and the one agents share to say a command is
// theirs.
var agentVariables = []string{"CLAUDECODE", "AI_AGENT"}

// IsAgentSessionVariable says name is one a harness sets for every command it
// runs, which harnessMark reads as an agent's session when the command's
// parents were cut off. A process that is no agent's session, such as goblins
// serve, forgets them from whoever started it, so the commands it runs are
// not refused as an agent's.
func IsAgentSessionVariable(name string) bool {
	return slices.ContainsFunc(agentVariables, func(variable string) bool { return strings.EqualFold(name, variable) })
}

// desktopPrograms are the programs a terminal of the Overlord's own is opened
// from, by executable name: the Windows desktop and Windows Terminal. A command
// whose parents reach neither had them cut off on the way.
var desktopPrograms = []string{"explorer", "windowsterminal"}

// sshPrograms are the programs OpenSSH's server runs a session under, by
// executable name: sshd-session for each session since OpenSSH 9.8, and sshd
// itself before.
var sshPrograms = []string{"sshd-session", "sshd"}

// onlyHis ends every refusal of the switch with who makes it.
const onlyHis = ": he turns it on or off from a terminal or a board of his own, and the registered CEO only at his ask, with his words"

// SwitchAFK asks the supervisor to turn AFK mode on or off for the process
// that calls it. The supervisor makes the switch only once it has proven that
// process runs in a terminal of the Overlord's own.
func SwitchAFK(h home.Home, on bool) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: afkSwitchKind(on)})
}

// SwitchAFKAtHisAsk asks the supervisor to turn AFK mode on or off for the
// registered CEO, which makes the switch at the Overlord's ask: asked is his
// words as the CEO quotes them. The supervisor makes the switch only once it
// has proven the calling process runs under that CEO.
func SwitchAFKAtHisAsk(h home.Home, on bool, asked string) error {
	asked, err := afk.HisWords(asked)
	if err != nil {
		return err
	}
	return sendPipeRequest(h.State, runPipeRequest{Kind: afkSwitchKind(on), Asked: asked})
}

func afkSwitchKind(on bool) string {
	if on {
		return "afk-on"
	}
	return "afk-off"
}

// LogAFKDecision records a decision the registered CEO made under AFK mode's
// authority, with its evidence. The supervisor writes the line only once it
// has proven the calling process runs under that CEO.
func LogAFKDecision(h home.Home, entry afk.Entry) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: "afk-log", AFK: &entry})
}

// StrikeAFKLine strikes through the line the registered CEO logged at at by
// mistake, with its reason. The supervisor writes the strike only once it has
// proven the calling process runs under that CEO.
func StrikeAFKLine(h home.Home, at time.Time, reason string) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: "afk-strike", AFK: &afk.Entry{Item: at.UTC().Format(time.RFC3339Nano), Evidence: reason}})
}

// SettleAFKLine settles the line the registered CEO left for the Overlord at
// at, which it saw to later in the stretch, with what became of it. The
// supervisor writes the settle only once it has proven the calling process
// runs under that CEO.
func SettleAFKLine(h home.Home, at time.Time, how string) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: "afk-settle", AFK: &afk.Entry{Item: at.UTC().Format(time.RFC3339Nano), Evidence: how}})
}

// asker is what asked the supervisor for something that is the Overlord's
// alone, as a refusal words it: the command at the other end of the pipe, or
// the program that shows the board.
type asker struct {
	// what opens the supervisor's own words for a refusal with whose act it
	// is, and only ends them with who may do it. They say what the supervisor
	// found, for the CEO and for an agent that tried.
	what, only string
	// runs opens the words that say where what asked runs.
	runs string
	// unread and unproven are the whole refusal when the supervisor could not
	// read what asked, and when nothing marks it an agent's and nothing
	// proves it his. The Overlord himself meets those two in a terminal, so a
	// command's are one short sentence each that says what to do.
	unread, unproven string
	// say is the one short sentence a board shows the Overlord whatever the
	// supervisor found, since a board is where he reads it: what to do
	// instead, and nothing of how a board is proven. sayInWindow is that
	// sentence in his desktop window, which cannot send him to itself. A
	// command has neither.
	say, sayInWindow string
	// isSSHHis takes an SSH session as his terminal too, for a quit alone: the
	// board's Leave quits a machine of his over SSH (#3314), and a session
	// signed in as his account already reaches every process there, so the
	// quit adds no reach. Only his account reaches the pipe.
	isSSHHis bool
}

// refuse is the supervisor's own words for a refusal: whose act it is, what
// it found and who may do it.
func (who asker) refuse(found string) error {
	return errors.New(who.what + ", and " + found + who.only)
}

const afkWhat = "AFK mode is the Supreme Overlord's switch"

// reopenTheWindow opens what a board in his desktop window tells the Overlord
// when the supervisor refuses that window.
const reopenTheWindow = "Quit the window from its tray icon, open Code Goblins again from the Start menu, then "

// askingCommand asks for AFK mode's switch from a terminal.
var askingCommand = asker{
	what:     afkWhat,
	only:     onlyHis,
	runs:     "this command runs",
	unread:   "AFK mode did not switch, because this terminal could not be read, as one run as administrator cannot: run it in PowerShell or cmd without administrator rights, or switch it in the Code Goblins window",
	unproven: "AFK mode did not switch, because nothing says this terminal is the Overlord's own: run it in PowerShell or cmd, or switch it in the Code Goblins window",
}

// boardAsker is an asker that is the program that shows a board.
func boardAsker(what, only, say, sayInWindow string) asker {
	who := asker{what: what, only: only, runs: "the program that shows this board runs", say: say, sayInWindow: sayInWindow}
	who.unread = what + ", and the supervisor could not read the program that shows this board, as it cannot one run as administrator, so nothing says it is his" + only
	who.unproven = what + ", and nothing proves the program that shows this board is his: it is not this home's own desktop window, its parents stop short of the desktop, and it holds no grant this home gave that browser" + only
	return who
}

// switchingBoard asks for AFK mode's switch from a board, to turn it on or
// off.
func switchingBoard(on bool) asker {
	command := "goblins afk off"
	if on {
		command = "goblins afk on"
	}
	return boardAsker(afkWhat, onlyHis, "Switch AFK in the Code Goblins window, or run "+command+" in PowerShell.", reopenTheWindow+"switch AFK there.")
}

var (
	askingBoard = switchingBoard(true)
	// updatingBoard asks for the Update item: updating Code Goblins is his
	// alone, in AFK mode or out of it.
	updatingBoard = boardAsker("Updating Code Goblins is the Supreme Overlord's alone", ": he presses Update on a board of his own, or runs goblins update in a terminal of his own", "Press Update in the Code Goblins window, or run goblins update in PowerShell.", reopenTheWindow+"press Update there.")
)

// overlordsTerminal proves the process pid, which was running at connected,
// runs in a terminal of the Overlord's own, and says which. A refusal is in
// who's words.
func (s *Service) overlordsTerminal(pid int, connected time.Time, who asker) (string, error) {
	ancestry, _, err := s.unmarked(pid, connected, who)
	if err != nil {
		return "", err
	}
	// The same cut with an agent's variables removed too, as Git Bash's env
	// leaves a command, has nothing left that marks an agent. Parents that
	// stop short of the desktop prove nothing, and Git Bash cuts the
	// Overlord's own the same way, so the refusal says what to do.
	isOverSSH := who.isSSHHis && slices.ContainsFunc(ancestry, func(entry proc.Entry) bool {
		return slices.Contains(sshPrograms, strings.TrimSuffix(strings.ToLower(entry.ExeBase), ".exe"))
	})
	if fromDesktop(ancestry) < 0 && !isOverSSH {
		return "", errors.New(who.unproven)
	}
	// The command itself is the first entry; the shell it was typed in is
	// the next.
	shell := ancestry[min(1, len(ancestry)-1)]
	return fmt.Sprintf("his own terminal (%s pid %d)", shell.ExeBase, shell.PID), nil
}

// unmarked reads the process pid, which was running at asked, and returns its
// parents, itself first, and its environment once nothing in them marks it
// as an agent's: a goblin's or a gate agent's environment, the registered CEO
// among its ancestors, a terminal the fleet runs an agent in, or an agent
// harness above it. A process it cannot read is refused too, and one that is
// marked is returned with its refusal, for the caller to say where it was
// met. It proves nothing his: no mark is only the lack of one, and what
// proves a process the Overlord's is its caller's to find.
func (s *Service) unmarked(pid int, asked time.Time, who asker) ([]proc.Entry, []string, error) {
	ancestry, env, err := s.inspect(pid)
	// A process that started after the request took the PID of the one that
	// sent it, and proves nothing. A terminal run as administrator is one the
	// supervisor cannot read, and it is the Overlord who meets that.
	if err != nil || len(ancestry) == 0 || ancestry[0].Start.After(asked) {
		return nil, nil, errors.New(who.unread)
	}
	if where := agentMark(s.Store.Home.State, ancestry, env); where != "" {
		return ancestry, env, who.refuse(who.runs + " " + where)
	}
	return ancestry, env, nil
}

// agentMark says where a process with these parents, itself first, and this
// environment runs when something marks it as an agent's, and is empty when
// nothing does: a goblin's or a gate agent's environment, the home's
// registered CEO among its parents, a terminal the fleet runs an agent in, or
// an agent harness above it or in its environment.
func agentMark(stateDir string, ancestry []proc.Entry, env []string) string {
	switch {
	case environmentValue(env, harness.RoleVariable) == harness.RoleGoblin:
		return "in a goblin's terminal"
	case environmentValue(env, gateAgentVariable) != "":
		return "as a gate agent"
	}
	if primary, _, err := readPrimary(stateDir); err == nil && descendsFrom(ancestry, primary.Process) {
		return fmt.Sprintf("under the registered CEO (%s pid %d)", primary.Agent, primary.Process.PID)
	}
	if id := environmentValue(env, host.IDVariable); id != "" {
		return "in native terminal " + id + ", which runs the CEO or a goblin"
	}
	if environmentValue(env, "HERDR_PANE_ID") != "" {
		return "in a Herdr pane, where the CEO or a goblin runs"
	}
	return harnessMark(ancestry, env)
}

// harnessMark says which agent harness runs a process with these parents,
// itself first, and this environment, and is empty when none does.
func harnessMark(ancestry []proc.Entry, env []string) string {
	for _, entry := range ancestry {
		if slices.Contains(agentHarnesses, strings.TrimSuffix(strings.ToLower(entry.ExeBase), ".exe")) {
			return fmt.Sprintf("under an agent harness (%s pid %d)", entry.ExeBase, entry.PID)
		}
	}
	// A command whose parents are cut off, as Git Bash's timeout leaves one,
	// has no harness left among its ancestors; what the harness put in its
	// environment is still there.
	for _, name := range agentVariables {
		if environmentValue(env, name) != "" {
			return "under an agent harness (its environment carries " + name + ")"
		}
	}
	return ""
}

// UpdaterRefusal says why the process with these parents, itself first, and
// this environment may not update Code Goblins from a release, or nothing
// when it may: an update is the Supreme Overlord's alone, so whatever marks
// the process as an agent's refuses it, as AFK mode's switch refuses it, and
// so do parents that stop short of the desktop, where nothing says the
// terminal is his.
func UpdaterRefusal(stateDir string, ancestry []proc.Entry, env []string) error {
	const only = ": he runs goblins update in a terminal of his own, or presses Update in the Command Center"
	// The Overlord himself meets the first and the last of these, so each is
	// one short sentence that says what to do.
	if len(ancestry) == 0 {
		return errors.New("Code Goblins did not update, because this terminal could not be read: run goblins update in PowerShell or cmd, or press Update in the Code Goblins window")
	}
	if where := agentMark(stateDir, ancestry, env); where != "" {
		return errors.New("updating Code Goblins is the Supreme Overlord's alone, and this command runs " + where + only)
	}
	if fromDesktop(ancestry) < 0 {
		return errors.New("Code Goblins did not update, because nothing says this terminal is the Overlord's own: run goblins update in PowerShell or cmd, or press Update in the Code Goblins window")
	}
	return nil
}

// fromDesktop is where a process's parents reach the Windows desktop or
// Windows Terminal, or -1 when they stop short of both.
func fromDesktop(ancestry []proc.Entry) int {
	return slices.IndexFunc(ancestry, func(entry proc.Entry) bool {
		return slices.Contains(desktopPrograms, strings.TrimSuffix(strings.ToLower(entry.ExeBase), ".exe"))
	})
}

// inspect reads the process pid: its parents, itself first, and its
// environment.
func (s *Service) inspect(pid int) ([]proc.Entry, []string, error) {
	if s.Options.InspectCaller != nil {
		return s.Options.InspectCaller(pid)
	}
	ancestry, err := proc.Ancestry(pid, 32)
	if err != nil {
		return nil, nil, err
	}
	env, err := proc.Environment(pid)
	return ancestry, env, err
}

// ceoAtHisAsk proves the process pid, which was running at connected, runs
// under the registered primary CEO and is neither a goblin's nor a gate
// agent's, and says who it is. The registration stays open, so it cannot
// change, until release is called. It is the proof of a switch whose request
// carries the words the Overlord asked for it with: who asks is proven here,
// and whose words those are is not.
func (s *Service) ceoAtHisAsk(ctx context.Context, pid int, connected time.Time) (string, func(), error) {
	refuse := func(why string) (string, func(), error) {
		return "", nil, errors.New("AFK mode is the Supreme Overlord's switch, and " + why + onlyHis)
	}
	_, env, err := s.inspect(pid)
	switch {
	case err != nil:
		return refuse("the supervisor could not read the process that asked for it with his words")
	case environmentValue(env, harness.RoleVariable) == harness.RoleGoblin:
		return refuse(askingCommand.runs + " in a goblin's terminal")
	case environmentValue(env, gateAgentVariable) != "":
		return refuse(askingCommand.runs + " as a gate agent")
	case s.Options.CEO == nil:
		return refuse("this supervisor cannot verify the CEO")
	}
	_, release, err := s.Options.CEO.identityOf(pid, connected)
	if err != nil {
		return refuse("the supervisor could not prove the process that asked for it with his words is the registered CEO's (" + err.Error() + ")")
	}
	primary, _, err := readPrimary(s.Store.Home.State)
	if err != nil {
		release()
		return refuse("the supervisor could not read who the registered CEO is (" + err.Error() + ")")
	}
	return fmt.Sprintf("the CEO at his ask (%s pid %d)", primary.Agent, primary.Process.PID), release, nil
}

// switchAFK turns AFK mode on or off for the process at the other end of the
// pipe: once that process is proven to be the Overlord's own terminal, or,
// when the request carries the words he asked for the switch with, once it is
// proven to be the registered CEO's.
func (s *Service) switchAFK(ctx context.Context, pid int, connected time.Time, on bool, asked string) error {
	if asked == "" {
		from, err := s.overlordsTerminal(pid, connected, askingCommand)
		if err != nil {
			return err
		}
		return s.switchAFKAs(from, "", on)
	}
	asked, err := afk.HisWords(asked)
	if err != nil {
		return err
	}
	by, release, err := s.ceoAtHisAsk(ctx, pid, connected)
	if err != nil {
		return err
	}
	defer release()
	return s.switchAFKAs(by, asked, on)
}

// switchedSays opens the CEO's notice of a switch with who made it: the
// Overlord from where he did, or the CEO at his ask with his words.
func switchedSays(from, asked, to string) string {
	if asked == "" {
		return "the Overlord turned AFK mode " + to + " from " + from
	}
	return "AFK mode was turned " + to + " " + afk.SwitchedBy(from, asked)
}

// switchAFKAs turns AFK mode on or off for who its caller has proven asks: the
// Overlord from a terminal or a board of his own, which from names, or the
// registered CEO at his ask, which from names with his words in asked. It
// waits on no program: the allowance it keeps is the supervisor's last
// reading, and the free disk it keeps beside it is one system call. Turning
// it on removes the report of the stretch before and tells the CEO through
// its wake queue; turning it off keeps the report of the stretch first, so a
// stretch never ends without one, and tells the CEO to write it into its
// terminal. Its caller holds runRequests.
func (s *Service) switchAFKAs(from, asked string, on bool) error {
	stateDir := s.Store.Home.State
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	current, err := afk.Read(stateDir)
	if err != nil {
		// His off always works: it puts a switch that cannot be read back to
		// off. His on does not, since it would guess at what the switch held,
		// and the CEO's switch does neither: the reset is his alone.
		if on || asked != "" {
			return err
		}
		if err := afk.Reset(stateDir, from, err, time.Now()); err != nil {
			return err
		}
		return s.afkNotice("the Overlord reset AFK mode to off from " + from + ": its switch could not be read, so there is no report of the stretch it may have held, and state/afk.audit keeps what was logged. He is back and decides again, so the standing rules apply.")
	}
	if on == current.On {
		if on {
			return nil
		}
		return afk.ErrNotOn
	}
	now := time.Now().UTC()
	allowance := s.heldAllowance(now)
	if on {
		if asked == "" {
			_, _, err = afk.TurnOn(stateDir, from, allowance, now)
		} else {
			_, _, err = afk.TurnOnAtHisAsk(stateDir, from, asked, allowance, now)
		}
		if err != nil {
			return err
		}
		kept := s.keepAFKDisk()
		// What the board's view kept of the stretch before goes with its
		// report.
		s.reads.forget(afkLogKind+current.Session, filepath.Join(stateDir, "afk.audit"))
		if err := s.afkNotice(switchedSays(from, asked, "on") + ": he is away until he turns it off, and nothing prompts him meanwhile. Answer every decision yourself with your recommendation, act on it and log it. Ask him nothing and hold nothing for him: a step only he can take gets a backlog row and a goblins afk log --kind his line, which becomes one card in his Command Center when he is back, and the work goes around it. A goblin's Scrawl page reaches you as its question: read the page and answer it with goblins answer. Its terms stand above this queue."); err != nil {
			return err
		}
		return kept
	}
	current.Ended, current.EndedFrom, current.EndedAsked = now, from, asked
	report := s.afkReport(current, allowance)
	if err := afk.SaveReport(stateDir, report); err != nil {
		return fmt.Errorf("AFK mode stays on: the report of its stretch could not be kept: %w", err)
	}
	if asked == "" {
		_, err = afk.TurnOff(stateDir, from, now)
	} else {
		_, err = afk.TurnOffAtHisAsk(stateDir, from, asked, now)
	}
	if err != nil {
		return err
	}
	// Each step still open for him becomes a card, and the report then tells
	// it by that card. A step whose card could not be made stays a line of
	// the report as it was kept.
	carded, failed := s.cardHisSteps(current.Session, now)
	says := ""
	if len(carded) > 0 {
		report.Held = append(report.Held, carded...)
		if err := afk.SaveReport(stateDir, report); err != nil {
			failed = append(failed, "the report could not name the cards ("+err.Error()+")")
		}
		says = strconv.Itoa(len(carded)) + " step(s) only he can take are cards in his Command Center, and his report links to them. "
	}
	if len(failed) > 0 {
		says += "These could not become cards and stay as lines of the report: " + strings.Join(failed, ", ") + ". "
	}
	// His page of the stretch shows each decision with the question in his
	// History it changes, so it is made once they are settled there.
	settled := s.settleInHistory(current.Session)
	if _, err := s.makeReturnPage(report); err != nil {
		says += "His report could not be made (" + bounded(err.Error(), 300) + "), so tell him what the report holds in your reply. "
	} else {
		says += "His report opens in a modal on the board. "
	}
	return s.afkNotice(switchedSays(from, asked, "off") + ": he is back and decides again, so the standing rules apply. " + settled + says + "Write the report of the stretch into your terminal: goblins afk report")
}

// cardHisSteps makes each step only the Overlord can take that the stretch left
// open, one the CEO logged as his and neither struck nor settled, a card in his
// Command Center, the card goblins run-request or goblins question makes: a run item
// when the step is a command he runs, as administrator when the CEO said so,
// otherwise a question with the step in plain words, its link and the choices
// the CEO gave it, with its recommendation. A step is
// the same card however often this runs, so it returns each
// card the board holds for the stretch's open steps, and those that could not
// be made.
func (s *Service) cardHisSteps(session string, now time.Time) (carded []afk.Held, failed []string) {
	stateDir := s.Store.Home.State
	entries, _, err := afk.Entries(stateDir, session)
	if err != nil {
		return nil, []string{"the log could not be read (" + err.Error() + ")"}
	}
	_, identity, err := readPrimary(stateDir)
	if err != nil {
		return nil, []string{"the CEO is not registered (" + err.Error() + ")"}
	}
	for _, step := range afk.Decisions(entries) {
		if step.Kind != afk.KindHis || !afk.NeedsHim(step) {
			continue
		}
		// A line an older build logged may hold a step its card could not
		// do: it is no card.
		if err := afk.CheckStep(step); err != nil {
			failed = append(failed, strconv.Quote(step.What)+" ("+err.Error()+")")
			continue
		}
		if err := s.admitHisCard(step, identity, now); err != nil {
			failed = append(failed, strconv.Quote(step.What)+" ("+err.Error()+")")
			continue
		}
		carded = append(carded, afk.Held{Item: afk.HisCardItem(step), What: step.What, At: step.At, Waiting: true, Now: "still waiting on you"})
	}
	return carded, failed
}

// admitHisCard puts the card of one step on the board, unless it holds it.
func (s *Service) admitHisCard(step afk.Entry, identity string, now time.Time) error {
	id := afk.HisCardID(step)
	if step.Command != "" {
		if slices.ContainsFunc(s.Store.Snapshot().Runs, func(r Run) bool { return r.ID == id }) {
			return nil
		}
		return s.Store.admitRun(Run{ID: id, Identity: identity, By: "ceo", Title: bounded(step.What, 2000), Shell: step.Shell, Admin: step.Admin, Command: step.Command, Cwd: s.Store.Home.Root, State: "ready", CreatedAt: now, ExpiresAt: now.Add(runLifetime)})
	}
	if slices.ContainsFunc(s.Store.Snapshot().Questions, func(q Question) bool { return q.ID == id }) {
		return nil
	}
	text := step.What
	if step.Link != "" {
		text += "\n- Link: `" + step.Link + "`"
	}
	return s.Store.acceptQuestion(Question{ID: id, Identity: identity, Text: bounded(text, 4000), Options: slices.Clone(step.Options), Recommended: step.Recommendation, CreatedAt: now})
}

// settleHisCards settles in the log each step only he can take whose card he
// has closed, with what became of the card, once: the log is the record of
// what was left for him, and a step he saw to is not one that still needs him.
func (s *Service) settleHisCards(now time.Time) error {
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	d := s.Store.Snapshot()
	var ids []string
	for _, q := range d.Questions {
		ids = append(ids, "question:"+q.ID)
	}
	for _, r := range d.Runs {
		if r.State != "running" {
			ids = append(ids, "run:"+r.ID)
		}
	}
	var errs error
	for _, item := range ids {
		_, id, _ := strings.Cut(item, ":")
		stamp, isCard := strings.CutPrefix(id, "afk-his-")
		if !isCard || s.hisSettled[id] {
			continue
		}
		if waiting, _ := heldNow(d, item, time.Time{}); waiting {
			continue
		}
		at, err := time.Parse("20060102T150405.000000000Z", stamp)
		if err != nil {
			continue
		}
		_, how := heldNow(d, item, time.Time{})
		if err := afk.SettleAfter(s.Store.Home.State, at, strings.ToUpper(how[:1])+how[1:], now); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if s.hisSettled == nil {
			s.hisSettled = map[string]bool{}
		}
		s.hisSettled[id] = true
	}
	return errs
}

// afkDisk is free disk as every start reads it now, which AFK mode
// records when it turns on and when it turns off, or nil for a disk that
// cannot be read: a reading not taken is left out of the report, never noted.
func (s *Service) afkDisk() *disk.Reading {
	read, err := s.machineDisk()
	if err != nil {
		return nil
	}
	return &read.Reading
}

// keepAFKDisk keeps the free disk read now in the switch that just turned on,
// for the report of its stretch. The switch is made by then, so a reading that
// cannot be kept says so and undoes nothing.
func (s *Service) keepAFKDisk() error {
	free := s.afkDisk()
	if free == nil {
		return nil
	}
	if err := afk.KeepDisk(s.Store.Home.State, *free); err != nil {
		return fmt.Errorf("the switch was made, but the free disk read then could not be kept: %w", err)
	}
	return nil
}

// settleInHistory settles each decision the CEO answered in the Overlord's
// place in a stretch and did not strike: it goes to his History as the CEO's
// own question, answered by the CEO while he was away, when it was logged,
// where he can change it. Nothing is asked of him: a step only he can take is
// a card in his Command Center, never a question. A goblin's page the CEO answered in
// his place is in History already, as the goblin's own question. It says what
// it settled, or what it could not, for the CEO's notice.
func (s *Service) settleInHistory(session string) string {
	stateDir := s.Store.Home.State
	entries, _, err := afk.Entries(stateDir, session)
	if err != nil {
		return "The decisions you answered in his place could not be read, so none was settled in his History (" + err.Error() + "). "
	}
	var settled, failed []string
	for _, decision := range afk.Decisions(entries) {
		if !afk.AnsweredForHim(decision) || decision.Struck != "" {
			continue
		}
		_, identity, err := readPrimary(stateDir)
		if err == nil {
			at := decision.At
			q := Question{ID: afk.LeftQuestionID(decision), Identity: identity, Text: leftQuestion(decision), Options: slices.Clone(decision.Options), Recommended: decision.Recommendation, CreatedAt: at, Status: "succeeded", Message: "Answered by the CEO."}
			q.Answer, q.AnswerKind, q.AnsweredOption, q.AnsweredBy, q.AnsweredAt, q.AnsweredAway = decision.Answer, "option", decision.Answer, "ceo", &at, true
			if err = s.Store.settleQuestion(q); err == nil {
				settled = append(settled, q.ID)
				continue
			}
		}
		failed = append(failed, strconv.Quote(decision.What)+" ("+err.Error()+")")
	}
	says := ""
	if len(settled) > 0 {
		says += "Each decision you answered in his place is settled in his History with your answer, where he can change it: your questions " + strings.Join(settled, ", ") + ". "
	}
	if len(failed) > 0 {
		says += "These decisions could not be settled in his History: " + strings.Join(failed, ", ") + ". Tell him each in your reply, with your answer. "
	}
	return says
}

// leftQuestion is a decision the CEO answered in the Overlord's place as his
// History shows its question: what was asked, then what its answer stood on,
// what is wrong and what was tried, each on a line of its own.
func leftQuestion(left afk.Entry) string {
	return bounded(left.What+"\n- Evidence: "+left.Evidence+"\n- Found: "+left.Diagnosis+"\n- Tried: "+left.Tried, 4000)
}

// afkNotice tells the CEO of the Overlord's switch through its wake queue,
// asking it nothing.
func (s *Service) afkNotice(detail string) error {
	if _, err := wake.Append(s.Store.Home.State, "review", "afk", detail); err != nil {
		return fmt.Errorf("the switch was made, but the CEO's wake queue could not be told: %w", err)
	}
	if _, err := wake.PublishEpisode(s.Store.Home.State); err != nil {
		return fmt.Errorf("the switch was made, but the CEO's wake queue could not be told: %w", err)
	}
	return nil
}

// logAFKDecision writes a decision the registered CEO sent over the pipe.
func (s *Service) logAFKDecision(entry afk.Entry) error {
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	if entry.Kind == afk.KindMerge && entry.Outcome == afk.OutcomeMerged {
		// A pull request is merged once in a stretch, however many runs and
		// trains hear of its landing.
		switched, err := afk.Read(s.Store.Home.State)
		if err != nil {
			return err
		}
		entries, _, err := afk.Entries(s.Store.Home.State, switched.Session)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(entries, func(logged afk.Entry) bool {
			return logged.Kind == afk.KindMerge && logged.Outcome == afk.OutcomeMerged && logged.What == entry.What
		}) {
			return nil
		}
	}
	_, err := afk.Log(s.Store.Home.State, entry, time.Now())
	return err
}

// settleAFKLine settles the line the registered CEO named over the pipe, by
// when it was logged, with what became of it.
func (s *Service) settleAFKLine(settle afk.Entry) error {
	at, err := time.Parse(time.RFC3339Nano, settle.Item)
	if err != nil {
		return errors.New("a settle names its line by when it was logged")
	}
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	_, err = afk.Settle(s.Store.Home.State, at, settle.Evidence, time.Now())
	return err
}

// strikeAFKLine strikes the line the registered CEO named over the pipe, by
// when it was logged, with its reason.
func (s *Service) strikeAFKLine(strike afk.Entry) error {
	at, err := time.Parse(time.RFC3339Nano, strike.Item)
	if err != nil {
		return errors.New("a strike names its line by when it was logged")
	}
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	_, err = afk.Strike(s.Store.Home.State, at, strike.Evidence, time.Now())
	return err
}

// afkOn reports whether AFK mode is on. A switch that cannot be read is not
// taken for on: the recovery cycle reports it, and nothing that needs the
// Overlord is hidden by a guess.
func (s *Service) afkOn() bool {
	switched, err := afk.Read(s.Store.Home.State)
	return err == nil && switched.On
}

// heldItem is a Command Center item that waits on the Overlord, with the
// choice its asker recommends when it is a question that names one.
type heldItem struct {
	kind, id, task, what, recommendation string
}

func (item heldItem) key() string { return item.kind + ":" + item.id }

// waitingOnOverlord are the items that wait on the Overlord: what the board
// would announce to him, and a credential request, which only he can fill. A
// goblin's question waits on the CEO, which answers it, so of the questions
// only the CEO's own are held for him: one the CEO left ten minutes shows in
// his Command Center, but while he is away it is the CEO's to decide.
func waitingOnOverlord(d Database) []heldItem {
	var items []heldItem
	for _, q := range d.Questions {
		if q.Status == "pending" && q.Task == "" {
			items = append(items, heldItem{"question", q.ID, q.Task, q.Text, q.Recommended})
		}
	}
	// A wait that follows a decision still open waits on that decision, which
	// stands for it, as the board shows only the decision.
	isOpen := map[string]bool{}
	for _, q := range d.Questions {
		isOpen[q.ID] = q.Status == "pending"
	}
	for _, r := range d.Reviews {
		if r.State == "open" && !isOpen[r.Follows] {
			items = append(items, heldItem{"review", r.ID, r.Task, r.Title, ""})
		}
	}
	for _, r := range d.Runs {
		// A run the board made itself, for a credential card's terminal, a
		// connection's repair, a Remote access fix, a machine's add or
		// leave, or billing consent, is ready only for the moment after his own click,
		// and was never something that waited on him.
		if r.State == "ready" && r.CredentialRequest == "" && r.ConnectionProject == "" && r.RemoteFix == "" && r.ForMachine == "" && r.Billing == nil {
			items = append(items, heldItem{"run", r.ID, r.Task, r.Title, ""})
		}
	}
	for _, c := range d.Credentials {
		if c.State == "open" {
			items = append(items, heldItem{"credential", c.ID, c.Task, "Credentials for " + c.Project + " (" + strings.Join(c.Names, ", ") + "): " + c.Why, ""})
		}
	}
	for _, card := range d.BrowserSignIns {
		if card.State == "ready" || card.State == "opening" || card.State == "open" {
			items = append(items, heldItem{"browser-signin", card.ID, card.Task, "Sign in to " + card.Provider + " for " + card.Project, ""})
		}
	}
	return items
}

// holdForOverlord records each item that waits on the Overlord while AFK mode
// is on as held for him, once in a stretch: the record his report is built
// from. Nothing here keeps the board quiet; the announce endpoint does that
// by handing it nothing while the switch is on.
func (s *Service) holdForOverlord(now time.Time) error {
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	stateDir := s.Store.Home.State
	switched, err := afk.Read(stateDir)
	if err != nil || !switched.On {
		return err
	}
	if s.heldSession != switched.Session {
		entries, _, err := afk.Entries(stateDir, switched.Session)
		if err != nil {
			return err
		}
		s.held, s.heldSession = map[string]bool{}, switched.Session
		for _, entry := range entries {
			if entry.Kind == afk.KindHeld {
				s.held[entry.Item] = true
			}
		}
	}
	for _, item := range waitingOnOverlord(s.Store.Snapshot()) {
		if s.held[item.key()] {
			continue
		}
		if err := afk.Hold(stateDir, afk.Entry{Item: item.key(), Task: item.task, What: bounded(item.what, 2000), Recommendation: item.recommendation}, now); err != nil {
			return err
		}
		s.held[item.key()] = true
	}
	return nil
}

// afkReport is the report of the stretch ended holds: the log's decisions and
// pauses at a floor, what each goblin reported done, each item held for the
// Overlord in the Command Center with what became of it, and the allowance
// read when it turned on beside after, read when it turned off, with the free
// disk read then beside the free disk read now. A reading not taken is left
// out, never noted.
func (s *Service) afkReport(ended afk.State, after []afk.Allowance) afk.Report {
	stateDir := s.Store.Home.State
	report := afk.Report{Session: ended.Session, Since: ended.Since, Ended: ended.Ended, From: ended.From, Asked: ended.Asked, EndedFrom: ended.EndedFrom, EndedAsked: ended.EndedAsked, Before: ended.Allowance, After: after, DiskBefore: ended.Disk, DiskAfter: s.afkDisk()}
	entries, unreadable, err := afk.Entries(stateDir, ended.Session)
	switch {
	case err != nil:
		report.Notes = append(report.Notes, "the log of decisions could not be read: "+err.Error())
	case unreadable > 0:
		report.Notes = append(report.Notes, fmt.Sprintf("%d line(s) of the log could not be read, in this stretch or another", unreadable))
	}
	report.Decisions, report.Paused = afk.Decisions(entries), afk.Pauses(entries)
	var unread []string
	report.Decisions, unread = s.confirmMerges(report.Decisions)
	if len(unread) > 0 {
		report.Notes = append(report.Notes, "GitHub did not say whether these pull requests merged, so they read as not merged: "+strings.Join(unread, ", "))
	}
	finished, err := doneBetween(stateDir, ended.Since, ended.Ended)
	if err != nil {
		report.Notes = append(report.Notes, "what the goblins finished could not be read in full: "+err.Error())
	}
	report.Finished = s.namedFinishes(finished)
	report.Held = s.heldOf(s.Store.Snapshot(), entries, report.Decisions)
	report.UnderWay, report.Next = s.afkUnderWay()
	return report
}

// afkMergeReads is how many pull requests the report asks GitHub about at
// once, and afkMergeBudget how long it waits for all of them, so a slow GitHub
// never holds the Overlord's switch for long.
const (
	afkMergeReads  = 6
	afkMergeBudget = 10 * time.Second
)

// confirmMerges is decisions with the outcome merged on each merge line that
// records none and names a pull request GitHub says merged: a merge the CEO
// logged by hand writes no outcome, so the report asks the forge, once for
// each pull request. It also returns the pull requests GitHub did not answer
// for, whose lines stay as they were. A line that already says how it ended is
// never asked about, so a stretch whose merges were all logged with their
// outcome asks nothing.
func (s *Service) confirmMerges(decisions []afk.Entry) ([]afk.Entry, []string) {
	urls := afk.UnprovenMerges(decisions)
	if len(urls) == 0 || s.Options.PullRequestState == nil {
		return decisions, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), afkMergeBudget)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	merged, answered := map[string]bool{}, map[string]bool{}
	reading := make(chan struct{}, afkMergeReads)
	for _, url := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reading <- struct{}{}
			defer func() { <-reading }()
			info, err := s.Options.PullRequestState(ctx, url)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				answered[url], merged[url] = true, info.State == "MERGED"
			}
		}()
	}
	wg.Wait()
	return afk.ConfirmMerges(decisions, merged), slices.DeleteFunc(slices.Clone(urls), func(url string) bool { return answered[url] })
}

// heldOf is each item a stretch's log holds for the Overlord, with what became
// of it by now and what its goblin did meanwhile. What the CEO answered is a
// decision in the log, not held. Only the log says so: a question the board
// closed as the CEO's with no decision logged stays held.
func (s *Service) heldOf(d Database, entries, decisions []afk.Entry) []afk.Held {
	answered := map[string]bool{}
	for _, decision := range decisions {
		if decision.Kind == afk.KindAnswer {
			answered["question:"+decision.What] = true
		}
	}
	held := []afk.Held{}
	for _, entry := range entries {
		if entry.Kind != afk.KindHeld || answered[entry.Item] {
			continue
		}
		waiting, now := heldNow(d, entry.Item, time.Time{})
		one := afk.Held{Item: entry.Item, Task: entry.Task, What: entry.What, At: entry.At, Waiting: waiting, Now: now, Recommendation: entry.Recommendation}
		if entry.Task != "" {
			// A status line is stamped to the second.
			lines, _ := s.statusTail(entry.Task)
			if at, said := latestReport(lines, time.Time{}); !at.Before(entry.At.Truncate(time.Second)) {
				one.Meanwhile = bounded(said, 500)
			}
		}
		held = append(held, one)
	}
	return held
}

// AFKView is AFK mode as the board shows it: the switch, and while it is on
// how much the CEO decided and what is held for the Overlord.
type AFKView struct {
	// State is off, on, or unreadable for a switch that cannot be read, which
	// is never taken for on.
	State string `json:"state"`
	// Since and From say when it turned on and who turned it on: the Overlord
	// from where he did, or the CEO at his ask, with his words in Asked.
	Since *time.Time `json:"since,omitempty"`
	From  string     `json:"from,omitempty"`
	Asked string     `json:"asked,omitempty"`
	// Decided counts the decisions the CEO logged in the stretch that is on,
	// a step only he can take not among them, and Held is what the log holds
	// for the Overlord in it, each with what became of it.
	Decided int        `json:"decided"`
	Held    []afk.Held `json:"held"`
	// Page is the board-local report of the last stretch that ended.
	Page string `json:"page,omitempty"`
}

// afkLogKind, with a stretch's session, names what the board's view keeps of
// that stretch's log.
const afkLogKind = "afk-log "

// afkView reads AFK mode for a snapshot of d. A log that cannot be read leaves
// the view without what the log holds, and is the error returned.
func (s *Service) afkView(d Database) (AFKView, error) {
	stateDir := s.Store.Home.State
	view := AFKView{State: "off", Held: []afk.Held{}}
	switched, err := kept(&s.reads, "afk", []string{filepath.Join(stateDir, "afk.json")}, func() (afk.State, error) { return afk.Read(stateDir) })
	switch {
	case err != nil:
		view.State = "unreadable"
	case switched.On:
		view.State, view.Since, view.From, view.Asked = "on", &switched.Since, switched.From, switched.Asked
		entries, err := kept(&s.reads, afkLogKind+switched.Session, []string{filepath.Join(stateDir, "afk.audit")}, func() ([]afk.Entry, error) {
			entries, _, err := afk.Entries(stateDir, switched.Session)
			return entries, err
		})
		if err != nil {
			return view, fmt.Errorf("AFK mode's log could not be read, so the board cannot say what was decided or held: %w", err)
		}
		decisions := afk.Noted(afk.Decisions(entries))
		view.Decided, view.Held = len(slices.DeleteFunc(slices.Clone(decisions), func(entry afk.Entry) bool { return entry.Kind == afk.KindHis })), s.heldOf(d, entries, decisions)
	case switched.Session != "" && !switched.Ended.IsZero():
		view.Page = "/api/afk/report/" + switched.Session + "/index.html"
	}
	return view, nil
}

// ReadAFKReport returns the report of the last stretch that ended, and whether
// there is one, with each item it held as that item stands in the
// supervisor's records now. The rest is the record kept when the stretch
// ended.
func ReadAFKReport(h home.Home) (afk.Report, bool, error) {
	report, found, err := afk.ReadReport(h.State)
	if err != nil || !found || len(report.Held) == 0 {
		return report, found, err
	}
	board, err := readBoardState(h)
	if err != nil {
		return afk.Report{}, false, fmt.Errorf("what became of each item held for him cannot be read: %w", err)
	}
	report.Held = heldAsNow(board.Snapshot(), report.Held, report.Ended)
	return report, true, nil
}

// heldAsNow is each item a report held or left for the Overlord, as it
// stands in d, those that still wait on him first and each in the order it
// came to him. A line the CEO settled was never asked, so it stands as the
// report kept it. ended is when the report's stretch ended.
func heldAsNow(d Database, held []afk.Held, ended time.Time) []afk.Held {
	current := make([]afk.Held, len(held))
	for i, one := range held {
		if one.Settled == "" {
			one.Waiting, one.Now = heldNow(d, one.Item, ended)
		}
		current[i] = one
	}
	slices.SortStableFunc(current, func(a, b afk.Held) int {
		if a.Waiting != b.Waiting {
			if a.Waiting {
				return -1
			}
			return 1
		}
		return a.At.Compare(b.At)
	})
	return current
}

// heldNow is what became of a held item: whether it still waits on the
// Overlord, and in what words. It is asked only about an item the log holds
// no answer decision for. ended is when the stretch that held it ended, and
// zero while that stretch is on: an answer the CEO gave after it is one under
// the standing rules, where no decision is logged.
func heldNow(d Database, item string, ended time.Time) (waiting bool, now string) {
	kind, id, _ := strings.Cut(item, ":")
	closed := func(how, reason string) (bool, string) {
		if reason != "" {
			how += ": " + reason
		}
		return false, bounded(how, 500)
	}
	switch kind {
	case "question":
		i := slices.IndexFunc(d.Questions, func(q Question) bool { return q.ID == id })
		if i < 0 {
			break
		}
		switch q := d.Questions[i]; {
		case q.Status == "pending":
			return true, "still waiting on you"
		case q.AnsweredBy == "ceo" && !ended.IsZero() && q.AnsweredAt != nil && q.AnsweredAt.After(ended):
			return closed("answered by the CEO after AFK mode ended", "")
		case q.AnsweredBy == "ceo":
			return closed("closed as answered by the CEO, and no decision was logged for it", "")
		case q.AnsweredBy == "overlord":
			return closed("you answered it", q.Answer)
		default:
			return closed(q.Status, q.Message)
		}
	case "review":
		i := slices.IndexFunc(d.Reviews, func(r Review) bool { return r.ID == id })
		if i < 0 {
			break
		}
		if r := d.Reviews[i]; r.State != "open" {
			return closed(r.State, r.Reason)
		}
		return true, "still waiting on you"
	case "run":
		i := slices.IndexFunc(d.Runs, func(r Run) bool { return r.ID == id })
		if i < 0 {
			break
		}
		if r := d.Runs[i]; r.State != "ready" {
			return closed(r.State, r.Reason)
		}
		if d.Runs[i].CEOUnwoken != 0 {
			return true, "still waiting for you to restart the CEO"
		}
		if d.Runs[i].CEOStopped {
			return true, "still waiting for you to reopen the CEO"
		}
		return true, "still waiting for you to run it"
	case "credential":
		i := slices.IndexFunc(d.Credentials, func(c CredentialRequest) bool { return c.ID == id })
		if i < 0 {
			break
		}
		if c := d.Credentials[i]; c.State != "open" {
			return closed(c.State, c.Reason)
		}
		return true, "still waiting for the values"
	case "browser-signin":
		i := slices.IndexFunc(d.BrowserSignIns, func(card BrowserSignIn) bool { return card.ID == id })
		if i < 0 {
			break
		}
		card := d.BrowserSignIns[i]
		if card.State == "signed_in" {
			return closed("you signed in", "")
		}
		if card.State == "expired" {
			return closed("expired", card.Reason)
		}
		return true, "still waiting for you to sign in"
	}
	return false, "no longer listed on the board"
}

// afkNoteLength bounds a goblin's note the report keeps for its page.
const afkNoteLength = 600

// doneBetween are the pull requests goblins reported done from since to
// ended, and the issues they closed in place of one, each with the goblin's
// last working note before it, read from the status logs the state directory
// and its archive still hold, oldest first. A log last written before the
// stretch began, or archived before it, holds nothing of it and is not opened:
// the home holds hundreds of logs, opening a file costs this machine up to
// 80 ms, and opening them all held turning AFK mode off for up to a minute.
func doneBetween(stateDir string, since, ended time.Time) ([]afk.Finish, error) {
	began := since.Truncate(time.Second)
	logs := map[string]string{}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".status")
		if !ok || entry.IsDir() || state.ValidTaskID(id) != nil {
			continue
		}
		// The listing carries each file's time, so asking it opens nothing.
		if info, err := entry.Info(); err == nil && info.ModTime().Before(began) {
			continue
		}
		logs[filepath.Join(stateDir, entry.Name())] = id
	}
	archive := filepath.Join(stateDir, state.ArchiveDirName)
	archived, err := os.ReadDir(archive)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// An archived log's name ends with when it was archived, and nothing
	// writes to it after.
	archivedBefore := func(stamp string) bool {
		at, err := time.Parse("20060102T150405Z", stamp)
		return err == nil && at.Before(began)
	}
	for _, entry := range archived {
		if m := archivedStatusFile.FindStringSubmatch(entry.Name()); m != nil && !entry.IsDir() && !archivedBefore(m[2]) {
			logs[filepath.Join(archive, entry.Name())] = m[1]
		} else if m := archivedTaskDir.FindStringSubmatch(entry.Name()); m != nil && entry.IsDir() && !archivedBefore(m[2]) {
			logs[filepath.Join(archive, entry.Name(), m[1]+".status")] = m[1]
		}
	}
	var finished []afk.Finish
	var unread error
	for path, id := range logs {
		lines, err := fsx.ReadLines(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unread = errors.Join(unread, err)
			continue
		}
		// The goblin's own words on the work are its last working note
		// before it reported it done.
		note := ""
		for _, line := range lines {
			// A status line is stamped to the second.
			at, event := state.SplitStatus(line)
			event = strings.TrimSpace(event)
			if said, working := strings.CutPrefix(event, "working: "); working {
				note = bounded(said, afkNoteLength)
				continue
			}
			if at.Before(since.Truncate(time.Second)) || at.After(ended) {
				continue
			}
			if issue := state.DoneClosed(event); issue != "" {
				finished = append(finished, afk.Finish{Task: id, Closed: issue, At: at, Note: note})
				continue
			}
			if kept := state.DoneReport(event); kept != "" {
				finished = append(finished, afk.Finish{Task: id, Report: kept, At: at, Note: note})
				continue
			}
			rest, done := strings.CutPrefix(event, "done: PR ")
			if !done {
				continue
			}
			if fields := strings.Fields(rest); len(fields) > 0 && strings.HasPrefix(fields[0], "https://") {
				finished = append(finished, afk.Finish{Task: id, PR: fields[0], At: at, Note: note})
			}
		}
	}
	slices.SortFunc(finished, func(a, b afk.Finish) int {
		if order := a.At.Compare(b.At); order != 0 {
			return order
		}
		return strings.Compare(a.Task+a.PR, b.Task+b.PR)
	})
	return finished, unread
}
