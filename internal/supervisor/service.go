package supervisor

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fpresta0607/code-goblins/internal/actionsbilling"
	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/axi"
	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/connections"
	"github.com/fpresta0607/code-goblins/internal/cutover"
	"github.com/fpresta0607/code-goblins/internal/defender"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/goblinname"
	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/keypages"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/readcache"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervise"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/verify"
	"github.com/fpresta0607/code-goblins/internal/wake"
	"github.com/fpresta0607/code-goblins/internal/watch"
)

type ProgressReader interface {
	Progress(context.Context, string, string) (pipeline.Progress, error)
	CanSteer(context.Context, string, string, string) error
	CanTypeFreshDetached(context.Context, string) error
}

type Options struct {
	// HoldsWatchLock says the caller took the watcher lock with
	// AcquireWatchLock, as serve does before it listens. Start then keeps it
	// and lets it go as its own, and a Start that fails leaves it to the
	// caller.
	HoldsWatchLock bool
	// LeaveFleet leaves the fleet the caller owns running as the supervisor
	// ends, before it lets the watcher lock go, so a supervisor that takes
	// the lock after it owns the fleet alone; without it there is none.
	LeaveFleet   func()
	RemoteAccess *remoteaccess.Manager
	// Link is this board's side of its link with the owner's other homes
	// that work for it, whose machines the board lists and places tasks on;
	// nil lists none and places nothing.
	Link *fleetlink.Board
	// Push sends the app badge's pushes to the push services browsers
	// subscribe through; nil turns the app badge off.
	Push    *http.Client
	Example bool
	// KeepConnectors keeps the Connectors page's snapshots current in the
	// background, checking this PC, each project and each goblin as they
	// change or grow old; without it nothing is checked until a refresh asks.
	KeepConnectors bool
	CEO            *CEOConnection
	Gate           ProgressReader
	Reconcile      func(context.Context) error
	VerifyDelivery func(context.Context, state.TaskMeta, string, string, string) (string, error)
	// MergedPRs lists every pull request merged since a time.
	MergedPRs func(ctx context.Context, since time.Time) ([]MergedPR, error)
	// PullRequestState asks the forge whether a pull request is OPEN, CLOSED
	// or MERGED; without it a finished task whose merge no fleet history
	// shows reads Finished.
	PullRequestState func(ctx context.Context, url string) (PullRequestInfo, error)
	// FileRoot files a root issue on the repository of a project, a name or
	// a path, through the screen goblins issue file uses, or comments on the
	// open issue of the same root; without it the supervisor files none.
	FileRoot func(ctx context.Context, project string, root tickets.Root) (tickets.FiledRoot, error)
	// Tickets keeps a GitHub issue for each task in a repository other
	// people work in; without it no ticket is kept.
	Tickets *Tickets
	// RootIssues picks up the open ops-root issues of each project's
	// repository as queued work; without it none is.
	RootIssues *RootIssues
	// WorkReview reviews the queued rows, parked rows and paused tasks once a
	// day and when an allowance renews, and holds the start of a queued task
	// that names an issue a paused or live task of its project names; without
	// it neither happens.
	WorkReview *WorkReview
	// VerifyReports reads a project's goblins gate test reports, the newest
	// first, which put each task's newest run on its card; without it no
	// card shows one.
	VerifyReports func(project string) ([]verify.Report, error)
	// Runs opens run items' windows; without it no item can run.
	Runs RunLauncher
	// Machines opens the board's terminals on his other machines (#3208);
	// without it none opens.
	Machines MachineLauncher
	// PollPage waits up to a timeout for the Overlord's feedback on a Lavish
	// page; without it no page is polled.
	PollPage func(ctx context.Context, file, reply string, timeout time.Duration) (axi.PagePoll, error)
	// PageSessions lists every review session lavish-axi keeps without
	// taking anything from them, and EndPage ends one page's review; without
	// both nothing sweeps the pages no poller watches.
	PageSessions func() ([]axi.PageSession, error)
	EndPage      func(ctx context.Context, file string) error
	// OpenPage opens a page in Scrawl without a browser and returns its
	// link, and BoardAssets are the board's own files, whose goblin faces
	// the page AFK mode ends with wears; without OpenPage that page is made
	// and never shown.
	OpenPage    func(ctx context.Context, file string) (string, error)
	BoardAssets fs.FS
	// FirstRun is what the first-run page reads and changes on this
	// machine; without it the board can start no CEO.
	FirstRun *FirstRun
	// Dictation is the speech engine the board dictates through on this
	// machine; without it the board has no dictation of its own.
	Dictation Dictation
	// Dispatch is what a queued task's Start reads and runs; without it the
	// board starts no goblin, and no CEO turn raises the idle wake.
	Dispatch *Dispatch
	// Watch is what the supervisor's watch of the machine reads beside the
	// dispatch's memory and processors (resource_watch.go); nil keeps no
	// watch.
	Watch *MachineWatch
	// CompactCEO writes the compact checkpoint of a registered Codex or pi CEO
	// as its compaction begins and, as it ends, queues the one wake that names
	// it, as goblins hook pre-compact and the SessionStart digest do for a Claude
	// CEO; without it a compaction does neither.
	CompactCEO func(h home.Home, e nativehook.Event, now time.Time) error
	// CI runs git for the CI wakes, and gh for what a merge train writes to
	// GitHub, and GitHub is what they read GitHub through; without both no
	// CI is watched.
	CI       execx.Runner
	GitHub   *githubapi.Client
	Progress execx.Runner
	// Reads answers the git reads the board repeats while the files git
	// reads for them are unchanged, and CI and Progress run through the same
	// cache (readcache.Runner); without it every read of a task's worktree
	// runs git.
	Reads *readcache.Cache
	// Defender reads what Microsoft Defender recorded since a time, for the
	// wake that tells the CEO of each new detection and upload under the
	// fleet's folders. It only reads.
	Defender func(ctx context.Context, since time.Time) (defender.Report, error)
	// Shared reads the services every goblin shares, the gate daemon, the
	// heavy-run line, the Docker engine and the Scrawl server, for the record
	// goblins shared reads; without it no shared service is checked.
	Shared *SharedProbes
	// Credentials opens the credential store goblins auth store writes, which a
	// credential request's card saves into; without it the board takes no
	// value.
	Credentials func() (auth.Store, error)
	// RefreshCredentials regenerates auth.ps1 for a project's running goblins
	// and tells each to re-source it, as goblins auth store does after it writes,
	// and returns the tasks it told.
	RefreshCredentials func(ctx context.Context, project string) ([]string, error)
	// Quota reads quota-axi, on the supervisor's own timers only: AFK mode's
	// report sets the reading last taken before it turned on beside the one
	// last taken before it turned off.
	Quota func(ctx context.Context) (quota.Report, string)
	// KeySpend reads the spend the API key one Pi credential source names
	// reports at its provider, for the dial beside the subscriptions; without
	// it no key spend is shown. It is read on the supervisor's own timers,
	// never while a board is built, and each source is read with the profile
	// and environment its session started with.
	KeySpend     func(ctx context.Context, source openrouter.Source) openrouter.Reading
	ActionsSpend func(ctx context.Context, now time.Time, month string) actionsbilling.Reading
	// UserEnvironment is the environment Windows gives a new process of this
	// user, which every goblin's terminal starts from and which names Pi's
	// own profile and any key in it; nil is this machine's, read the way a
	// spawn reads it.
	UserEnvironment func() ([]string, error)
	// Comeback brings the fleet back after a restart or sign-out; without it
	// nothing comes back by itself.
	Comeback *Comeback
	// StartAtLogin is whether Windows starts this home at login; without it
	// the board shows no such setting.
	StartAtLogin *StartAtLogin
	// DevDrive is the board's Dev Drive setting and the Command Center items
	// that set one up; without it the board shows neither.
	DevDrive *DevDrive
	// Tree reads each live goblin's family tree for its card; Start gives it
	// the board's record of each goblin's conversation. Without it no card
	// shows one, and nothing watches what the fleet starts.
	Tree *fleettree.Reader
	// PreparedOwnership re-reads ownership at prepared pause admission;
	// nil uses Tree's existing process and harness readers.
	PreparedOwnership func(context.Context, state.TaskMeta) (fleettree.Tree, error)
	// Windows lists the processes that show a window on the desktop, and
	// ConsoleShown says the console a process is attached to shows in one,
	// for the start watch; nil reads the desktop.
	Windows      func() (map[int]bool, error)
	ConsoleShown func(pid int, windowOwners map[int]bool) (bool, error)
	// HideConsole hides the console window a goblin's process shows and says
	// whether it hid one; nil hides it on the desktop (hideConsoleOnDesktop).
	HideConsole func(pid int) (bool, error)
	// Releases is where the board looks for a newer release of Code
	// Goblins; without it the board never looks and makes no Update item.
	Releases *Releases
	// Relabel renames the GitHub labels of the old name as further steps of
	// the crossing whose undo folder it is given; nil leaves them. Programs
	// reads what runs on the machine; nil reads the machine's.
	Relabel  func(folder string) error
	Programs cutover.Programs
	// ReadScreen reads a native terminal's console, and ProgramInstalled
	// when a harness's program was installed, for the harness updates the
	// board offers; nil reads the machine's.
	ReadScreen       func(host.Record) ([]string, error)
	ProgramInstalled func(harness.Kind) (string, time.Time, error)
	CEOJobActivity   func(host.Record) (string, error)
	// UpdateCheck runs a harness's own update check and returns what it
	// said, as its error why it failed, and HarnessCurrent reads whether a
	// harness's install is the newest its publisher offers; nil runs and
	// reads the machine's.
	UpdateCheck    func(context.Context, harness.Kind) (string, error)
	HarnessCurrent func(context.Context, harness.Kind) (bool, error)
	// APIAnswers checks that a model API's origin answers before the
	// supervisor carries on a goblin whose turn ended on an API error; nil
	// reaches the origin itself.
	APIAnswers func(ctx context.Context, origin string) error
	// KeyPages are the reviewed key page recipes the binary carries; the
	// browser broker lends a login's browser only for a provider they name.
	KeyPages keypages.Recipes
	// RestartWindows restarts Windows, the last step of the Overlord's
	// Restart PC, and EndHeavyRuns ends every run in the machine's heavy
	// line and names each; without RestartWindows the board restarts no PC
	// (pc_restart.go).
	RestartWindows func() error
	EndHeavyRuns   func() ([]string, error)
	// StopGateDaemon asks the gate daemon to stop through no-mistakes, so it
	// stops its own runs and keeps each run parked at a decision parked,
	// and reports whether a daemon that ran stopped. A quit and Restart PC
	// ask it before they end the heavy line's runs, since a gate's Test step
	// runs in that line: ended under a running daemon, it reads as a failed
	// test, and a daemon left running into Windows' shutdown starts programs
	// Windows no longer lets start (#3206). Nil asks nothing.
	StopGateDaemon func(ctx context.Context) (bool, error)
	// Fleet is the fleet this supervisor owns, which the board's Quit and
	// goblins quit end. Without it neither quits (quit.go).
	Fleet *Fleet
	// InspectCaller reads the ancestry and environment of the process a
	// request only the Overlord makes came from, such as a quit or the AFK
	// switch; nil reads the process itself.
	InspectCaller func(pid int) ([]proc.Entry, []string, error)
	// Clocks reads the machine's two clocks at once, which time a fleet
	// reading: the wall clock, which runs on while the machine sleeps, and
	// how long the machine has been awake, which its sleep does not move;
	// nil reads the machine's (machineClocks).
	Clocks func() (wall time.Time, awake time.Duration)
	// Zone is the owner's time zone, which a scheduled ask's time of day is
	// in. nil runs no scheduled asks, as in an example home.
	Zone *time.Location
	// CloudPlaces is what the supervisor needs to watch tasks at cloud places
	// (#3400); without it none is watched.
	CloudPlaces *CloudPlaces
}

