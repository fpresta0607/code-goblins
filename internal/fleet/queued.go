package fleet

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type QueuedTask struct {
	Row         BacklogRow
	Detail      string
	Revision    string
	IsBriefOnly bool
}

var ErrNotQueued = errors.New("task is not queued")

var queuedTitleSuffix = regexp.MustCompile(`(?i)\s*(?:\((?:repo|kind|priority|hold|hold-kind|harness|model|effort|mode)\s*:|blocked-by:|https?://|data/[^\s]+/report\.md)`)

func SaveQueuedTask(h home.Home, id, revision, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || len(text) > 8000 {
		return errors.New("enter a task title and detail, up to 8000 characters")
	}
	title, detail, _ := strings.Cut(text, "\n")
	if len(title) > 200 || queuedTitleSuffix.MatchString(title) || strings.ContainsAny(title, "\r\x00") {
		return errors.New("use a title up to 200 characters without backlog metadata")
	}
	for _, line := range strings.Split(detail, "\n") {
		line = strings.TrimSpace(line)
		if parseBacklogRow(line).Structured || levelTwoHeading.MatchString(line) || strings.ContainsRune(line, '\x00') {
			return errors.New("task detail cannot contain backlog task rows or section headings")
		}
	}
	return changeQueuedTask(h, id, revision, strings.TrimSpace(title), strings.TrimSpace(detail), false)
}

// BriefVerification assigns project checks to the selected delivery owner.
func BriefVerification(id, mode string) string {
	if mode != "direct-PR" && mode != "local-only" {
		return "The pipeline Test step owns the project's defined checks and runs its baseline once. Before validation starts, ensure that its trusted test command covers every required project check; keep any missing check inside that same Test step. Drive `goblins pipeline run " + id + " --intent-file <file>` and process its returns. Do not start a separate goblins verify or prepush baseline beside the pipeline or repeat an unchanged baseline. Use the repository environment and existing fixtures for the changed surface. Report unavailable scenarios as untested with the missing prerequisite; do not invent or build a disposable full application for each change. Required cheap guards run before publication in the selected Test step. Reuse earlier proof only when its source, commands and configuration, dependencies, tools, environment and platform are verified equivalent. Validate the final commit, including formatting and documentation, and require CI on the published head. Once the run's review repair cycles are spent, accept its open review findings yourself with `goblins pipeline respond " + id + " --action approve --accept <ids>`, naming every open one, and the CEO is told of it; the Test step, --reason and every other step stay the CEO's. Accept as they stand only findings that are not correctness, security or regression defects: a real defect among them goes in one follow-up commit on the same pull request after its first CI, named in the done report." +
			" From the review's second round, while cycles remain, you may accept findings that are no defects with the same command and --accept-reason <why>, and the CEO is told of it too." +
			" An error finding, one raised as a correctness, security or regression problem, or one with a failing input still needs the CEO then."
	}
	checks := "Merge the repository's default branch from origin into your branch first. Run by name the tests your change touches, which needs no turn, each test you add or edit 3 times in a row with no retry, and watch each test you add fail once against the code without your change. Read your whole diff once against the brief, audit it for bugs, with the code-review skill where your harness has one, and fix every real problem it finds. Update in the same commit the docs your change makes stale."
	rules := " Start no gate run. Keep every test that was there before your change, never use --yes, treat a red check as not done, and merge no pull request yourself."
	if mode == "local-only" {
		return checks + " No CI checks local work, so then run `goblins verify " + id + "`, the project's own checks, fix what it finds, and commit on your branch, which is landed locally and never pushed." + rules
	}
	return checks + " Leave whole package trees and the browser suite to GitHub's checks, and wait in no line. Then push and open the pull request yourself, its body saying why, what changed, before and after with a picture of each view a UI change touches, and what you checked: GitHub's checks judge it once." + rules
}

// BriefProcesses is what the Constraints section of every brief says of the
// processes its goblin starts, as the Overlord asked on 2026-10-11: that what
// goblins open to run or check tests finishes and is cleaned up, and that
// nothing is forgotten or runs in loops, and that no terminal a goblin starts
// shows on his desktop, as he asked on 2026-10-14.
func BriefProcesses() string {
	return "Browsers run headless and terminals hidden in tests, unless a picture needs a window. A heavy run starts in the background as goblins gate turn --detach <log-file> -- <command>, which starts it hidden with its pid file and log, never with a process start of the goblin's own, which opens a window on the Overlord's desktop. Every process the task starts is tracked by its pid and ended by that pid, never by its name. No retry or polling loop runs without a cap."
}