type Service struct {
	Store     *Store
	Options   Options
	Git       Git
	Instance  string
	Started   time.Time
	mu        sync.Mutex
	lastError string
	// machineTerminalLocks holds a lock for each of his other machines a
	// terminal opens or ends on (machineLock).
	machineTerminalLocks sync.Map
	// sessionStreams holds each session's conversation stream as this
	// supervisor has read it, so a board view renders what the fleet agrees
	// on rather than reading the harness again for itself.
	sessionStreamsMu sync.Mutex
	sessionStreams   map[string]*heldStream
	// repeatedCalls holds, by task, what the fleet wakes' reading counted of
	// each live goblin's failing calls (repeated_calls.go). Only that reading
	// touches it.
	repeatedCalls map[string]*callWatch
	// scheduledAsks is the rules of goblins schedule as the fleet wakes'
	// last reading found them, and scheduledAsksErr why it could not read
	// them, which the board shows (scheduled_asks.go).
	scheduledAsks    []ScheduledAsk
	scheduledAsksErr error
	// boardErrors keeps an error the board would have shown the Overlord
	// from waking the CEO more than once an hour (board_errors.go).
	boardErrors          boardErrors
	isNativeInboxFailing bool
	nativeInboxRepair    error
	reconciled           time.Time
	presentationChecked  time.Time
	presentationIdentity string
	// registration is what the last recovery cycle found wrong with the
	// registration named registrationIdentity. It stands for that
	// registration alone: Snapshot shows it only while its own read finds the
	// same one.
	registration         string
	registrationIdentity string
	connectionSnapshots  *connections.Snapshots
	connectorWork        sync.WaitGroup
	history              []Task
	revision             uint64
	subscribers          map[chan struct{}]struct{}
	// historyBegun counts the rebuilds of Completed begun, and historyDone is
	// the count of the last one that finished. gone holds, for each task this
	// home started for the board it works for whose record RemoteReports
	// found gone, historyBegun when it first found it gone, until it says
	// the task finished.
	historyBegun, historyDone uint64
	gone                      map[string]uint64
	// pullRequests is what GitHub last said about each finished task's pull
	// request the history shows; only keepHistory touches it.
	pullRequests map[string]pullRequestState
	// awaitedPulls holds the state the scheduler last read of each pull
	// request a queued row waits on: OPEN, CLOSED or MERGED.
	awaitedPulls  map[string]string
	rootStarts    map[rootStart]rootStartReading
	isReadingRoot bool
	// historyErr is what the last history refresh met, settleErr what the
	// last look at the deliveries that await their reader met, and ceoWakeErr,
	// fleetErr and pushErr what every typed CEO wake, every fleet wake
	// reading and every app badge push met since the last recovery cycle; the
	// loop reports them with its next recovery cycle. ciUnreadable is why each watched repository's CI
	// cannot be read, as of the last fleet reading; publish joins it into
	// whatever it publishes for as long as the failure lasts.
	historyErr   error
	settleErr    error
	ceoWakeErr   error
	fleetErr     error
	pushErr      error
	ciUnreadable error
	// errorLines holds when each line of the supervisor's own errors was last
	// met, errorsUntold the new ones no wake has told the CEO of yet, and
	// errorsWoke when one last did.
	errorLines   map[string]time.Time
	errorsUntold []string
	errorsWoke   time.Time
	// errorClassesMet holds when the supervisor first met each class of its
	// errors, and errorClassesFiled the classes this run filed as root
	// issues for meeting them again.
	errorClassesMet   map[string]time.Time
	errorClassesFiled map[string]bool
	// heldDue wakes the worker as what the store holds for a moment comes
	// due. Only the worker touches it.
	heldDue      *time.Timer
	workProgress map[string]WorkProgress
	ciDurations  []CIDuration
	sameArea     map[string]sameArea
	// overlapReads holds, by repository, the overlap read still under way,
	// which the next CI poll takes on where it left off; only the fleet
	// readings touch it.
	overlapReads map[string]*tickets.OpenWork
	hostedChecks map[string]HostedChecks
	deploys      map[string]Deployment
	localReports map[string][]verify.Report
	localReadErr error
	// trees is each live goblin's family tree as keepTrees last read it.
	trees           map[string]fleettree.Tree
	progressReadErr error
	// guard is what the memory guard remembers between its readings.
	guard memoryGuard
	// resources is what the watch of the machine keeps between its samples
	// (resource_watch.go).
	resources resourceWatch

	// ceoUpdateRead and harnessUpdates are the harness updates the last look
	// found waiting for the CEO and for each goblin; ceoUpdating says the
	// CEO's pressed update runs now, and ceoUpdateProblem why the last one
	// did not.
	ceoUpdateRead    *harnessUpdateRead
	harnessUpdates   map[string]harnessUpdateRead
	ceoUpdating      bool
	ceoUpdateProblem string
	// apiErrorCarried is when the supervisor last carried each goblin on
	// after its turn ended on an API error. Only its own loop reads it.
	apiErrorCarried map[string]time.Time
	// crossing is the home's move to goblins' names as the last look found
	// it; isRelabelTried says this supervisor tried its labels once, and
	// ceoCrossingTries how often it restarted the CEO under the new names.
	crossing         *CrossingView
	isRelabelTried   bool
	ceoCrossingTries int
	// updateChecks is what the board knows of each harness's own update
	// check, by harness.
	updateChecks map[string]UpdateCheck
	// release is the newest release as the banner shows it, kept by the
	// release watch, which releaseNow asks for another look.
	release    *ReleaseView
	releaseNow chan struct{}
	// devDriveNow asks the Dev Drive watch for another look; devDriveConfig
	// serializes its changes to config\dev-drive.json with the board's, and
	// devDriveView is what it last found, under devDriveViewMu.
	devDriveNow chan struct{}
	// devDriveTick is how often the watch reads the config file; zero is a
	// minute, and a test sets it shorter.
	devDriveTick   time.Duration
	devDriveConfig sync.Mutex
	// devDriveStarted is when the watch last started the Dev Drive's startup
	// task, and isDevDriveStartRefused says Windows refused it, both under
	// devDriveConfig.
	devDriveStarted        time.Time
	isDevDriveStartRefused bool
	devDriveViewMu         sync.Mutex
	devDriveView           *DevDriveView
	// gateCarry is the supervisor's own carry of the gate's home.
	gateCarry gateCarry
	// trains are the merge trains the board shows, as keepTrains last read
	// them.
	trains []MergeTrainView
	// ceoJobs are the CEO's jobs the board shows, as keepCEOJobs last read
	// them, and ceoJobsErr why that read failed.
	ceoJobs    []ceojob.Job
	ceoJobsErr error
	// runRequests takes one run request at a time, so two with one ID never
	// both write a script.
	runRequests sync.Mutex
	// pushMu guards the app badge's push keys and apps (pushFile).
	pushMu sync.Mutex
	// remoteCards keeps one reading of the cards that tasks on other
	// machines raised from overwriting a newer one (ingestRemoteCards).
	remoteCards sync.Mutex
	// ordering saves one list order at a time.
	ordering sync.Mutex
	// allowanceRenewed carries, without blocking its sender, that an allowance
	// renewed, which makes the work review due.
	allowanceRenewed chan struct{}
	// folds keeps what each project's resolution read, for the start hold.
	folds foldProjects
	// starts guards starting, the task a Start is running goblins spawn for,
	// overlordStart, the last task the Overlord's own Start ran goblins spawn
	// for, startErrors, why each task's last Start failed, and startRetries,
	// when the scheduler tries again each start the network failed.
	starts        sync.Mutex
	starting      string
	overlordStart string
	startErrors   map[string]string
	startRetries  map[string]startRetry
	changing      map[string]string
	engineFrom    map[string]state.TaskMeta
	engineIdle    map[string]engineIdleReading
	changeErrors  map[string]taskChangeError
	// pausing is the condition each board Pause that runs now records, which
	// a paused goblin shows while it is paused again (#3427).
	pausing map[string]state.PauseCondition
	// asked are the Starts and Resumes the Overlord clicked that wait their
	// turn, oldest first; starts guards it. isAskedRunning says a runAsked
	// loop runs them now, and isAskedAgain that it was called again
	// meanwhile, so that loop looks once more.
	asked          []askedChange
	isAskedRunning bool
	isAskedAgain   bool
	// scheduling is what the scheduler made of its last reading with memory
	// free; mu guards it.
	scheduling *Scheduling
	// isCEOComingBack says the comeback is bringing the CEO back now; starts
	// guards it too.
	isCEOComingBack bool
	// isGateComingBack says the comeback is starting the gate daemon now;
	// starts guards it.
	isGateComingBack bool
	// messageStarts is the start the latest message to each session that was
	// not running made of it, keyed by task, the CEO's by none; starts guards
	// it (message_starts.go).
	messageStarts map[string]messageStart
	// pcRestart is the restart of the PC the Overlord's Restart PC began,
	// while it stops the fleet and after it stopped short; starts guards it
	// (pc_restart.go).
	pcRestart *PCRestart
	// quit is the quit the Overlord's Quit or goblins quit began, guarded by
	// starts (quit.go).
	quit *Quit
	// poolsKept is when the record of the kernel's pools last kept a
	// sample, and poolGrowth the tags that grew most since the sign-in
	// began as of that sample; mu guards both (kernel_pools.go).
	poolsKept  time.Time
	poolGrowth []PoolGrowth
	// comeback takes one change to the comeback record at a time, and
	// signedIn is when this sign-in began, read once.
	comeback sync.Mutex
	signedIn time.Time
	// credentialSaves takes one credential save at a time, and
	// credentialWork waits for the refresh and the CEO's notice each save
	// starts after it answers, and for the reading a billing consent rereads.
	credentialSaves sync.Mutex
	credentialWork  sync.WaitGroup
	// pages are the pages a poller watches now, by pageKey; pageSwept is when
	// the last sweep of every review session ended and pageSweeping whether
	// one runs. pageWork waits for the pollers and the sweep.
	pagesMu      sync.Mutex
	pages        map[string]bool
	pageTellers  map[string]bool
	pageSwept    time.Time
	pageSweeping bool
	// pagesFailing counts the sweeps in a row on which each page could not be
	// taken or ended, by pageKey. Only the one sweep that runs reads it.
	pagesFailing map[string]int
	pageWork     sync.WaitGroup
	// rootFilings is the root issues being filed, each away from the cycle
	// that found it, and the wakes their refusals raise.
	rootFilings sync.WaitGroup
	// afkChange takes one change to AFK mode at a time: a switch, a logged
	// decision or the items held. held are the items already held in the
	// stretch heldSession names.
	afkChange   sync.Mutex
	held        map[string]bool
	heldSession string
	// hisSettled are the cards of steps only he can take whose steps the log
	// holds settled, which afkChange guards.
	hisSettled map[string]bool
	// peerOf names the process at the other end of a connection to the board;
	// nil asks Windows.
	peerOf func(peer, board netip.AddrPort) (int, error)
	// windows is the machine as the proof of a board and the move of the
	// desktop window meet it; its zero value is Windows itself.
	windows windowSystem
	// boardGrants takes one read or change of the grants the home gave its
	// boards at a time.
	boardGrants sync.Mutex
	// dictations takes one read or change of the recent dictations at a
	// time.
	dictations sync.Mutex
	done       chan struct{}
	work       chan struct{}
	// looks takes each request to look at the fleet now, which the loop
	// answers by closing it once its cycle has run (see lookNow).
	looks  chan chan struct{}
	cancel context.CancelFunc
	// lifetime is the context the service runs under, which its closing
	// cancels: work a board request starts for every device, which no one
	// request owns, ends with it.
	lifetime context.Context
	// successor is the process a stop request named to hand the watcher
	// lock to, or 0.
	successor atomic.Int64
	// tickets keeps each task's GitHub issue where the task is; nil without
	// Options.Tickets.
	tickets *ticketKeeper
	// snapshots shares each build of the board's snapshot between its
	// readers, and buildSnapshot stands in for Snapshot in a test of that.
	snapshots     sharedSnapshots
	buildSnapshot func() (Snapshot, error)
	// steadyMemory and steadyDisk are the readings of memory and disk the
	// meter beat and the snapshot share, memory taken at most once a
	// liveBeat and disk at most once a processorWindow, and beat is the meter
	// beat's state.
	steadyMemory steadyReading[Memory]
	steadyDisk   steadyReading[Disk]
	beat         meterBeat
	// reads is what the snapshot remembers of the fleet's files, and
	// historyReads what the Completed column's rebuild remembers of each
	// finished task's, kept apart so neither crowds the other past keptLimit.
	reads        keptReads
	historyReads keptReads
	// memory is the keyword index of the memory files that recall reads.
	memory               memoryIndex
	subscriptionReadings map[string]quota.WeeklyReading
	// quotaReadAt is when the supervisor last began a quota-axi read.
	quotaReadAt time.Time
	// keySpendReadings are the last reading of each credential source the
	// live Pi sessions use, by source key; keySpendPlan is what the last
	// snapshot found live sessions using, which the dials' timer reads, and
	// keySpendReadAt is when it last began.
	keySpendReadings     map[string]openrouter.Reading
	keySpendPlan         keySpendPlan
	keySpendReadAt       time.Time
	actionsSpendReadings map[string]*actionsSpendEntry
	// allowance is the last reading quota-axi gave of each provider's
	// allowance, which AFK mode's switch takes rather than reading its own.
	allowance map[string]keptAllowance
	// weeklyFloors are the weekly floors the last fleet reading paused by,
	// by provider, for the dials, and none while config/fleet.json cannot
	// be read.
	weeklyFloors map[string]float64
	// browsers lends each browser login's Chrome to one goblin at a time.
	browsers       *browserBroker
	browserSignins sync.Mutex
	// screens runs each goblin's own browser, which the board shows.
	screens *taskBrowsers
}

// snapshotRefresh is how often every board gets a fresh snapshot with nothing
// published: a goblin's status file changes without the store changing.
const snapshotRefresh = 15 * time.Second

// Start acquires the same singleton as legacy watch BEFORE opening recovery
// state. The browser, hook writers, and competing serve invocations cannot
// create a second controller or replay actions outside this lease.
func Start(ctx context.Context, h home.Home, options Options) (*Service, error) {
	if !options.HoldsWatchLock {
		if err := AcquireWatchLock(h.State); err != nil {
			return nil, fmt.Errorf("supervisor: existing watch owner must finish before serve: %w", err)
		}
	}
	clearStopRequest(h.State)
	store, err := Open(h)
	if err != nil {
		if !options.HoldsWatchLock {
			_ = lock.ReleaseExclusiveNamed(h.State, ".watch.lock")
		}
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		if !options.HoldsWatchLock {
			_ = lock.ReleaseExclusiveNamed(h.State, ".watch.lock")
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{Store: store, Options: options, Git: Git{Reads: options.Reads}, Instance: hex.EncodeToString(id[:]), Started: time.Now().UTC(), subscribers: map[chan struct{}]struct{}{}, done: make(chan struct{}), work: make(chan struct{}, 1), allowanceRenewed: make(chan struct{}, 1), looks: make(chan chan struct{}), releaseNow: make(chan struct{}, 1), devDriveNow: make(chan struct{}, 1), cancel: cancel, lifetime: ctx}
	if options.Tickets != nil {
		s.tickets = newTicketKeeper(h, options.Tickets)
	}
	s.browsers = newBrowserBroker(h, options, func(err error) { s.publish(fmt.Errorf("browser logins: %w", err)) })
	s.screens = newTaskBrowsers(h.State, s.notify, s.endCardScreens, func(err error) { s.publish(fmt.Errorf("goblin browsers: %w", err)) })
	if options.Tree != nil {
		options.Tree.Recorded = store.recordedSession
		options.Tree.Awaited = s.awaited
	}
	if options.KeepConnectors {
		s.startConnectors(ctx)
	}
	go s.run(ctx)
	return s, nil
}

func (s *Service) Close() {
	s.cancel()
	<-s.done
	s.closeConnectors()
}

func (s *Service) Done() <-chan struct{} { return s.done }

// storageGrace is how long a failing store stays off the board. A failed
// save loses nothing: what it would have saved stays where it came from (an
// inbox file, an action not yet acknowledged), and the next cycle, at most
// two seconds away, saves it again. Only a store that keeps failing is the
// Overlord's business.
const storageGrace = 30 * time.Second

// wakeActions asks the worker to take the next queued action now rather than
// at its next cycle, as Send now on a queued message does.
func (s *Service) wakeActions() {
	select {
	case s.work <- struct{}{}:
	default:
	}
}

func (s *Service) publish(err error) {
	if errors.Is(err, ErrStorage) {
		if since := s.Store.failingSince.Load(); since == 0 || time.Since(time.Unix(0, since)) < storageGrace {
			err = withoutStorage(err)
		}
	}
	// Unreadable CI is left out: it wakes the CEO as ci_unreadable or
	// pr_unread, once its failure holds.
	s.wakeForNewErrors(err, time.Now())
	s.mu.Lock()
	err = errors.Join(err, s.ciUnreadable)
	if err != nil {
		s.lastError = bounded(err.Error(), 1000)
	} else {
		s.lastError = ""
	}
	s.mu.Unlock()
	s.notify()
}

// withoutStorage is err with every storage failure taken out of it, so the
// other errors a cycle met still reach the board; nil when only storage
// failed.
func withoutStorage(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var kept []error
		for _, part := range joined.Unwrap() {
			if part = withoutStorage(part); part != nil {
				kept = append(kept, part)
			}
		}
		return errors.Join(kept...)
	}
	if errors.Is(err, ErrStorage) {
		return nil
	}
	return err
}

// notify sends every board a fresh snapshot, keeping the last error.
func (s *Service) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision++
	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Service) subscribe() (chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{}, 1)
	s.subscribers[ch] = struct{}{}
	return ch, func() { s.mu.Lock(); delete(s.subscribers, ch); s.mu.Unlock() }
}