// BriefRootIssues is what the Constraints section of every brief says of a
// root issue its goblin finds outside the brief, as the Overlord asked on
// 2026-10-14: it is filed on its project's repository, where the fleet picks
// it up, and named in the report, never only mentioned.
func BriefRootIssues() string {
	return "A root issue you find outside this brief, a cause this task does not change, is filed with goblins issue file --project <project> --title <title> --body-file <file> and named by the address it prints in your report, never only mentioned. It comments on the open issue of the same root when there is one."
}

// BriefStepCards is what the Authentication section of every brief says of a
// browser step only the Overlord can take, as he asked on 2026-10-14: it
// reaches him as one Command Center card with the page and only his inputs,
// and the goblin goes on the moment the card closes.
func BriefStepCards() string {
	return "A browser or computer-use step only the Overlord can take, such as creating an account, a sign-in, a CAPTCHA, accepting terms or a token to copy, reaches him as one card: goblins auth request --project <project> --task <id> --why \"<what it is for>\" --link <the exact page> with only the inputs he enters and --wait, as your first instruction says, never a chat message or a Scrawl walkthrough."
}

// WriteQueuedBrief writes data/<id>/brief.md from a queued row and every
// detail line under it, and never replaces a brief that already exists.
func WriteQueuedBrief(h home.Home, queued QueuedTask) error {
	row := queued.Row
	brief := filepath.Join(h.Data, row.ID, "brief.md")
	if _, err := os.Stat(brief); err == nil {
		return &os.PathError{Op: "open", Path: brief, Err: os.ErrExist}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	manifest, err := auth.LoadManifest(h.Data, row.Repo)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	body := QueuedBriefText(queued, manifest.Grant(auth.Need{IsUnstated: true}).Services)
	if err := os.MkdirAll(filepath.Dir(brief), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(brief, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(brief))
	}
	return nil
}

// QueuedBriefText is the brief WriteQueuedBrief writes for a queued row, so
// what routes the task before its brief exists reads what spawn will. A row
// carries no change assessment, so its task starts in no-mistakes whatever
// mode the row asks for, and its Verification section gives the checks to
// the pipeline.
func QueuedBriefText(queued QueuedTask, services []string) string {
	row := queued.Row
	credentials := auth.NoServices
	if len(services) > 0 {
		credentials = strings.Join(services, ", ")
	}
	mode := row.Mode
	if mode == "" {
		mode = "no-mistakes"
	}
	kind := row.Kind
	if kind == "" {
		kind = "ship"
	}
	return fmt.Sprintf("# Brief %s\n\n## Project\n\n%s\n\n## Task\n\n%s\n\n%s\n\n## Acceptance criteria\n\nDeliver the task described above and verify its behavior.\n\n## Constraints\n\nFollow the project's instructions and the task detail above. %s %s\n\n## Verification\n\n%s\n\n## Authentication\n\ncredentials: %s\nmcp: none\n\nThe brief records the project manifest's default services when it is written. The CEO grants another with goblins auth grant. %s\n\n## Commits\n\nNever name an AI product, company, model, agent or assistant identity as a commit co-author.\n\n## Delivery\n\nkind: %s\nmode: %s\nharness: %s\nmodel: %s\neffort: %s\nready: true\n", row.ID, row.Repo, row.Title, queued.Detail, BriefProcesses(), BriefRootIssues(), BriefVerification(row.ID, "no-mistakes"), credentials, BriefStepCards(), kind, mode, row.Harness, row.Model, row.Effort)
}

// AppendQueuedTask adds row, the backlog row of task id, at the bottom of the
// Queued section under the backlog's lock, starting backlog.md with that
// section when there is none, and adds nothing when the backlog already lists
// id in any section.
func AppendQueuedTask(h home.Home, id, row string) (err error) {
	if _, err := lock.AcquireExclusiveNamed(h.State, ".backlog.lock"); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(h.State, ".backlog.lock")) }()
	backlog, err := ReadBacklog(h)
	if err != nil || backlog.Lists(id) {
		return err
	}
	path := filepath.Join(h.Data, "backlog.md")
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data, err = []byte("## Queued\n"), nil
	}
	if err != nil {
		return err
	}
	blocks, _ := queuedBlocks(strings.Split(string(data), "\n"), nil)
	order := make([]string, 0, len(blocks)+1)
	for _, block := range blocks {
		order = append(order, block.id)
	}
	next, err := reorderedBacklog(string(data), append(order, id), map[string]string{id: row}, nil)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, []byte(next))
}