func (s *Service) run(ctx context.Context) {
	defer close(s.done)
	defer s.letGoOfWatchLock()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.work:
				s.process(ctx)
			}
		}
	}()
	defer func() { s.cancel(); <-workerDone }()
	settleDone := make(chan struct{})
	go func() {
		defer close(settleDone)
		s.keepSettlingDeliveries(ctx, settleEvery)
	}()
	defer func() { s.cancel(); <-settleDone }()
	pipeDone := make(chan struct{})
	go func() {
		defer close(pipeDone)
		s.serveRunRequests(ctx)
	}()
	defer func() { s.cancel(); <-pipeDone }()
	browsersDone := make(chan struct{})
	go func() {
		defer close(browsersDone)
		s.keepBrowsers(ctx)
	}()
	defer func() { s.cancel(); <-browsersDone }()
	defer func() { s.cancel(); s.pageWork.Wait() }()
	historyDone := make(chan struct{})
	go func() {
		defer close(historyDone)
		s.keepHistory(ctx, historyRefresh, historyWatch)
	}()
	defer func() { s.cancel(); <-historyDone }()
	crossingDone := make(chan struct{})
	go func() {
		defer close(crossingDone)
		s.keepCrossing(ctx, crossingEvery)
	}()
	defer func() { s.cancel(); <-crossingDone }()
	memoryDone := make(chan struct{})
	go func() {
		defer close(memoryDone)
		s.keepMemoryIndex(ctx)
	}()
	defer func() { s.cancel(); <-memoryDone }()
	usageDone := make(chan struct{})
	go func() {
		defer close(usageDone)
		s.keepSubscriptionUsage(ctx, time.Minute)
	}()
	defer func() { s.cancel(); <-usageDone }()
	awakeDone := make(chan struct{})
	go func() {
		defer close(awakeDone)
		s.keepCEOAwake(ctx, ceoWakeEvery)
	}()
	defer func() { s.cancel(); <-awakeDone }()
	backDone := make(chan struct{})
	go func() {
		defer close(backDone)
		s.keepCEOBack(ctx, ceoBackEvery)
	}()
	defer func() { s.cancel(); <-backDone }()
	fleetDone := make(chan struct{})
	go func() {
		defer close(fleetDone)
		s.keepFleetWakes(ctx, fleetWatchEvery)
	}()
	defer func() { s.cancel(); <-fleetDone }()
	beatDone := make(chan struct{})
	go func() {
		defer close(beatDone)
		s.keepMeterBeat(ctx, liveBeat)
	}()
	defer func() { s.cancel(); <-beatDone }()
	guardDone := make(chan struct{})
	go func() {
		defer close(guardDone)
		s.keepMemoryGuard(ctx, memoryGuardEvery)
	}()
	defer func() { s.cancel(); <-guardDone }()
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		if s.Options.Watch != nil {
			s.keepResourceWatch(ctx, resourceWatchEvery)
		}
	}()
	defer func() { s.cancel(); <-watchDone }()
	pushDone := make(chan struct{})
	go func() {
		defer close(pushDone)
		if s.Options.Push != nil {
			s.keepPushing(ctx)
		}
	}()
	defer func() { s.cancel(); <-pushDone }()
	ticketsDone := make(chan struct{})
	go func() {
		defer close(ticketsDone)
		if s.tickets != nil {
			s.keepTickets(ctx, ticketRetry, ticketWatch)
		}
	}()
	defer func() { s.cancel(); <-ticketsDone }()
	rootsDone := make(chan struct{})
	go func() {
		defer close(rootsDone)
		if s.Options.RootIssues != nil {
			s.keepPickingUpRoots(ctx, rootPickupEvery)
		}
	}()
	defer func() { s.cancel(); <-rootsDone }()
	reviewDone := make(chan struct{})
	go func() {
		defer close(reviewDone)
		if s.Options.WorkReview != nil {
			s.keepReviewingWork(ctx)
		}
	}()
	defer func() { s.cancel(); <-reviewDone }()
	updatesDone := make(chan struct{})
	go func() {
		defer close(updatesDone)
		s.keepHarnessUpdates(ctx, harnessUpdateEvery)
	}()
	defer func() { s.cancel(); <-updatesDone }()
	apiErrorsDone := make(chan struct{})
	go func() {
		defer close(apiErrorsDone)
		s.keepCarryingOnAfterAPIErrors(ctx, apiErrorCarryOnEvery)
	}()
	defer func() { s.cancel(); <-apiErrorsDone }()
	ceoJobsDone := make(chan struct{})
	go func() {
		defer close(ceoJobsDone)
		s.keepCEOJobs(ctx)
	}()
	defer func() { s.cancel(); <-ceoJobsDone }()
	treesDone := make(chan struct{})
	go func() {
		defer close(treesDone)
		if s.Options.Tree != nil {
			s.keepTrees(ctx)
		}
	}()
	defer func() { s.cancel(); <-treesDone }()
	startsDone := make(chan struct{})
	go func() {
		defer close(startsDone)
		if s.Options.Tree != nil {
			s.keepStartWatch(ctx)
		}
	}()
	defer func() { s.cancel(); <-startsDone }()
	releasesDone := make(chan struct{})
	go func() {
		defer close(releasesDone)
		if s.Options.Releases != nil {
			s.watchReleases(ctx)
		}
	}()
	defer func() { s.cancel(); <-releasesDone }()
	devDriveDone := make(chan struct{})
	go func() {
		defer close(devDriveDone)
		if s.Options.DevDrive != nil {
			s.watchDevDrive(ctx)
		}
	}()
	defer func() { s.cancel(); <-devDriveDone }()
	// A single inbox watcher, independent of task count. A timeout also
	// recovers notifications lost during atomic renames or an AV filter fault.
	notified := make(chan struct{}, 1)
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		waiter, err := watch.NewNativeWaiter(nativehook.SpoolDir(s.Store.Home.State))
		if err == nil {
			defer waiter.Close()
		}
		for ctx.Err() == nil {
			before := time.Now()
			if waiter != nil {
				waiter.Wait(ctx, 2*time.Second)
			} else {
				time.Sleep(2 * time.Second)
			}
			if elapsed := time.Since(before); elapsed < 25*time.Millisecond {
				time.Sleep(25*time.Millisecond - elapsed)
			}
			select {
			case notified <- struct{}{}:
			default:
			}
		}
	}()
	defer func() { s.cancel(); <-waitDone }()
	stopWatchDone := make(chan struct{})
	go func() {
		defer close(stopWatchDone)
		s.watchForStop(ctx)
	}()
	defer func() { s.cancel(); <-stopWatchDone }()
	reconcile := time.NewTicker(time.Minute)
	defer reconcile.Stop()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	refresh := time.NewTicker(snapshotRefresh)
	defer refresh.Stop()
	s.cycle(ctx, true)
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh.C:
			s.notify()
		case looked := <-s.looks:
			// A report changes a goblin's status file, which no cycle
			// counts as a change, so the boards are told here.
			before := s.Revision()
			s.cycle(ctx, false)
			if s.Revision() == before {
				s.notify()
			}
			close(looked)
		case <-reconcile.C:
			s.cycle(ctx, true)
		case <-notified:
			s.cycle(ctx, false)
		case <-s.Store.changed:
			s.cycle(ctx, false)
		case <-heartbeat.C:
			if !lock.HeldByNamed(s.Store.Home.State, ".watch.lock", os.Getpid()) {
				s.publish(errors.New("supervisor lost singleton ownership"))
				return
			}
			if err := monitor.TouchHeartbeat(s.Store.Home.State, time.Now()); err != nil {
				s.publish(err)
			}
		}
	}
}

// stopLook is how often the supervisor looks for a stop request.
const stopLook = 250 * time.Millisecond

// watchForStop ends the supervisor's work when a stop request names it, by
// cancelling it, so the cycle in progress is cut short rather than waited
// for: the loop looked for a request only between cycles, and the
// once-a-minute reconcile can hold one for minutes. An update that stops the
// supervisor then waits a moment, not its whole stop wait, and ends a process
// that has already let go rather than one in the middle of a cycle.
func (s *Service) watchForStop(ctx context.Context) {
	look := time.NewTicker(stopLook)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			if successor, isRequested := stopRequested(s.Store.Home.State); isRequested {
				s.successor.Store(int64(successor))
				s.cancel()
				return
			}
		}
	}
}

// letGoOfWatchLock gives the watcher lock up as the supervisor ends: to the
// successor its stop request named, an update or an install restarting it,
// which is handed the lock so that it is never free in between, or else by
// releasing it. A successor that no longer runs is handed nothing. It leaves
// the fleet running first (Options.LeaveFleet), unless a quit ended it.
func (s *Service) letGoOfWatchLock() {
	if s.Options.LeaveFleet != nil && !s.hasQuit() {
		s.Options.LeaveFleet()
	}
	if successor := int(s.successor.Load()); successor != 0 {
		if lock.HandOverExclusiveNamed(s.Store.Home.State, watchLock, successor) == nil {
			return
		}
	}
	_ = lock.ReleaseExclusiveNamed(s.Store.Home.State, watchLock)
}

func (s *Service) cycle(ctx context.Context, recover bool) {
	// A cycle runs on each hook event and each save, many a minute, and the
	// fleet wakes change about once a minute, so they are read again only
	// once their file changed (#1716).
	watched, fleetReadErr := kept(&s.reads, "fleet wakes", []string{fleetWakesPath(s.Store.Home.State)}, func() (fleetWakes, error) {
		return readFleetWakes(s.Store.Home.State)
	})
	localReports, localReadErr := s.readLocalReports()
	s.mu.Lock()
	s.workProgress, s.ciDurations, s.sameArea, s.progressReadErr = watched.Progress, watched.Durations, watched.SameArea, fleetReadErr
	s.hostedChecks, s.deploys = watched.Hosted, watched.Deploys
	s.localReports, s.localReadErr = localReports, localReadErr
	s.mu.Unlock()
	before := s.Store.Snapshot().Revision
	events, ingestErr := s.Store.Ingest()
	followErr := s.followNativeCEO(events)
	if ingestErr != nil && !isNativeInboxReadFailure(s.Store.Home.State, ingestErr) {
		s.publish(errors.Join(ingestErr, followErr))
		return
	}
	wasNativeInboxFailing := s.isNativeInboxFailing
	s.isNativeInboxFailing = ingestErr != nil && !errors.Is(ingestErr, errNativeInboxRecreated)
	s.mu.Lock()
	isNativeInboxProblemNew := s.isNativeInboxFailing && !strings.Contains(s.lastError, ingestErr.Error())
	ingestErr = errors.Join(ingestErr, s.nativeInboxRepair)
	s.nativeInboxRepair = nil
	s.mu.Unlock()
	// Question failures cannot stop native events or independent progression.
	reconcileErr := errors.Join(ingestErr, followErr, s.Store.wakeForAFillingInbox(), s.Store.ingestQuestions())
	reconcileErr = errors.Join(reconcileErr, s.Store.ingestAnswers())
	reconcileErr = errors.Join(reconcileErr, s.Store.ingestActivity())
	reconcileErr = errors.Join(reconcileErr, s.Store.ingestReviews(), s.ingestRemoteCards())
	reconcileErr = errors.Join(reconcileErr, s.Store.ingestGoblinRuns())
	reconcileErr = errors.Join(reconcileErr, s.Store.ingestHookFailures())
	reconcileErr = errors.Join(reconcileErr, s.ingestCredentialRequests())
	reconcileErr = errors.Join(reconcileErr, s.expireCredentials(time.Now()))
	reconcileErr = errors.Join(reconcileErr, s.Store.expireRuns(time.Now()))
	reconcileErr = errors.Join(reconcileErr, s.finishRuns(ctx))
	reconcileErr = errors.Join(reconcileErr, s.Store.retireItems())
	reconcileErr = errors.Join(reconcileErr, s.Store.retireGoblinRuns())
	reconcileErr = errors.Join(reconcileErr, s.Store.retireGoblinCredentials())
	if ceo := readCEOState(s.Store.Home.State); ceo.registered && ceo.problem == "" {
		reconcileErr = errors.Join(reconcileErr, s.Store.followCEO(ceo.identity), s.retellRuns(ctx))
	}
	reconcileErr = errors.Join(reconcileErr, s.Store.supersedeQuestions())
	reconcileErr = errors.Join(reconcileErr, s.takeBackLeftTyped(ctx))
	reconcileErr = errors.Join(reconcileErr, s.Store.settleQueuedSends(time.Now().UTC(), s.lookAtQueuedSend))
	reconcileErr = errors.Join(reconcileErr, s.tellLostSends())
	reconcileErr = errors.Join(reconcileErr, s.applyEngineChoices(ctx, time.Now().UTC()))
	reconcileErr = errors.Join(reconcileErr, s.holdForOverlord(time.Now().UTC()))
	reconcileErr = errors.Join(reconcileErr, s.settleHisCards(time.Now().UTC()))
	s.reconcilePresentations()
	s.watchPages(ctx)
	s.sweepPages(ctx)
	if recover {
		if s.Options.Reconcile != nil {
			reconcileErr = errors.Join(reconcileErr, s.Options.Reconcile(ctx))
		}
		s.checkRegistration()
		if snapshot, err := s.boardSnapshot(); err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
		} else {
			reconcileErr = errors.Join(reconcileErr, s.tellWaitCycles(snapshot), s.tellParkedRuns(snapshot))
		}
		s.mu.Lock()
		reconcileErr = errors.Join(reconcileErr, s.historyErr, s.settleErr, s.ceoWakeErr, s.fleetErr, s.pushErr)
		s.ceoWakeErr, s.fleetErr, s.pushErr = nil, nil, nil
		s.mu.Unlock()
		reconcileErr = errors.Join(reconcileErr, s.Store.pruneReviews(time.Now()))
		reconcileErr = errors.Join(reconcileErr, s.Store.pruneRuns(time.Now()))
		reconcileErr = errors.Join(reconcileErr, s.Store.pruneCredentials(time.Now()))
		// A goblin live before names existed is named here, so the board
		// never mixes names and ids.
		reconcileErr = errors.Join(reconcileErr, goblinname.Backfill(s.Store.Home.State))
		s.mu.Lock()
		s.reconciled = time.Now().UTC()
		s.mu.Unlock()
		reconcileErr = errors.Join(reconcileErr, s.refreshCEOConversation(ctx))
		reconcileErr = errors.Join(reconcileErr, finishTakenResumes(s.Store.Home.State))
		reconcileErr = errors.Join(reconcileErr, handOverReplacedResumes(s.Store.Home.State))
		reconcileErr = errors.Join(reconcileErr, s.endUnreportedTurns())
		reconcileErr = errors.Join(reconcileErr, s.reconcileTasks(time.Now()))
	}
	select {
	case s.work <- struct{}{}:
	default:
	}
	if recover || wasNativeInboxFailing != s.isNativeInboxFailing || isNativeInboxProblemNew || errors.Is(ingestErr, errNativeInboxRecreated) || before != s.Store.Snapshot().Revision {
		s.publish(reconcileErr)
	}
}

// keepHistory rebuilds the Completed column away from the loop: at start,
// whenever historyMark changes (a task finished, or its gate saw it merge),
// which it checks every watch, and otherwise every interval. Its merge scan
// reads fleet repositories with git, and on the loop it took most of each
// minute while native events, the heartbeat and every snapshot waited. Each
// rebuild reaches the board at once.
func (s *Service) keepHistory(ctx context.Context, every, watch time.Duration) {
	ticker := time.NewTicker(watch)
	defer ticker.Stop()
	var mark string
	var rebuilt time.Time
	for {
		if next := s.historyMark(); next != mark || time.Since(rebuilt) >= every {
			mark, rebuilt = next, time.Now()
			err := errors.Join(s.closeDeliveredRows(), s.refreshHistory(ctx, time.Now().UTC()))
			s.mu.Lock()
			s.historyErr = err
			s.mu.Unlock()
			s.notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// historyMark names what changes when Completed gains a card: the live task
// records, which cleanup removes as a task finishes, the tasks whose gate saw
// their pull request merge, and the goblins whose latest report is done.
func (s *Service) historyMark() string {
	var mark strings.Builder
	if entries, err := os.ReadDir(s.Store.Home.State); err == nil {
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".meta") {
				mark.WriteString(entry.Name() + ";")
			}
		}
	}
	for _, directory := range []string{"outcomes", "lifecycle"} {
		if entries, err := os.ReadDir(filepath.Join(s.Store.Home.State, directory)); err == nil {
			for _, entry := range entries {
				if info, err := entry.Info(); err == nil && !info.IsDir() {
					fmt.Fprintf(&mark, "%s/%s@%d;", directory, entry.Name(), info.ModTime().UnixNano())
				}
			}
		}
	}
	var merged []string
	for id, evaluation := range s.Store.Snapshot().Tasks {
		if evaluation.Phase == "merged" || evaluation.Phase == "done" || s.reportedDone(id) != "" {
			merged = append(merged, id+"@"+evaluation.Generation)
		}
	}
	slices.Sort(merged)
	mark.WriteString(strings.Join(merged, ";"))
	return mark.String()
}

// reportedDone is the pull request a live goblin's latest report says it
// delivered, which its merge then completes, or "" when its latest report is
// not done or names none.
func (s *Service) reportedDone(id string) string {
	meta, err := s.taskMeta(id)
	if err != nil {
		return ""
	}
	lines, _ := s.statusTail(id)
	return deliveredPR(lines, meta.SpawnGen)
}

// hasDelivered is HasDelivered for meta's goblin. The supervisor too can ask
// before it takes in a prompt's hook event: it plans its comeback at its
// first memory reading, before its first cycle takes in the native inbox, and
// a cycle takes in at most 256 events. A record that cannot be read is said
// on the board and leaves the goblin taken as not delivered, so it comes back
// or is paused rather than left as it is.
func (s *Service) hasDelivered(meta state.TaskMeta) bool {
	isDelivered, err := HasDelivered(s.Store.Home.State, meta)
	if err != nil {
		s.publish(err)
	}
	return isDelivered
}

// HasDelivered reports whether the latest report of meta's goblin delivered
// and its session took no prompt after it, as one the CEO steers back to work
// with goblins send takes. Such a goblin waits on the merge, or on nothing
// once it closed its issue, not on a session: on 2026-10-27 three that a
// restart brought back each spent a fresh session only to report the same
// pull request done again. A prompt is looked for in the hook events still
// waiting in the native inbox as well as in the board's record, since
// goblins resume runs without the supervisor and the supervisor can ask
// before it takes them in. The report's time is kept to the second, so a
// prompt counts from the second after it. The prompt is looked for only for
// a goblin whose latest report delivered, and a record that cannot be read
// is an error, never taken as no prompt.
func HasDelivered(directory string, meta state.TaskMeta) (bool, error) {
	lines, _ := state.TailStatus(directory, meta.ID, 200)
	if !reportsDelivery(lines, meta.SpawnGen) {
		return false, nil
	}
	reportedAt, _ := latestReport(lines, spawnTime(meta.SpawnGen))
	isPromptedSince, err := NativePromptSince(directory, meta.ID, meta.SpawnGen, reportedAt.Add(time.Second))
	if err != nil {
		return false, fmt.Errorf("read whether %s took a prompt since it reported its delivery done: %w", meta.ID, err)
	}
	return !isPromptedSince, nil
}

// reportsDelivery reports whether the latest report of generation delivered: a
// pull request, the issue a decision had it close in place of one, or the
// report a local-only task kept, which opens none.
func reportsDelivery(lines []string, generation string) bool {
	_, report := latestReport(lines, spawnTime(generation))
	return deliveredPR(lines, generation) != "" || state.DoneClosed(report) != "" || state.DoneReport(report) != ""
}

func deliveredPR(lines []string, generation string) string {
	spawned := spawnTime(generation)
	if _, report := latestReport(lines, spawned); reportKind(report) != "done" {
		return ""
	}
	_, pr := statusActivity(lines, spawned)
	return pr
}

// refreshHistory rebuilds the Completed column: finished tasks, those that
// finished on the machines that work for this board, the pull requests
// merged into fleet repositories, and what GitHub says of the finished
// tasks' other pull requests.
func (s *Service) refreshHistory(ctx context.Context, now time.Time) error {
	s.mu.Lock()
	s.historyBegun++
	rebuild := s.historyBegun
	s.mu.Unlock()
	history := finishedTasks(s.Store.Home, &s.historyReads, now)
	elsewhere, elsewhereErr := s.finishedElsewhere(now)
	history = append(history, elsewhere...)
	for id, evaluation := range s.Store.Snapshot().Tasks {
		reported := s.reportedDone(id)
		if evaluation.Phase != "done" && evaluation.Phase != "merged" && reported == "" {
			continue
		}
		meta, err := state.ReadTaskMeta(s.Store.Home.State, id)
		if err != nil || evaluation.Generation != meta.SpawnGen {
			continue
		}
		if evaluation.PR == "" {
			evaluation.PR = reported
		}
		if evaluation.PR == "" {
			lines, _ := state.TailStatus(s.Store.Home.State, id, 200)
			_, evaluation.PR = statusActivity(lines, spawnTime(meta.SpawnGen))
		}
		if evaluation.PR != "" {
			history = append(history, Task{ID: id, Title: meta.Title, Project: filepath.Base(meta.Project), Evaluation: evaluation})
		}
	}
	err := elsewhereErr
	if s.Options.MergedPRs != nil {
		merged, mergedErr := s.Options.MergedPRs(ctx, now.Add(-historyWindow))
		history = withMergedPRs(history, merged)
		err = errors.Join(err, mergedErr)
	}
	err = errors.Join(err, s.withPullRequestStates(ctx, history, now))
	s.mu.Lock()
	s.history, s.historyDone = history, rebuild
	s.revision++
	s.mu.Unlock()
	return err
}

// checkRegistration runs on the once-a-minute recovery cycle and asks the
// terminal backend what Snapshot's own read of the registration cannot, so a
// CEO that moved shows as one state on the board before anyone tries to
// deliver to it.
func (s *Service) checkRegistration() {
	if s.Options.CEO == nil {
		return
	}
	problem := ""
	identity, err := s.Options.CEO.examine()
	if err != nil {
		problem = err.Error()
	}
	s.mu.Lock()
	s.registration, s.registrationIdentity = problem, identity
	s.mu.Unlock()
}

func (s *Service) reconcileTasks(now time.Time) error {
	d := s.Store.Snapshot()
	// Gate evidence outlives native hooks and retained session nodes. Only a
	// fresh monitor observation can suppress evaluation for a working agent.
	for task, id := range d.TaskSessions {
		node := d.Sessions[id]
		meta, err := state.ReadTaskMeta(s.Store.Home.State, task)
		if err != nil {
			continue // Retired task metadata is not reconstructed from old events.
		}
		prior := d.Tasks[task]
		if record, err := state.ReadLifecycle(s.Store.Home.State, task); err == nil && record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
			continue
		}
		if prior.Generation == meta.SpawnGen && prior.Phase == "done" && !node.UpdatedAt.After(prior.At) {
			continue
		}
		if node.Generation != "" && node.Generation != meta.SpawnGen || node.ID == "" && prior.Generation != meta.SpawnGen {
			continue
		}
		if (node.Phase == "active" || node.Phase == "started") && s.runtimeEvidence(meta, node, now).working() {
			continue
		}
		if evaluationPending(d.Actions, task) {
			continue
		}
		if err := s.Store.queueUnlessEvaluating(Action{Kind: "evaluate", TaskID: task, Session: id, EventID: node.LastEventID, Generation: meta.SpawnGen}, now); err != nil {
			return err
		}
	}
	// A task no native hook has reported is evaluated from its worktree and
	// gate alone, so its status and pull request come from the fleet instead
	// of waiting on hooks that may never be installed.
	entries, err := os.ReadDir(s.Store.Home.State)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		task, ok := strings.CutSuffix(entry.Name(), ".meta")
		if !ok || entry.IsDir() || d.TaskSessions[task] != "" {
			continue
		}
		meta, err := state.ReadTaskMeta(s.Store.Home.State, task)
		if err != nil {
			continue
		}
		if prior := d.Tasks[task]; prior.Generation == meta.SpawnGen && prior.Phase == "done" || evaluationPending(d.Actions, task) {
			continue
		}
		if record, err := state.ReadLifecycle(s.Store.Home.State, task); err == nil && record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
			continue
		}
		if err := s.Store.queueUnlessEvaluating(Action{Kind: "evaluate", TaskID: task, Generation: meta.SpawnGen}, now); err != nil {
			return err
		}
	}
	return nil
}

func evaluationPending(actions []Action, task string) bool {
	return slices.ContainsFunc(actions, func(a Action) bool {
		return a.TaskID == task && a.Kind == "evaluate" && (a.Status == "queued" || a.Status == "running")
	})
}

// actionTimeout bounds one action's run, so an evaluation or delivery that
// never returns cannot hold the queue.
const actionTimeout = 45 * time.Second

func (s *Service) process(ctx context.Context) {
	defer s.wakeAsHeldComeDue()
	for i := 0; i < maxActions && ctx.Err() == nil; i++ {
		if !s.Store.HasRunnable() {
			break
		}
		boundedCtx, cancel := context.WithTimeout(ctx, actionTimeout)
		err := s.Store.ProcessOne(boundedCtx, s.execute)
		cancel()
		if err != nil && !errors.Is(err, ErrDeferred) {
			s.publish(err)
			return
		}
		s.publish(nil)
	}
}

// wakeAsHeldComeDue wakes the worker the moment what the store holds for a
// moment can go, the answers held for the Overlord's next one or a message
// to the CEO at the end of its undo window, so neither is held past its
// window: left to the loop, it would go at whichever cycle came after, up to
// two seconds later. Only the worker calls it.
func (s *Service) wakeAsHeldComeDue() {
	if s.heldDue != nil {
		s.heldDue.Stop()
	}
	wait := s.Store.heldDueIn()
	if wait <= 0 {
		return
	}
	s.heldDue = time.AfterFunc(wait, func() {
		select {
		case s.work <- struct{}{}:
		default:
		}
	})
}

func (s *Service) execute(ctx context.Context, a Action) (Evaluation, error) {
	if a.Kind == "feedback" || a.Kind == "ceo_message" {
		return Evaluation{}, fmt.Errorf("%w: obsolete action kind %q is not accepted", ErrRejected, a.Kind)
	}
	if a.Kind != "evaluate" && a.Kind != "review" && a.Kind != "ceo_answer" && a.Kind != "goblin_answer" && a.Kind != "answer_change" && a.Kind != "review_answer" && a.Kind != "review_clear" && a.Kind != "shipped_clear" && a.Kind != "question_clear" && a.Kind != "run" && a.Kind != "run_stop" && a.Kind != "run_skip" && a.Kind != "run_answer" && a.Kind != "message" && a.Kind != "send" {
		return Evaluation{}, fmt.Errorf("%w: unsupported action kind %q", ErrRejected, a.Kind)
	}
	if a.Kind == "message" || a.Kind == "send" {
		return s.deliverMessage(ctx, a)
	}
	if a.Kind == "run" {
		return s.startRun(ctx, a)
	}
	if a.Kind == "run_skip" || a.Kind == "run_answer" {
		return s.declineRun(ctx, a)
	}
	if a.Kind == "run_stop" {
		return s.stopRun(ctx, a)
	}
	if a.Kind == "review_answer" {
		return s.answerReview(ctx, a)
	}
	// Got it closed its card when the board took it, and nobody asked for it.
	if a.Kind == "shipped_clear" {
		return Evaluation{Reason: "Got it."}, nil
	}
	// A clear closed its item when the board took it. The CEO asked a
	// dismissed question, or holds the goblin's notify that did, so it hears
	// here that the Overlord dismissed it.
	if a.Kind == "review_clear" || a.Kind == "question_clear" {
		evaluation := Evaluation{Reason: clearedFromTheCommandCenter}
		if a.Kind == "question_clear" && len(a.Dismissed) > 0 {
			evaluation.Reason = "Dismissed from the Command Center."
		}
		var notices []string
		var goblins []Question
		for _, question := range s.Store.Snapshot().Questions {
			if !slices.Contains(a.Dismissed, question.ID) {
				continue
			}
			whose := "your question " + question.ID
			if question.Task != "" {
				whose = fmt.Sprintf("%s's question %s, whose notify %d still waits for you", question.Task, question.ID, question.Seq)
				goblins = append(goblins, question)
			}
			notices = append(notices, "The Overlord dismissed "+whose+" from the Command Center: answered elsewhere or no longer needed. It asked: "+question.Text)
		}
		if len(notices) > 0 {
			if err := s.tellCEO(ctx, strings.Join(notices, "\n"), false); err != nil {
				if errors.Is(err, ErrDeferred) {
					return Evaluation{Reason: "Dismissed. The CEO will be told when its input is ready."}, err
				}
				evaluation.Reason += " The CEO could not be told: " + bounded(err.Error(), 300)
			}
		}
		// The goblin that asked hears it too, once, and goes on without it.
		for _, question := range goblins {
			if s.Options.CEO == nil {
				evaluation.Reason += " " + question.Task + " could not be told: message transport is unavailable."
			} else if _, err := s.Options.CEO.SendGoblin(ctx, question.Task, question.Identity, "The Overlord skipped your question "+question.ID+" from the Command Center. Go on without it."); err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
				evaluation.Reason += " " + question.Task + " could not be told: " + bounded(err.Error(), 300)
			}
		}
		if a.Kind == "review_clear" {
			evaluation.Reason += s.tellOfAClearedWait(ctx, a.ReviewID)
		}
		return evaluation, nil
	}
	if a.Kind == "goblin_answer" {
		return s.answerGoblin(ctx, a)
	}
	if a.Kind == "answer_change" {
		return s.changeAnswer(ctx, a)
	}
	if a.Kind == "ceo_answer" {
		if s.Options.CEO == nil {
			return Evaluation{}, fmt.Errorf("%w: CEO message transport is unavailable", ErrRejected)
		}
		questions := s.Store.Snapshot().Questions
		var answers []string
		for _, answer := range append([]Action{a}, a.With...) {
			i := slices.IndexFunc(questions, func(q Question) bool {
				return q.ID == answer.QuestionID && q.Identity == answer.Generation && q.AnswerID == answer.ID
			})
			if i < 0 {
				return Evaluation{}, fmt.Errorf("%w: user question context changed", ErrRejected)
			}
			answers = append(answers, answerToCEO(questions[i], answer))
		}
		// An answer alone reads as it always has. Several are one message that
		// lists each in the order he gave them.
		text := answers[0]
		if len(answers) > 1 {
			text = fmt.Sprintf("%d user answers to CEO questions, in the order he gave them.", len(answers))
			for n, answer := range answers {
				text += fmt.Sprintf(" [%d/%d] %s", n+1, len(answers), answer)
			}
		}
		return s.Options.CEO.Send(ctx, a.Generation, text)
	}
	meta, err := state.ReadTaskMeta(s.Store.Home.State, a.TaskID)
	if err != nil {
		return Evaluation{}, err
	}
	if meta.SpawnGen != a.Generation {
		return Evaluation{}, fmt.Errorf("%w: task restarted or was replaced; refresh the board", ErrRejected)
	}
	if record, err := state.ReadLifecycle(s.Store.Home.State, meta.ID); err == nil && record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
		if a.Kind != "evaluate" {
			return Evaluation{}, fmt.Errorf("task is %s", record.Phase)
		}
		return Evaluation{Phase: record.Phase, Reason: record.Reason, Generation: meta.SpawnGen, At: record.Updated}, nil
	}
	if a.Kind == "review" {
		return s.deliverReview(ctx, meta, a)
	}
	head, err := s.Git.Head(ctx, meta.Worktree)
	if err != nil {
		return Evaluation{}, err
	}
	clean, err := s.Git.Clean(ctx, meta.Worktree)
	if err != nil {
		return Evaluation{}, err
	}
	prior := s.Store.Snapshot().Tasks[a.TaskID]
	base := prior.Base
	if prior.Generation != meta.SpawnGen {
		base = ""
	} else if err := s.Git.validateRevision(ctx, meta.Worktree, base); errors.Is(err, errRevisionNotInHistory) {
		base = ""
	} else if err != nil {
		return Evaluation{}, err
	}
	if base == "" {
		base, err = s.Git.base(ctx, meta.Worktree)
		if err != nil && !errors.Is(err, errBaseUnavailable) && !errors.Is(err, errRevisionNotInHistory) {
			return Evaluation{}, err
		}
	}
	result, err := s.branchEvaluation(ctx, meta, head, base, clean)
	if err != nil || meta.Mode != "no-mistakes" || s.Options.Gate == nil {
		return result, err
	}
	parked, problems := s.parkedExtraRuns(ctx, meta)
	result.ParkedRuns = parked
	result.Reason = strings.Join(append([]string{result.Reason}, problems...), "; ")
	return result, nil
}