func RemoveQueuedTask(h home.Home, id, revision string) error {
	return changeQueuedTask(h, id, revision, "", "", true)
}

func changeQueuedTask(h home.Home, id, revision, title, detail string, remove bool) (err error) {
	if _, err := lock.AcquireExclusiveNamed(h.State, ".backlog.lock"); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(h.State, ".backlog.lock")) }()
	before, err := ReadQueuedTask(h, id)
	if err != nil {
		return err
	}
	if before.Revision != revision {
		return ErrQueueChanged
	}
	if before.IsBriefOnly && remove {
		return nil
	}
	path := filepath.Join(h.Data, "backlog.md")
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && before.IsBriefOnly {
		data, err = []byte("## Queued\n"), nil
	}
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	blocks, _ := queuedBlocks(lines, nil)
	var changed []string
	if !remove {
		match := checkboxBacklogRow.FindStringSubmatch(strings.TrimSpace(before.Row.Raw))
		if match == nil {
			match = boldBacklogRow.FindStringSubmatch(strings.TrimSpace(before.Row.Raw))
		}
		suffix := ""
		if at := queuedTitleSuffix.FindStringIndex(match[2]); at != nil {
			suffix = " " + strings.TrimSpace(match[2][at[0]:])
		}
		changed = []string{"- [ ] " + id + " - " + title + suffix}
		if detail != "" {
			for _, line := range strings.Split(detail, "\n") {
				changed = append(changed, "  "+line)
			}
		}
	}
	var next string
	for _, block := range blocks {
		if block.id == id {
			out := append([]string(nil), lines[:block.start]...)
			out = append(out, changed...)
			next = strings.Join(append(out, lines[block.end:]...), "\n")
			break
		}
	}
	if before.IsBriefOnly {
		order := make([]string, 0, len(blocks)+1)
		for _, block := range blocks {
			order = append(order, block.id)
		}
		next, err = reorderedBacklog(string(data), append(order, id), map[string]string{id: strings.Join(changed, "\n")}, nil)
		if err != nil {
			return err
		}
	}
	brief := filepath.Join(h.Data, id, "brief.md")
	var oldBrief []byte
	if !remove {
		oldBrief, err = fsx.ReadFile(brief)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			section := regexp.MustCompile(`(?ms)^## Task\r?\n.*?(\n## |\z)`)
			location := section.FindIndex(oldBrief)
			if location == nil {
				return errors.New("the existing brief has no Task section; ask the CEO to repair it")
			}
			end := location[1]
			if strings.HasSuffix(string(oldBrief[location[0]:end]), "\n## ") {
				end -= len("## ")
			}
			replacement := "## Task\n\n" + title + "\n\n" + detail + "\n\nAdjusted from the board at " + time.Now().UTC().Format(time.RFC3339) + ".\n\n"
			newBrief := append(append(append([]byte(nil), oldBrief[:location[0]]...), []byte(replacement)...), oldBrief[end:]...)
			if err := fsx.AtomicWriteFile(brief, newBrief); err != nil {
				return err
			}
		}
	}
	if err := fsx.AtomicWriteFile(path, []byte(next)); err != nil {
		if oldBrief != nil {
			return errors.Join(err, fsx.AtomicWriteFile(brief, oldBrief))
		}
		return err
	}
	return nil
}

func ReadQueuedTask(h home.Home, id string) (QueuedTask, error) {
	if err := state.ValidTaskID(id); err != nil {
		return QueuedTask{}, err
	}
	backlog, err := ReadBacklog(h)
	if err != nil {
		return QueuedTask{}, err
	}
	return backlog.ReadQueuedTask(h, id)
}