// branchEvaluation is the task's evaluation from its worktree at head and
// the gate run on that worktree's branch.
func (s *Service) branchEvaluation(ctx context.Context, meta state.TaskMeta, head, base string, isClean bool) (Evaluation, error) {
	result := Evaluation{Phase: "review", Reason: "Task awaits independent review and delivery evidence", Head: head, Base: base}
	if !isClean {
		result.Phase = "working"
		result.Reason = "Worktree has uncommitted changes"
		return result, nil
	}
	if meta.Mode != "no-mistakes" {
		result.Reason = "Manual task mode requires its existing review and delivery evidence"
		return result, nil
	}
	branch, err := s.Git.Branch(ctx, meta.Worktree)
	if errors.Is(err, errDetachedHead) {
		result.Reason = "HEAD is detached; gate evidence requires a branch"
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if s.Options.Gate == nil {
		return result, errors.New("no-mistakes evidence reader is unavailable")
	}
	p, err := s.Options.Gate.Progress(ctx, meta.Project, branch)
	if err != nil {
		result.Reason = err.Error()
		return result, nil
	}
	result.PR = p.PR
	// A run that finished holds no step and waits on no decision: the step
	// that failed it only says how it ended. On 2026-10-21 one cancelled the
	// night before and one that failed on a fetch each held a goblin's card
	// at Blocked over everything the goblin reported since.
	if !p.IsTerminal() {
		if i := slices.IndexFunc(p.Steps, func(step pipeline.ProgressStep) bool {
			return step.Status != "completed" && step.Status != "skipped" && step.Status != "pending"
		}); i >= 0 {
			result.GateStep = p.Steps[i].Name
		}
		for _, step := range p.Steps {
			if !awaitsDecision(step) {
				continue
			}
			result.Phase = "blocked"
			result.Reason = "Pipeline decision required at " + step.Name + "; use goblins pipeline respond"
			result.Decision = parkedRun(branch, p, step)
			version, err := handedBackUnder(meta, step)
			if err != nil {
				return result, err
			}
			if version != 0 {
				result.Phase, result.Decision = "working", nil
				result.Reason = fmt.Sprintf("The gate handed its %s failure back to the goblin, which fixes it under pipeline policy version %d", step.Name, version)
			}
			return result, nil
		}
	}
	if p.Ready(head) {
		if strings.EqualFold(p.PRState, "merged") {
			result.Phase = "merged"
			result.Verified = false
			result.Reason = "PR merged; terminal and landed-content verification are pending"
			if p.TerminalVerified > 0 {
				result.Reason = "PR merged; landed content still requires verification"
			}
			if p.TerminalVerified > 0 && s.Options.VerifyDelivery != nil {
				mainHead, err := s.Options.VerifyDelivery(ctx, meta, base, head, p.PR)
				if err == nil {
					result.Phase = "done"
					result.Verified = true
					result.Reason = "Changed file content verified on main " + mainHead
				} else {
					result.Reason = "PR merged; " + err.Error()
				}
			}
		} else {
			result.Phase = "ready"
			result.Verified = true
			result.Reason = "Review, tests, lint, documentation, push and PR checks verified for this HEAD; merge requires operator authority"
		}
	} else {
		result.Reason = "Pipeline evidence is incomplete or belongs to a different HEAD"
	}
	return result, nil
}

// awaitsDecision says a step of a run that has not ended waits on a
// decision.
func awaitsDecision(step pipeline.ProgressStep) bool {
	return step.Status == "awaiting_approval" || step.Status == "fix_review" || step.Status == "failed"
}

// parkedRun is run p on branch, parked at step since the step last moved. A
// step with no recorded time parked at no known moment, so no report is
// newer than it.
func parkedRun(branch string, p pipeline.Progress, step pipeline.ProgressStep) *ParkedRun {
	run := &ParkedRun{Branch: branch, RunID: p.RunID, Step: step.Name, PR: p.PR}
	if step.MovedAt > 0 {
		run.ParkedAt = time.Unix(step.MovedAt, 0).UTC()
	}
	return run
}

// handedBackUnder is the pipeline policy version under which the gate handed
// step's failure back to the goblin, and zero when it did not. From policy
// version 7 the gate repairs no Test, Lint or CI failure: it is the goblin's
// to fix, not a decision to wait on, by the rule goblins pipeline run reads to
// hand it back, which hands back no step whose findings it cannot read. A
// task spawned with no frozen policy, as outside no-mistakes delivery, has
// none of version 7 to hand anything back.
func handedBackUnder(meta state.TaskMeta, step pipeline.ProgressStep) (int, error) {
	if step.Name != "test" && step.Name != "lint" && step.Name != "ci" {
		return 0, nil
	}
	selection, err := pipeline.LoadSelection(filepath.Join(meta.TaskTmp, "pipeline.json"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("task %s's frozen pipeline policy: %w", meta.ID, err)
	}
	if findings, err := selection.Policy.HandedBackFindings(step.Name, step.Findings); err == nil && len(findings) != 0 {
		return selection.Policy.Version, nil
	}
	return 0, nil
}

// parkedExtraRuns are the gate runs waiting on a decision on the branches the
// task's extra worktrees have checked out, each with its own run's pull
// request, and what kept any of them from being read. They hold no card: on
// 2026-10-28 a run parked the day before on an older branch of a task held
// its card at Blocked under the pull request of another branch, over the
// goblin's newer report (#1677). An extra worktree already gone has no branch
// left to read and is skipped.
func (s *Service) parkedExtraRuns(ctx context.Context, meta state.TaskMeta) (parked []ParkedRun, problems []string) {
	for _, extra := range meta.Extras {
		path, err := fsx.Canonical(extra)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		branch := ""
		if err == nil {
			branch, err = s.Git.Branch(ctx, path)
		}
		if errors.Is(err, errDetachedHead) {
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("extra worktree %s: %v", extra, err))
			continue
		}
		p, err := s.Options.Gate.Progress(ctx, meta.Project, branch)
		if errors.Is(err, pipeline.ErrNoProgress) {
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("gate run on %s: %v", branch, err))
			continue
		}
		i := slices.IndexFunc(p.Steps, awaitsDecision)
		if p.IsTerminal() || i < 0 {
			continue
		}
		version, err := handedBackUnder(meta, p.Steps[i])
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if version == 0 {
			parked = append(parked, *parkedRun(branch, p, p.Steps[i]))
		}
	}
	return parked, problems
}

func (s *Service) validateTerminalControl(ctx context.Context, meta state.TaskMeta) error {
	if meta.Mode == "no-mistakes" {
		if s.Options.Gate == nil {
			return errors.New("cannot verify pipeline custody")
		}
		branch, err := s.Git.Branch(ctx, meta.Worktree)
		// A new task's worktree starts on a detached HEAD, before its goblin
		// makes a branch, and no custody can be read on a branch it does not
		// have. One the gate proves no run of its own works in, and whose
		// HEAD has not moved since it was made, takes typing (#1987).
		if errors.Is(err, errDetachedHead) {
			return s.Options.Gate.CanTypeFreshDetached(ctx, meta.Worktree)
		}
		if err != nil {
			return err
		}
		if err := s.Options.Gate.CanSteer(ctx, meta.Project, meta.Worktree, branch); err != nil {
			return err
		}
	}
	return nil
}

// boardTerminalControl is validateTerminalControl as the board's terminal
// views say it. Its decision stands. A gate's hold reads as one whatever HEAD
// is, and any other refusal on a detached HEAD names the commit and why it is
// held (#1015, #1987).
func (s *Service) boardTerminalControl(ctx context.Context, meta state.TaskMeta) error {
	err := s.validateTerminalControl(ctx, meta)
	if err == nil || ctx.Err() != nil || errors.Is(err, pipeline.ErrCustodyHeld) || errors.Is(err, pipeline.ErrCustodyNotReturned) {
		return err
	}
	if detached, detachedErr := s.Git.Detached(ctx, meta.Worktree); detachedErr != nil || !detached {
		return err
	}
	head, headErr := s.Git.Head(ctx, meta.Worktree)
	if headErr != nil {
		return err
	}
	return fmt.Errorf("HEAD is detached at %s, so typing is held: %w", head[:min(len(head), 12)], err)
}

func (s *Service) previewGit(meta state.TaskMeta) Git {
	preview := s.Git
	prior := s.Store.Snapshot().Tasks[meta.ID]
	if prior.Generation == meta.SpawnGen {
		preview.Base = prior.Base
	}
	return preview
}

type Task struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Branch      string `json:"branch,omitempty"`
	Project     string `json:"project"`
	Harness     string `json:"harness"`
	Backend     string `json:"backend"` // the terminal it runs in: native or herdr
	Model       string `json:"model"`
	RouteLane   string `json:"route_lane,omitempty"`
	RouteReason string `json:"route_reason,omitempty"`
	Account     string `json:"account,omitempty"`
	Effort      string `json:"effort"`
	Mode        string `json:"mode"`
	Generation  string `json:"generation"`
	Session     string `json:"session"`
	// ActionsAt is when the newest of the task's actions last changed, so its
	// Details, which reads them when it opens, reads them again.
	ActionsAt time.Time `json:"actions_at,omitzero"`
	// Waits is what a queued task's row still waits for before the
	// scheduler starts it, for its card's words.
	Waits   []fleet.Blocker `json:"waits,omitempty"`
	Runtime RuntimeEvidence `json:"runtime"`
	// Parent is the goblin a helper works for; empty for every other task.
	Parent string `json:"parent,omitempty"`
	// Machine is the machine that works for this board a task is placed
	// on, which starts it with its own goblins spawn; empty for a task of
	// this PC.
	Machine string `json:"machine,omitempty"`
	// GoblinName and GoblinTitle are the goblin's fun name and title, which
	// the board shows in place of its id.
	GoblinName  string `json:"goblin_name,omitempty"`
	GoblinTitle string `json:"goblin_title,omitempty"`
	// Activity is the task's own latest status line, and Report the kind of
	// its latest report.
	Activity   string `json:"activity"`
	Report     string `json:"report"`
	LastReport string `json:"last_report"`
	// ClosedIssue is the issue a live task's latest report says it closed in
	// place of a pull request, so the board has nothing left to verify of it.
	ClosedIssue string `json:"closed_issue,omitempty"`
	// KeptReport is the report the home keeps for a live local-only task
	// whose latest report is its done, which leaves nothing to verify of it.
	KeptReport string `json:"kept_report,omitempty"`
	// Browser says the goblin's own browser runs, which the board shows on
	// its Screen view, and BrowserInUse that the goblin sent it a command a
	// short time ago, which its card shows as Browser active (#2537).
	Browser      bool `json:"browser,omitempty"`
	BrowserInUse bool `json:"browser_in_use,omitempty"`
	// ServersOn is how many MCP servers the goblin's own session record says
	// loaded, the count on its chat's plug (#3200); absent while the board
	// has not read which servers that session loaded.
	ServersOn *int `json:"servers_on,omitempty"`
	// ReportedAt is when the goblin wrote its latest report, so the board
	// can tell whether it reported since an answer it was given.
	ReportedAt time.Time `json:"reported_at"`
	Handoff    bool      `json:"handoff"`
	RetiredAt  time.Time `json:"retired_at"`
	// Archived marks completed history rather than a live task, Merged that
	// its pull request merged into its base, and Closed that GitHub closed it
	// without merging. HistoryUnavailable says GitHub no longer holds a
	// finished task's pull request, as when a repository was recreated under
	// the same owner and name: the outcome and its link stay as the goblin
	// reported them, and this says why what became of it cannot be read.
	Archived           bool   `json:"archived"`
	Merged             bool   `json:"merged"`
	Closed             bool   `json:"closed"`
	HistoryUnavailable string `json:"history_unavailable,omitempty"`
	// Since is when a live task's session started, or when queued work's
	// brief was written; zero when neither is known.
	Since time.Time `json:"since"`
	// Brief says queued work has its brief, which a Start needs; Starting
	// that its Start runs goblins spawn now or waits its turn, StartError why its
	// last Start failed, and Finished why it never starts again by itself:
	// what says it already finished. Asked says a Start or Resume the
	// Overlord clicked waits its turn behind another start or resume, or for
	// memory or disk. OverlordStart says the start under way is the
	// Overlord's own, which puts the task at the top of In progress, where
	// one the supervisor makes by itself joins the bottom.
	Brief         bool                `json:"brief"`
	Starting      bool                `json:"starting"`
	OverlordStart bool                `json:"overlord_start,omitempty"`
	Asked         bool                `json:"asked,omitempty"`
	StartError    string              `json:"start_error"`
	Finished      string              `json:"finished,omitempty"`
	Lifecycle     *LifecycleStatus    `json:"lifecycle,omitempty"`
	CloudHandoff  *CloudHandoff       `json:"cloud_handoff,omitempty"`
	Teardown      []string            `json:"teardown,omitempty"`
	ActionError   string              `json:"action_error,omitempty"`
	QueueRevision string              `json:"queue_revision,omitempty"`
	Detail        string              `json:"detail,omitempty"`
	PendingEngine *state.EngineChoice `json:"pending_engine,omitempty"`
	HarnessUpdate *HarnessUpdate      `json:"harness_update,omitempty"`
	Switching     bool                `json:"switching,omitempty"`
	Notes         []string            `json:"notes,omitempty"`
	Progress      *WorkProgress       `json:"progress,omitempty"`
	// Priority is a queued task's backlog priority; production-defect starts
	// it ahead of the rest, and the board says it jumped the order.
	Priority string `json:"priority,omitempty"`
	// Ticket is the task's issue in a repository other people work in, and
	// Overlaps their open work in a live goblin's area, as its last overlap
	// read found it.
	Ticket   *TaskTicket `json:"ticket,omitempty"`
	Overlaps []Overlap   `json:"overlaps,omitempty"`
	// HostedChecks is what its pull request's hosted checks said at the last
	// CI poll, and LocalChecks its change's newest goblins gate test run.
	HostedChecks *HostedChecks `json:"hosted_checks,omitempty"`
	LocalChecks  *LocalChecks  `json:"local_checks,omitempty"`
	// Deployment is how the deploy of its merged pull request stands, apart
	// from its checks.
	Deployment *Deployment `json:"deployment,omitempty"`
	// Comeback is where a live goblin the last restart ended is in coming
	// back: waiting for its turn, or stopped with the reason.
	Comeback *state.ComebackEntry `json:"comeback,omitempty"`
	// Tree is what a live goblin has running under it: its sub-agents,
	// background shells and monitors, its jobs of processes with their
	// memory, and its gate run.
	Tree *fleettree.Tree `json:"tree,omitempty"`
	// isBackAtWork marks a live goblin whose turn runs on a prompt it took
	// after its latest done report, which no merge completes.
	isBackAtWork bool
	// parkedBeforeReport are its ParkedRuns that parked before the goblin's
	// newest report, which tellParkedRuns wakes the CEO to.
	parkedBeforeReport []ParkedRun
	Evaluation
}

type Snapshot struct {
	Example    bool            `json:"example"`
	Instance   string          `json:"instance"`
	Revision   uint64          `json:"revision"`
	Started    time.Time       `json:"started"`
	At         time.Time       `json:"at"`
	Reconciled time.Time       `json:"reconciled"`
	Healthy    bool            `json:"healthy"`
	Error      string          `json:"error"`
	Inbox      int             `json:"inbox"`
	Tasks      []Task          `json:"tasks"`
	Sessions   []Session       `json:"sessions"`
	Retired    []string        `json:"retired"`
	Actions    []Action        `json:"actions"`
	Decisions  []wake.Record   `json:"decisions"`
	Issues     []string        `json:"issues"`
	Questions  []Question      `json:"questions"`
	Activity   []BoardActivity `json:"activity"`
	Reviews    []Review        `json:"reviews"`
	Runs       []Run           `json:"runs"`
	// Credentials are the credential requests: names, never a value.
	Credentials    []CredentialRequest `json:"credentials"`
	BrowserSignIns []BrowserSignIn     `json:"browser_signins"`
	Shipped        []Shipped           `json:"shipped"`
	// HistoryCount is how many closed items the board's History lists; it
	// reads them when it opens.
	HistoryCount int `json:"history_count"`

	// Attention is the Overlord's order of the live goblins, top first; a
	// goblin it does not name has not been placed.
	Attention []string `json:"attention"`
	// Registration says why the board cannot reach the primary CEO, with
	// the fix, and is empty while it can.
	Registration string `json:"registration"`
	// Build names the board bundle this supervisor serves, so a tab loaded
	// from an older one can tell the board was updated.
	Build string `json:"build,omitempty"`
	// CEORuns says a CEO is registered and running or starting in its native
	// terminal.
	CEORuns bool `json:"ceo_runs"`
	// CEOConfigured says the home has a valid saved harness, even when no
	// CEO has registered yet or its last start failed.
	CEOConfigured bool `json:"ceo_configured"`
	// waitCycles are the circles the goblins' standing waits on one another
	// close, which tellWaitCycles names to the CEO.
	waitCycles [][]string
	// CEOStarting says native terminal ceo is up for a CEO not registered
	// yet; the board opens that terminal for whatever it asks there, and no
	// registration problem is shown while it lasts.
	CEOStarting bool `json:"ceo_starting"`
	// CEOClosed says the home's CEO registered and has since ended, with no
	// terminal up for a new one. The board then shows no first-run page and
	// no registration problem: it says the CEO is closed and offers Reopen.
	CEOClosed bool `json:"ceo_closed"`
	// CEOOpening says a start of the CEO is under way while none runs yet:
	// the comeback's after a restart, or one that holds the CEO's launch
	// lock, as Reopen, the desktop window and goblins do. The board then
	// says the CEO is coming back and offers no Reopen, which would only
	// wait for that start (#3207).
	CEOOpening bool `json:"ceo_opening"`
	// CEOTerminal names the native terminal the board shows the CEO in (see
	// ceoState), and is empty while the CEO runs in Herdr or not at all.
	CEOTerminal string `json:"ceo_terminal"`
	// CEOTerminalSince is when the host of that terminal started, so a view
	// of a CEO whose terminal was replaced, as a restart replaces it, is
	// opened again on the new host.
	CEOTerminalSince time.Time `json:"ceo_terminal_since,omitzero"`
	// CEOHarness names the harness the registered CEO runs, such as claude or
	// codex, for the mark beside the CEO on the board; it is empty while no
	// CEO is registered.
	CEOHarness string     `json:"ceo_harness"`
	CEOEngine  *CEOEngine `json:"ceo_engine,omitempty"`
	// CEOSession is the session of the registered CEO, as Sessions keys it,
	// which every surface reads the CEO's status from, and empty while no
	// CEO is registered or its registration names no session: an older CEO's
	// session, ended or not, never stands in for the CEO that runs.
	CEOSession string `json:"ceo_session,omitempty"`
	// CEOServersOn is the CEO's own count of the MCP servers its session
	// record says loaded, as a task's ServersOn is its goblin's.
	CEOServersOn *int `json:"ceo_servers_on,omitempty"`
	// CEOConversationLeft names the conversation the CEO could not resume
	// when it last came back, and is empty when it came back on its own.
	CEOConversationLeft string `json:"ceo_conversation_left"`
	// CEOUpdate is an update of the harness the CEO runs, installed since it
	// started, for the Update button on its header; absent while none waits.
	CEOUpdate *CEOUpdate `json:"ceo_update,omitempty"`
	// UpdateChecks is what the board knows of each harness's own update
	// check, by harness, for a session's notice of a failed update; absent
	// while it knows of none.
	UpdateChecks map[string]UpdateCheck `json:"update_checks,omitempty"`
	// Comeback is what the supervisor brings back after the last restart or
	// sign-out, for the board's line; absent when it brings nothing back.
	Comeback *state.Comeback `json:"comeback,omitempty"`
	// Crossing is the home's move to goblins' names that an update or an
	// install made, for the board's notice; absent for a home that made none.
	Crossing *CrossingView `json:"crossing,omitempty"`
	// StartAtLogin is whether Windows starts this home at login, absent on a
	// board that cannot change it.
	StartAtLogin *StartAtLoginView `json:"start_at_login,omitempty"`
	// DevDrive is the Dev Drive setting, absent on a board without it.
	DevDrive *DevDriveView `json:"dev_drive,omitempty"`
	// Memory is the machine's free memory for the Tasks meter, absent on a
	// board that cannot start goblins or cannot read it.
	Memory *Memory `json:"memory,omitempty"`
	// PCRestart is the restart of the PC the Overlord's Restart PC began,
	// absent when none runs or stopped short.
	PCRestart *PCRestart `json:"pc_restart,omitempty"`
	// Quit is the quit the Overlord began, and Quittable says this board
	// owns a fleet it can quit.
	Quit      *Quit `json:"quit,omitempty"`
	Quittable bool  `json:"quittable,omitempty"`
	// Scheduling is what the scheduler started, resumed or found waiting at
	// its last reading with memory free, for the meter's line; absent while
	// memory is short or nothing schedules.
	Scheduling *Scheduling `json:"scheduling,omitempty"`
	// Disk is the free space of the home's drive for the meter beside
	// memory, absent on a board that cannot read it.
	Disk *Disk `json:"disk,omitempty"`
	// Processors is how free the machine's performance cores are for the
	// meter beside disk, absent on a board that cannot read them.
	Processors *Processors `json:"processors,omitempty"`
	// GPU is the machine's graphics adapters and how much of each one's own
	// memory is in use, for the meter beside the processors, absent on a
	// board that cannot read them.
	GPU *GPU `json:"gpu,omitempty"`
	// Resources is the watch of the machine at its latest sample, whose
	// measures past their lines the board shows at once; absent on a board
	// that keeps no watch or before its first sample.
	Resources *ResourceWatch `json:"resources,omitempty"`
	// CIUsual is how long each repository's CI runs and deploys usually
	// take, which a card paused on one names.
	CIUsual       []CIUsual           `json:"ci_usual,omitempty"`
	Subscriptions []SubscriptionUsage `json:"subscriptions"`
	// KeySpend is the spend of the API key a harness bills by rather than by
	// a subscription window, as OpenRouter does for Pi.
	KeySpend     []KeySpend              `json:"key_spend"`
	ActionsSpend *actionsbilling.Reading `json:"actions_spend,omitempty"`
	// AFK is AFK mode, the Overlord's switch for running the fleet while he
	// is away, as the board shows it.
	AFK AFKView `json:"afk"`
	// ScheduledAsks are the rules goblins schedule keeps, each with its next
	// run and its last.
	ScheduledAsks []ScheduledAsk `json:"scheduled_asks,omitempty"`
	// Projects names each live GitHub project's repository on the board and
	// the people active there.
	Projects []ProjectPeople `json:"projects"`
	// Release is a newer published release of Code Goblins, or any on a
	// board built from a clone, for the board's banner.
	Release *ReleaseView `json:"release,omitempty"`
	// MergeTrains are the merge trains running, and those that finished in
	// the last hours, newest first, each a card with its pull requests and
	// the trains before it that it took on.
	MergeTrains []MergeTrainView `json:"merge_trains"`
	// CEOJobs are the CEO's long commands running as jobs, and those that
	// ended in the last day, newest first.
	CEOJobs []ceojob.Job `json:"ceo_jobs"`
}

// setItems makes items the snapshot's Command Center items.
func (snapshot *Snapshot) setItems(items Items) {
	snapshot.BrowserSignIns, snapshot.Shipped = items.BrowserSignIns, items.Shipped
	snapshot.Questions, snapshot.Reviews, snapshot.Runs, snapshot.Credentials, snapshot.Actions = items.Questions, items.Reviews, items.Runs, items.Credentials, items.Actions
	snapshot.HistoryCount = items.HistoryCount
}