// Lists says the backlog has a row for id, in any section.
func (backlog BacklogRows) Lists(id string) bool {
	return backlog.listed[id]
}

// ReadQueuedTask reuses this reading of the backlog; a brief without a row
// is read separately, without parsing the backlog again for each task.
func (backlog BacklogRows) ReadQueuedTask(h home.Home, id string) (QueuedTask, error) {
	if err := state.ValidTaskID(id); err != nil {
		return QueuedTask{}, err
	}
	if _, isDelivered, err := state.DeliveredAt(h.State, id); err != nil {
		return QueuedTask{}, err
	} else if isDelivered {
		return QueuedTask{}, ErrNotQueued
	}
	// A task placed on another machine is that machine's to start, as one
	// started here is no longer queued, whether a row or a brief queued it.
	if isPlaced, err := fleetlink.IsPlaced(h.State, id); err != nil {
		return QueuedTask{}, err
	} else if isPlaced {
		return QueuedTask{}, ErrNotQueued
	}
	if backlog.duplicates[id] {
		return QueuedTask{}, fmt.Errorf("backlog queues %s twice", id)
	}
	if task, found := backlog.queuedTasks[id]; found {
		return task, nil
	}
	if backlog.listed[id] {
		return QueuedTask{}, ErrNotQueued
	}
	return readUndispatchedBrief(h, id)
}

// DoneArchiveName is the file in the home's data folder that tasks-axi moves
// the oldest Done rows of the backlog to.
const DoneArchiveName = "done-archive.md"

// isArchivedDone says the done archive holds a row for task id. A brief
// closed without a dispatch, as one folded into a group, has only its Done
// row to close it, and that row is moved there in time.
func isArchivedDone(h home.Home, id string) (bool, error) {
	data, err := fsx.ReadFile(filepath.Join(h.Data, DoneArchiveName))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, id) && parseBacklogRow(strings.TrimSpace(line)).ID == id {
			return true, nil
		}
	}
	return false, nil
}

func readUndispatchedBrief(h home.Home, id string) (QueuedTask, error) {
	for _, suffix := range []string{".meta", ".status"} {
		if _, err := os.Stat(filepath.Join(h.State, id+suffix)); !errors.Is(err, os.ErrNotExist) {
			return QueuedTask{}, ErrNotQueued
		}
	}
	archived, err := os.ReadDir(filepath.Join(h.State, state.ArchiveDirName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return QueuedTask{}, err
	}
	for _, entry := range archived {
		if strings.HasPrefix(entry.Name(), id+".") {
			return QueuedTask{}, ErrNotQueued
		}
	}
	brief, err := fsx.ReadFile(filepath.Join(h.Data, id, "brief.md"))
	if errors.Is(err, os.ErrNotExist) {
		return QueuedTask{}, ErrNotQueued
	}
	if err != nil {
		return QueuedTask{}, err
	}
	if isArchived, err := isArchivedDone(h, id); err != nil || isArchived {
		return QueuedTask{}, cmp.Or(err, ErrNotQueued)
	}
	sections := map[string][]string{}
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(string(brief), "\r\n", "\n"), "\n") {
		if heading := levelTwoHeading.FindStringSubmatch(line); heading != nil {
			section = heading[1]
		} else {
			sections[section] = append(sections[section], line)
		}
	}
	title, detail, _ := strings.Cut(strings.TrimSpace(strings.Join(sections["Task"], "\n")), "\n")
	if title == "" {
		title = id
	}
	project, _, _ := strings.Cut(strings.TrimSpace(strings.Join(sections["Project"], "\n")), "\n")
	if project == "" || strings.ContainsAny(project, "()\r") {
		return QueuedTask{}, errors.New("the queued brief needs a plain project name or path")
	}
	raw := "- **" + id + "** - " + title + " (repo: " + project + ")"
	for _, line := range sections["Delivery"] {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && (key == "mode" || key == "harness" || key == "model" || key == "effort" || key == "kind") {
			raw += " (" + key + ": " + strings.TrimSpace(value) + ")"
		}
	}
	return QueuedTask{Row: parseBacklogRow(raw), Detail: strings.TrimSpace(detail), Revision: fmt.Sprintf("brief:%x", sha256.Sum256(brief)), IsBriefOnly: true}, nil
}