func (s *Service) Snapshot() (Snapshot, error) {
	// The build reads the folders of task records whole, once, to learn
	// which of their files changed.
	directory := s.Store.Home.State
	defer s.reads.begin(directory, filepath.Dir(state.LifecyclePath(directory, "task")), filepath.Dir(monitor.ObservationPath(directory, "task")), filepath.Dir(state.ConversationPath(directory, "task")))()
	d := s.Store.Snapshot()
	s.mu.Lock()
	out := Snapshot{Example: s.Options.Example, Instance: s.Instance, Revision: s.revision, Started: s.Started, At: time.Now().UTC(), Reconciled: s.reconciled, Error: s.lastError, Tasks: []Task{}, Attention: []string{}, Sessions: []Session{}, Retired: d.Retired, Actions: d.Actions, Issues: d.Issues}
	progress, sameAreas, hostedChecks, localReports, deploys, trees := maps.Clone(s.workProgress), maps.Clone(s.sameArea), maps.Clone(s.hostedChecks), maps.Clone(s.localReports), maps.Clone(s.deploys), maps.Clone(s.trees)
	out.Release = s.release
	out.Scheduling = s.scheduling
	out.Resources = s.resources.latest()
	poolGrowth := s.poolGrowth
	connectors := s.connectionSnapshots
	if s.localReadErr != nil {
		out.Issues = append(slices.Clone(out.Issues), s.localReadErr.Error())
	}
	out.CIUsual = usualCIDurations(s.ciDurations)
	out.MergeTrains = append([]MergeTrainView{}, s.trains...)
	out.CEOJobs = append([]ceojob.Job{}, s.ceoJobs...)
	if s.ceoJobsErr != nil {
		out.Issues = append(slices.Clone(out.Issues), s.ceoJobsErr.Error())
	}
	if s.progressReadErr != nil {
		out.Issues = append(slices.Clone(out.Issues), s.progressReadErr.Error())
	}
	out.ScheduledAsks = s.scheduledAsks
	if s.scheduledAsksErr != nil {
		out.Issues = append(slices.Clone(out.Issues), s.scheduledAsksErr.Error())
	}
	history := append([]Task(nil), s.history...)
	checked, checkedIdentity := s.registration, s.registrationIdentity
	for i := range d.Activity {
		if d.Activity[i].CEOIdentity != "" {
			d.Activity[i].Live = d.Activity[i].CEOIdentity == s.presentationIdentity && out.At.Sub(s.presentationChecked) < 2*time.Minute
		}
	}
	s.mu.Unlock()
	var taskTickets map[string]TaskTicket
	out.Projects = []ProjectPeople{}
	if s.tickets != nil {
		out.Issues = append(slices.Clone(out.Issues), s.tickets.Issues()...)
		taskTickets, out.Projects = s.tickets.Shown()
	}
	ceo := readCEOState(s.Store.Home.State)
	out.CEOTerminal, out.CEORuns, out.CEOStarting, out.CEOClosed, out.CEOHarness, out.CEOSession = ceo.terminal, ceo.registered || ceo.starting, ceo.starting, ceo.closed, ceo.harness, ceo.session
	s.starts.Lock()
	out.CEOOpening = !out.CEORuns && s.isCEOComingBack
	s.starts.Unlock()
	if !out.CEORuns && !out.CEOOpening {
		// A start holds the CEO's launch lock only while it runs, so a stat,
		// which opens no file, spares nearly every snapshot reading the lock.
		if _, err := os.Stat(filepath.Join(s.Store.Home.State, CEOLaunchLock)); err == nil {
			launcher, err := lock.ReadNamed(s.Store.Home.State, CEOLaunchLock)
			out.CEOOpening = err == nil && launcher.VerifiedAlive()
		}
	}
	if engine, err := s.ceoEngine(); err == nil {
		out.CEOEngine = &engine
	} else if !errors.Is(err, os.ErrNotExist) {
		out.Issues = append(out.Issues, "CEO engine selection: "+err.Error())
	}
	if firstRun := s.Options.FirstRun; firstRun != nil && firstRun.SavedAgent != nil {
		out.CEOConfigured = firstRun.SavedAgent() != ""
	}
	out.CEOTerminalSince = ceo.since
	out.CEOConversationLeft = s.ceoConversationLeft()
	if ceo.registered {
		out.CEOUpdate = s.ceoUpdateView(ceo.since)
	}
	out.UpdateChecks = s.updateCheckView()
	out.Comeback = s.comebackView()
	out.Crossing = s.crossingView()
	out.PCRestart = s.pcRestartView()
	out.Quit = s.quitView()
	out.Quittable = s.Options.Fleet != nil && !s.Options.Example
	if view, issue := s.startAtLoginView(); issue != "" {
		out.Issues = append(slices.Clone(out.Issues), issue)
	} else {
		out.StartAtLogin = view
	}
	out.DevDrive = s.devDriveViewNow()
	// The registration problem comes from the same read as the rest, so the
	// board never shows a running CEO beside the problem of one it replaced.
	// What the recovery cycle found is added only for the registration it
	// examined.
	if s.Options.CEO != nil {
		out.Registration = ceo.problem
		if ceo.registered && ceo.problem == "" && ceo.identity == checkedIdentity {
			out.Registration = checked
		}
	}
	out.setItems(recentItems(boardItems(d), out.At))
	// The board plays a message or a start for ten seconds after it happened
	// and shows a presentation while it runs, so the snapshot carries those
	// and the last minute alone: the newest 128 the store keeps were 43 KB of
	// every board's first snapshot (#1611).
	out.Activity = slices.DeleteFunc(slices.Clone(d.Activity), func(event BoardActivity) bool {
		return out.At.Sub(event.At) >= time.Minute && !(event.State == "active" && event.Until.After(out.At))
	})
	// A log of AFK mode that could not be read is said where the board says
	// the supervisor's other troubles, unless one is already there.
	var afkErr error
	if out.AFK, afkErr = s.afkView(d); afkErr != nil && out.Error == "" {
		out.Error = bounded(afkErr.Error(), 1000)
	}
	out.Healthy = supervise.WatcherHealthy(s.Store.Home.State, 30*time.Second)
	for _, node := range d.Sessions {
		if node.Role == "goblin" && d.TaskSessions[node.TaskID] == node.ID {
			if meta, err := s.taskMeta(node.TaskID); err == nil {
				node.Runtime = s.runtimeEvidence(meta, node, out.At)
				if record, err := s.lifecycle(meta.ID); err == nil && record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
					node.Phase = record.Phase
				}
			}
		}
		// A harness that died while it compacted never reported the end, so a
		// goblin's compaction reads only while its terminal is up. The board
		// reads the CEO's from its live session alone.
		if node.IsCompacting && node.Role != "ceo" {
			node.IsCompacting = NativeTerminalRuns(s.Store.Home.State, node.TaskID)
		}
		out.Sessions = append(out.Sessions, node)
	}
	// The sessions are listed by id, so one that reports keeps its place: they
	// were listed oldest update first, and each report moved its session to
	// the end, so a board was sent every id again whenever one moved (#1611).
	// Whoever wants the newest asks for it by its update.
	slices.SortFunc(out.Sessions, func(one, other Session) int { return strings.Compare(one.ID, other.ID) })
	var err error
	out.Decisions, err = wake.Pending(s.Store.Home.State)
	if err != nil {
		return out, err
	}
	entries, err := os.ReadDir(s.Store.Home.State)
	if err != nil {
		return out, err
	}
	// The sessions the ledger holds no start for, which the tasks below name
	// from the conversations the board's own reads of the harnesses kept.
	var keptSessions []Session
	untitled := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".meta")
		meta, err := s.taskMeta(id)
		if err != nil {
			continue
		}
		evaluation := d.Tasks[id]
		node, linked := d.Sessions[d.TaskSessions[id]]
		// A session of an earlier generation is no evidence of this one: a
		// goblin switched off Pi, the one harness whose native hooks a home
		// may have installed alone, onto one that reports none still named
		// its Pi session, and its card read no evidence at all.
		if linked && node.Generation != meta.SpawnGen {
			node, linked = Session{}, false
		}
		// The session the board names for this goblin: its ledger's, else the
		// conversation the board's own read of the running harness proved and
		// kept. Without the second a pi goblin, whose start its ledger never
		// took here, is named by no session at all, and Modern Chat, the
		// family tree and its panel have nothing to attach to.
		named, hasNamed := namedSession(d, s.keptConversation, meta)
		if !linked && hasNamed {
			named.Runtime = s.runtimeEvidence(meta, named, out.At)
			keptSessions = append(keptSessions, named)
		}
		runtime := s.runtimeEvidence(meta, node, out.At)
		if evaluation.Generation != meta.SpawnGen {
			evaluation = Evaluation{}
		}
		lines, _ := s.statusTail(id)
		spawned := spawnTime(meta.SpawnGen)
		standingAt, standing := standingReport(lines, spawned)
		// A decision the gate waits on holds the card only while the goblin
		// has reported nothing since the run parked. On 2026-10-28 a run
		// parked the day before on a branch the goblin had left held its card
		// at Blocked over its newer wait on CI (#1677): such a run is an item
		// of its own, which the CEO is woken to, and the report says what the
		// goblin does.
		if decision := evaluation.Decision; decision != nil && !decision.ParkedAt.IsZero() && decision.ParkedAt.Before(standingAt) {
			evaluation.ParkedRuns = append(slices.Clone(evaluation.ParkedRuns), *decision)
			evaluation.Decision, evaluation.GateStep = nil, ""
			evaluation.Phase, evaluation.Reason = "review", "Gate run "+decision.RunID+" on "+decision.Branch+" waits on a decision at "+decision.Step+" since before the goblin's newest report"
		}
		var parkedBeforeReport []ParkedRun
		for _, run := range evaluation.ParkedRuns {
			if !run.ParkedAt.IsZero() && run.ParkedAt.Before(standingAt) {
				parkedBeforeReport = append(parkedBeforeReport, run)
			}
		}
		isGateHeld := evaluation.GateStep != "" || evaluation.Phase == "blocked" || evaluation.Phase == "failed" || evaluation.Phase == "ready" || evaluation.Phase == "merged" || evaluation.Phase == "done"
		reportedAt, report := latestReport(lines, spawned)
		decisions := out.Decisions
		if !spawned.IsZero() || supersedesQuestion(report) {
			decisions = slices.DeleteFunc(slices.Clone(out.Decisions), func(r wake.Record) bool {
				return r.Key == id && (r.Time.Before(spawned.Truncate(time.Second)) || supersedesQuestion(report) && !r.Time.Truncate(time.Second).After(reportedAt))
			})
		}
		if !linked && !isGateHeld {
			evaluation = fleetEvaluation(evaluation, meta, runtime, decisions)
		}
		if linked && !isGateHeld && (node.Phase == "active" || node.Phase == "started") && node.UpdatedAt.After(evaluation.At) {
			if runtime.working() {
				evaluation.Phase, evaluation.Reason, evaluation.At = "working", "Native activity and runtime evidence agree", node.UpdatedAt
			} else {
				evaluation.Phase, evaluation.Reason, evaluation.At = "unavailable", runtime.Reason+"; independent task evaluation is pending", runtime.At
			}
			evaluation.WaitingOn = ""
		}
		if evaluation.Phase == "" {
			evaluation = Evaluation{Phase: "review", Reason: "Session settled; evaluation is queued", At: node.UpdatedAt}
		}
		// A goblin whose turn runs on a prompt it took after its latest report
		// is at work on something that report does not say: a wait it
		// reported, or a delivery it finished, no longer describes it. Two
		// goblins sent new work each read Waiting on the other on 2026-10-16,
		// and a delivered goblin resumed to look for more work stayed in
		// Completed. Its native hooks prove the prompt.
		isInTurn := linked && (node.Phase == "active" || node.Phase == "started")
		isAtWork := isInTurn && node.PromptAt.Truncate(time.Second).After(reportedAt)
		// A delivery is undone only by a prompt taken after it, which the
		// goblin's own newer reports then describe, a working one included.
		isBackAtWork := isInTurn && node.PromptAt.Truncate(time.Second).After(deliveredAt(lines, spawned))
		if isBackAtWork && evaluation.Phase == "done" {
			evaluation.Phase, evaluation.Reason = "working", "At work again after its delivery"
			isGateHeld = evaluation.GateStep != ""
		}
		// A goblin's own newer report says what it is doing, unless a question
		// or the gate holds it or its work already merged. A question asked
		// beside a dependency wait replaces no such wait.
		phase, reason, target, isReported := reportedProgress(s.statusTail, id, d.Reviews, standingAt, standing)
		if isReported && phase == "waiting" && isAtWork {
			isReported = false
		}
		if isReported && !isGateHeld {
			evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = phase, reason, target
		}
		// A question or a failure the goblin reported is its state until the
		// goblin takes a prompt after it, as an answer that reached it, a
		// steer or an instruction an Enter submitted, and a failure also
		// while its terminal shows its harness at work since. An answer on
		// record or an acknowledgement resumes nothing, a hold its own turn
		// is still finishing stays a hold, and the line stays in the goblin's
		// history. A standing dependency wait still survives a question asked
		// beside it.
		kind := reportKind(report)
		isPastReport := linked && node.PromptAt.Truncate(time.Second).After(reportedAt) || kind == "failed" && runtime.working() && !runtime.At.Before(reportedAt)
		if !isGateHeld && (kind == "blocked" || kind == "failed") && !(isReported && phase == "waiting") && !isPastReport {
			evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = kind, strings.TrimPrefix(report, kind+": "), ""
		}
		if !isGateHeld && (evaluation.Phase == "working" || evaluation.Phase == "review") && !runtime.At.Before(standingAt) {
			if runtime.State == string(monitor.HealthIdle) || runtime.State == string(monitor.HealthParked) {
				evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = "idle", runtime.Reason, ""
			} else if runtime.State == "unavailable" {
				evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = "unavailable", runtime.Reason, ""
			} else if runtime.working() && evaluation.Phase == "review" {
				evaluation.Phase, evaluation.Reason = "working", runtime.Reason
			}
		}
		activity, pr := statusActivity(lines, spawned)
		lastReport, lastReportedAt, _ := taskSessionSummary(lines, spawned)
		// A helper hands completed work to its parent without a PR or gate, a
		// task a decision ruled finished closes its issue without either, and
		// a local-only task keeps its report in place of both.
		// Its idle terminal does not turn that handoff into a request for input,
		// and a line that is no report, such as a reap or a supersede, leaves
		// the handoff its latest report made standing.
		if (meta.Parent != "" || state.DoneClosed(lastReport) != "" || state.DoneReport(lastReport) != "") && reportKind(lastReport) == "done" && !isGateHeld && !(linked && node.PromptAt.Truncate(time.Second).After(lastReportedAt)) && !runtime.working() {
			evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = "done", strings.TrimPrefix(lastReport, "done: "), ""
		}
		if verb, detail, ok := waitingQuestion(decisions, id); ok {
			evaluation.Phase, evaluation.Reason, evaluation.WaitingOn = verb, "Waiting on the CEO: "+detail, ""
			activity = detail
		}
		// A card a gate decision holds names that run's pull request, or none.
		if evaluation.PR == "" && evaluation.Decision == nil {
			evaluation.PR = pr
		}
		title := meta.Title
		if title == "" {
			title = id
			untitled[id] = true
		}
		out.Tasks = append(out.Tasks, Task{ID: id, Title: title, GoblinName: meta.GoblinName, GoblinTitle: meta.GoblinTitle, Parent: meta.Parent, Project: filepath.Base(meta.Project), Harness: meta.Harness, Backend: meta.Backend, Model: meta.Model, Effort: meta.Effort, RouteLane: meta.RouteLane, RouteReason: meta.RouteReason, Account: meta.Account, Mode: meta.Mode, Generation: meta.SpawnGen, Session: named.ID, Runtime: runtime, Activity: activity, LastReport: lastReport, ClosedIssue: state.DoneClosed(lastReport), KeptReport: state.DoneReport(lastReport), ReportedAt: lastReportedAt, Since: s.sessionStarted(meta), Report: reportKind(report), isBackAtWork: isBackAtWork, parkedBeforeReport: parkedBeforeReport, Evaluation: evaluation, Browser: s.screens.isRunning(id, meta.SpawnGen), BrowserInUse: s.screens.isInUse(id, meta.SpawnGen)})
		if len(out.Tasks) >= maxSessions {
			break
		}
	}
	// The goblins in progress run in the Overlord's attention order, and any
	// he has not placed follow it.
	if attention, err := fleet.ReadAttention(s.Store.Home); err != nil {
		out.Issues = append(slices.Clone(out.Issues), "The In progress order cannot be read: "+err.Error())
	} else {
		fleet.SortByAttention(out.Tasks, attention, func(task Task) string { return task.ID })
		out.Attention = slices.DeleteFunc(attention, func(id string) bool {
			return !slices.ContainsFunc(out.Tasks, func(task Task) bool { return task.ID == id })
		})
	}
	backlog, err := s.backlog()
	if err != nil {
		return out, err
	}
	unreadable := map[string]string{}
	for _, row := range backlog.Queued {
		if !row.Structured {
			continue
		}
		found := false
		for i := range out.Tasks {
			if out.Tasks[i].ID == row.ID {
				if untitled[row.ID] {
					out.Tasks[i].Title = row.Title
				}
				found = true
				break
			}
		}
		if !found && len(out.Tasks) < maxSessions {
			if _, err := s.queuedTask(row.ID); errors.Is(err, fleet.ErrNotQueued) {
				continue
			} else if err != nil {
				unreadable[row.ID] = "The queued task " + row.ID + " cannot be read: " + err.Error()
				out.Issues = append(slices.Clone(out.Issues), unreadable[row.ID])
			}
			out.Tasks = append(out.Tasks, Task{ID: row.ID, Title: row.Title, Project: row.Repo, Since: s.created(filepath.Join(s.Store.Home.Data, row.ID, "brief.md")), Evaluation: Evaluation{Phase: "queued", Reason: row.BlockedReason}})
		}
	}
	for _, brief := range queuedBriefs(s.Store.Home, briefReader{s.reads.look, s.briefProject}) {
		if _, err := s.queuedTask(brief.ID); errors.Is(err, fleet.ErrNotQueued) {
			continue
		}
		if len(out.Tasks) < maxSessions && !slices.ContainsFunc(out.Tasks, func(t Task) bool { return t.ID == brief.ID }) {
			out.Tasks = append(out.Tasks, brief)
		}
	}
	// Every row that could be read shows, beside the issue naming what could
	// not, so one unreadable cloud record takes no other task off the board.
	placed, err := s.placedTasks(out.At)
	if err != nil {
		out.Issues = append(slices.Clone(out.Issues), "Some tasks placed on other machines or at cloud places cannot be read: "+strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	for _, task := range placed {
		if len(out.Tasks) < maxSessions && !slices.ContainsFunc(out.Tasks, func(t Task) bool { return t.ID == task.ID }) {
			out.Tasks = append(out.Tasks, task)
		}
	}
	if err := s.nameQueued(out.Tasks); err != nil {
		out.Issues = append(slices.Clone(out.Issues), "Queued goblins are not named: "+err.Error())
	}
	s.starts.Lock()
	starting, overlordStart := s.starting, s.overlordStart
	startErrors, changing, changeErrors := maps.Clone(s.startErrors), maps.Clone(s.changing), maps.Clone(s.changeErrors)
	engineFrom, pausing := maps.Clone(s.engineFrom), maps.Clone(s.pausing)
	asked := map[string]string{}
	for _, change := range s.asked {
		asked[change.task] = "start"
		if change.isResume() {
			asked[change.task] = "resume"
		}
	}
	s.starts.Unlock()
	finished := readFinishedWork(s.Store.Home, history)
	for i := range out.Tasks {
		task := &out.Tasks[i]
		task.Starting = task.ID == starting || asked[task.ID] == "start"
		task.OverlordStart = task.ID == starting && task.ID == overlordStart
		task.Asked = asked[task.ID] != ""
		if task.Phase == "queued" {
			if queued, err := s.queuedTask(task.ID); err == nil {
				task.QueueRevision, task.Detail, task.Priority = queued.Revision, queued.Detail, queued.Row.Priority
				brief := filepath.Join(s.Store.Home.Data, task.ID, "brief.md")
				named, _ := kept(&s.reads, "brief-settings", []string{brief}, func() (map[string]string, error) { return briefSettings(brief), nil })
				settings := queuedEngine(queued.Row, named)
				task.Harness, task.Model, task.Effort, task.Mode = settings.harness, settings.model, settings.effort, settings.mode
				if queued.IsBriefOnly {
					task.Title = queued.Row.Title
				}
			}
			for _, record := range out.Decisions {
				if record.Key == task.ID && strings.HasPrefix(record.Detail, "task note: ") {
					task.Notes = append(task.Notes, strings.TrimPrefix(record.Detail, "task note: "))
				}
			}
			_, briefErr := s.reads.look(filepath.Join(s.Store.Home.Data, task.ID, "brief.md"))
			task.Brief = briefErr == nil
			task.StartError = cmp.Or(startErrors[task.ID], unreadable[task.ID])
			task.Finished = s.finishedCard(finished, task.ID)
		}
		record, lifecycleErr := s.lifecycle(task.ID)
		isCurrent := record.Generation == task.Generation || record.Generation == "queued" && task.Phase == "queued" && record.Phase == "stopping"
		if lifecycleErr == nil && !isCurrent && record.Action == "resume" && (record.Phase == "resuming" || record.Phase == "failed") {
			meta, err := s.taskMeta(task.ID)
			isCurrent = err == nil && meta.SpawnGen == task.Generation && meta.ResumeOperation == record.Operation
		}
		if lifecycleErr == nil {
			task.Teardown = record.TeardownLabels()
		}
		if lifecycleErr == nil && isCurrent && (record.Phase != "running" || len(record.Teardown) > 0) {
			task.Lifecycle = lifecycleStatus(record)
			if record.Phase == "paused" && record.Pause != nil && record.Pause.Reason == "handoff" {
				if meta, err := s.taskMeta(task.ID); err == nil {
					if handed, isHandedOff, err := handoff.HandedOff(s.Store.Home.State, meta); err == nil && isHandedOff {
						owner, name := pullRequestRepository(handed.PullRequest)
						task.CloudHandoff = &CloudHandoff{PullRequest: handed.PullRequest, Prompt: handoff.Prompt(owner+"/"+name, handed.PullRequest), Cloud: handed.Cloud}
					}
				}
			}
			if record.SuppressesMonitoring(s.Store.Home.State) {
				task.Phase, task.Reason, task.At = record.Phase, record.Reason, record.Updated
				if record.Pause != nil && record.Phase == "paused" {
					task.Reason = record.Pause.Description()
				}
				task.Activity = task.Reason
			}
			if record.Phase == "stopped" {
				task.Archived = true
			}
			// A pause that failed while its goblin ran took effect once its
			// terminal ended: the goblin is paused, waiting in Tasks
			// (the Overlord, 2026-10-08, of Shirley's card).
			if pauseTookHold(s.Store.Home.State, task.Backend, record) {
				task.Phase, task.Reason, task.At = "paused", record.Reason, record.Updated
				if record.Pause != nil {
					task.Reason = record.Pause.Description()
				}
				task.Activity = task.Reason
				task.Lifecycle.Phase = "paused"
			}
		}
		choice, err := kept(&s.reads, "engine-choice", []string{filepath.Join(s.Store.Home.State, "engine", task.ID+".json")}, func() (state.EngineChoice, error) { return state.ReadEngineChoice(s.Store.Home.State, task.ID) })
		if err == nil && choice.Generation == task.Generation {
			task.PendingEngine = &choice
		}
		task.HarnessUpdate = s.goblinUpdate(task.ID, task.Generation)
		if failure, ok := changeErrors[task.ID]; ok && failure.Generation == task.Generation && (lifecycleErr != nil || failure.Operation == record.Operation && failure.Updated.Equal(record.Updated)) {
			task.ActionError = failure.Message
		}
		if out.Comeback != nil {
			if index := slices.IndexFunc(out.Comeback.Goblins, func(entry state.ComebackEntry) bool {
				return entry.ID == task.ID && entry.Generation == task.Generation && entry.State != state.ComebackBack
			}); index >= 0 {
				task.Comeback = &out.Comeback.Goblins[index]
				if task.Comeback.State == state.ComebackStopped {
					task.ActionError = "Did not come back after the restart: " + strings.TrimRight(task.Comeback.Reason, ". ") + ". The CEO was told."
				}
			}
		}
		if asked[task.ID] == "resume" {
			task.Phase = "resuming"
		}
		if action := changing[task.ID]; action != "" {
			if action == "switch" {
				task.Switching = true
				prior := engineFrom[task.ID]
				task.Harness, task.Model, task.Effort = prior.Harness, prior.Model, prior.Effort
			} else if pause, isPausing := pausing[task.ID]; action == "pause" && task.Phase == "paused" && task.Lifecycle != nil && isPausing {
				// A paused goblin paused again only takes its new condition,
				// so it reads paused with that condition throughout.
				shown := *task.Lifecycle
				shown.Pause = &pause
				task.Lifecycle = &shown
			} else if action != "pause" || task.Phase != "paused" {
				task.Phase = map[string]string{"pause": "pausing", "handoff": "pausing", "resume": "resuming", "stop": "stopping"}[action]
			}
		}
	}
	// A circle of waits counts only goblins still waiting once their pauses
	// and stops are read: a stopped goblin's last wait waits on nothing.
	out.waitCycles = breakWaitCycles(out.Tasks)
	for i := range out.Tasks {
		task := &out.Tasks[i]
		if progress, exists := progress[task.ID]; exists && progress.Generation == task.Generation {
			progress.Seconds = max(0, int64(out.At.Sub(progress.At)/time.Second))
			task.Progress = &progress
		}
		if area, exists := sameAreas[task.ID]; exists && area.Generation == task.Generation && !task.Archived {
			task.Overlaps = area.Overlaps
		}
		if hosted, exists := hostedChecks[task.PR]; exists && task.PR != "" && !task.Archived {
			task.HostedChecks = &hosted
		}
		if report, found := newestRun(localReports[task.Project], *task); found && !task.Archived {
			task.LocalChecks = localChecks(report)
		}
		if tree, exists := trees[task.ID]; exists && tree.Generation == task.Generation && !task.Archived {
			task.Tree = &tree
		}
	}
	if dispatch := s.Options.Dispatch; dispatch != nil {
		// The readings shared with the meter beat go by the time they are
		// read, not out.At, when the build began: a build can take seconds,
		// and a beat that read meanwhile would look like a clock set back.
		memory, err := s.steadyMemory.read(time.Now().UTC(), liveBeat, dispatch.Memory)
		room, roomErr := s.room(out.At)
		if err == nil && roomErr == nil {
			memory.PoolLine, memory.PoolGrowth = poolLine, poolGrowth
			memory.Guard = s.guard.reading()
			memory.Floor, memory.Next = room.Floor, room.Need(room.costliest())
			if dispatch.HeavyLine != nil {
				if room, err := dispatch.HeavyLine(memory); err == nil {
					memory.SlotHold = room.Hold
				}
			}
			// Naming who holds commit reads every process, so it is done
			// only while commit is what the meter shows.
			if memory.CommitAvailable < memory.Available {
				if holders, err := dispatch.CommitHolders(); err == nil {
					memory.Holders = holders
				}
			}
			if dispatch.TopHandleHolder != nil {
				if holder, err := dispatch.TopHandleHolder(); err == nil {
					memory.HandleHolder = &holder
				}
			}
			out.Memory = &memory
		}
		if dispatch.Disk != nil {
			// A drive that cannot be read still shows, as its error line.
			if disk, err := s.steadyDisk.read(time.Now().UTC(), processorWindow, dispatch.Disk); err == nil || len(disk.Drives) > 0 {
				out.Disk = &disk
			}
		}
		if dispatch.Processors != nil {
			if processors, err := dispatch.Processors(); err == nil {
				processors.Next = processorsNext
				out.Processors = &processors
			}
		}
		if dispatch.GPU != nil {
			if gpu, err := dispatch.GPU(); err == nil {
				out.GPU = &gpu
			}
		}
		s.keepMeterFrame(liveMeters{Memory: out.Memory, Disk: out.Disk, Processors: out.Processors, GPU: out.GPU})
	}
	reading := s.rowReading(out.At, out.Memory)
	for i := range out.Tasks {
		if task := &out.Tasks[i]; task.Phase == "queued" {
			if queued, err := s.queuedTask(task.ID); err == nil {
				task.Waits = rowWaits(s.Store.Home, backlog, queued.Row, reading)
			}
		}
	}
	// A live goblin that reported its pull request done carries that pull
	// request's merge, as one its gate saw merge does, and no merged card
	// stands for it beside its own.
	carriesMerge := func(task Task) bool {
		return !task.Archived && task.PR != "" && (task.Phase == "done" || task.Phase == "merged" || task.Report == "done")
	}
	for _, done := range history {
		if !done.Archived {
			for i := range out.Tasks {
				task := &out.Tasks[i]
				if task.ID == done.ID && task.PR == done.PR && carriesMerge(*task) {
					task.Title, task.Project, task.Branch = done.Title, done.Project, done.Branch
					task.Merged, task.Closed = done.Merged, done.Closed
				}
			}
			continue
		}
		if strings.HasPrefix(done.ID, "merged:") {
			isCarried := false
			for i := range out.Tasks {
				if task := &out.Tasks[i]; task.PR == done.PR && carriesMerge(*task) {
					task.Merged, isCarried = true, true
				}
			}
			if isCarried {
				continue
			}
		}
		out.Tasks = append(out.Tasks, done)
	}
	archived := archivedTasks(s.Store.Home)
	actionsAt := map[string]time.Time{}
	for _, action := range d.Actions {
		if action.UpdatedAt.After(actionsAt[action.TaskID]) {
			actionsAt[action.TaskID] = action.UpdatedAt
		}
	}
	for i := range out.Tasks {
		task := &out.Tasks[i]
		task.ActionsAt = actionsAt[task.ID]
		id := strings.TrimPrefix(task.ID, "finished:")
		if state.ValidTaskID(id) == nil {
			task.Handoff = s.hasHandoff(id, archived)
		}
		if ticket, exists := taskTickets[id]; exists {
			task.Ticket = &ticket
		}
		if deployment, exists := deploys[task.PR]; exists && task.PR != "" {
			task.Deployment = &deployment
		}
		// The Overlord, 2026-10-15: "make sure you dont have retired landed
		// deployed goblins still a part of in progress, that should be
		// completed". A goblin that reported done, whose pull request merged
		// and whose deploy, where one ran, succeeded, is Completed at once,
		// before its cleanup. One still deploying, or whose deploy failed or
		// was cancelled, stays In progress.
		isDeployed := task.Deployment == nil || task.Deployment.State == "deployed"
		if !task.Archived && !task.isBackAtWork && task.Report == "done" && task.Merged && isDeployed && !(task.Phase == "done" && task.Verified) {
			task.Phase, task.Verified, task.Reason = "done", true, "Pull request merged"
			if task.Deployment != nil {
				task.Reason = "Pull request merged and deployed"
			}
		}
	}
	if len(out.Decisions) > 100 {
		out.Decisions = out.Decisions[len(out.Decisions)-100:]
	}
	if connectors != nil {
		out.setServersOn(connectors.Read())
	}
	inbox, err := os.ReadDir(nativehook.SpoolDir(s.Store.Home.State))
	if err != nil {
		return out, err
	}
	for _, entry := range inbox {
		if strings.HasSuffix(entry.Name(), ".event.json") {
			out.Inbox++
		}
	}
	// The board draws the CEO's sessions and the session each task names as
	// its own in its generation, and no other: of the 512 the store keeps,
	// sub-agents' and retired goblins' among them, it drew 24 on 2026-10-28,
	// and the rest were 290 KB of every board's first snapshot (#1611).
	// The sessions the ledger holds no start for, which the tasks above named
	// from the conversations their own reads kept, are drawn as the ledger's
	// are, in the same order.
	out.Sessions = append(out.Sessions, keptSessions...)
	slices.SortFunc(out.Sessions, func(one, other Session) int { return strings.Compare(one.ID, other.ID) })
	out.Sessions = slices.DeleteFunc(out.Sessions, func(node Session) bool {
		return node.Role != "ceo" && !slices.ContainsFunc(out.Tasks, func(task Task) bool { return task.Session == node.ID && task.Generation == node.Generation })
	})
	out.Subscriptions = s.subscriptionUsage(ceo, out)
	out.KeySpend = s.keySpendUsage(ceo, out)
	if s.Options.ActionsSpend != nil && !s.Options.Example {
		reading := s.actionsSpendUsage(out.At, out.At.UTC().Format("2006-01"), d.Runs)
		out.ActionsSpend = &reading
	}
	return out, nil
}
