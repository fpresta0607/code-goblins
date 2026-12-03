package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
	"github.com/fpresta0607/code-goblins/internal/worktree"
)

const authUsage = `usage: goblins auth <project> [--check|--fix] [--env]
       goblins auth store [--project <p>] <NAME> [value]   (omit value to read it from stdin, hidden when typed at a console)
       goblins auth request --project <p> [--task <id>] --why "<text>" [--link <url>] [--step "<text>"]... [--message-file <file>] [--env-file <file>] [--plain NAME]... [--label NAME="<few words>"]... [--window] [--wait] [NAME...]
           (one Command Center card for a step only the Overlord can take: the page to open, its steps, a message he
           sends himself, and only the inputs he enters, each NAME a secret for the vault and each --plain NAME a value back to you)
       goblins auth request --wait-on <card> [--task <id>]   wait on a card you filed, again
       goblins auth request --done <card> [--task <id>]   close your card once you see the step done
       goblins auth request --withdraw <card> [--task <id>] --reason "<why>"   take back a card nobody needs
       goblins auth request --reopen <card> [--task <id>]   bring back a card he closed
       goblins auth request --project <p> --task <id> --grant <service> --why "<text>" [--wait]   ask for a service with Grant and Deny on its Command Center card
       goblins auth list [--project <p>]
       goblins auth copy <NAME> --to <project> [--from <project>]   (copy a stored value into a project scope; the source is left in place)
       goblins auth grant <task-id> <service> [<service>...]   give a running task the credentials of more of its project's services, by name
       goblins auth grant <task-id> --mcp <server> [<server>...]   give a running task MCP servers whose entry in the project's .mcp.json holds a value, or a plugin's browser sign-in connector (plugin:<plugin>:<server>), by name
       goblins auth grant <task-id> --codex-credits   authorize a running task to spend paid Codex credits, so its codex guard lets Codex start while Codex's included allowance is used up
       goblins auth revoke <task-id> <service> [<service>...]   take services out of a task's record, so no later terminal of it carries them
       goblins auth revoke <task-id> --mcp <server> [<server>...]   take MCP servers out of a task's record, so no later terminal of it is given them
       goblins auth revoke <task-id> --codex-credits   withdraw a task's authorization to spend paid Codex credits
       goblins auth refresh <task-id>   regenerate a task's auth.ps1 for the services it carries
       goblins auth browser <provider> --task <id> [--release | --sign-in]   drive your project's provider browser, give it back, or ask for a sign-in on the board
       goblins auth fetch <request> --task <id>   have the supervisor read a request's keys from its reviewed key page into the vault

Credentials are namespaced on (project, NAME). Omitting --project stores or
lists the shared scope, which is where every credential stored before
namespacing already lives.

A task's terminal carries the credentials of the services its brief names
under Authentication, by their names in the project's manifest, and of no
other. goblins auth grant adds one to a running task, and goblins auth revoke takes
one back from every later terminal of it and from its auth.ps1. A terminal
running then keeps what it already holds of the service until it ends, and
goblins switch <task-id> --restart starts one without it. Only the CEO runs
either.

An MCP server whose entry in the project's .mcp.json holds a value, in its
env map or in a header, reaches a task the same way: its brief names the
server on an mcp: line under Authentication, or goblins auth grant --mcp adds it,
and the task is given it at its next terminal. goblins auth revoke --mcp takes it
back the same way: the harness running then keeps it until it ends.

Storing or copying into a project scope also regenerates auth.ps1 for every
live task of that project, each for the services it carries, and sends it a
re-source notice, so a credential stored after spawn reaches a goblin that is
already working and carries its service.
`

func runAuth(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	switch args[0] {
	case "store":
		return runAuthStore(args[1:], stdout, stderr, runtime)
	case "request":
		return runAuthRequest(args[1:], stdout, stderr, runtime)
	case "list":
		return runAuthList(args[1:], stdout, stderr, runtime)
	case "copy":
		return runAuthCopy(args[1:], stdout, stderr, runtime)
	case "grant":
		return runAuthGrant(args[1:], stdout, stderr, runtime)
	case "revoke":
		return runAuthRevoke(args[1:], stdout, stderr, runtime)
	case "refresh":
		return runAuthRefresh(args[1:], stdout, stderr, runtime)
	case "browser":
		return runAuthBrowser(args[1:], stdout, stderr, runtime)
	case "fetch":
		return runAuthFetch(args[1:], stdout, stderr, runtime)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, authUsage)
		return 0
	}
	return runAuthPreflight(args, stdout, stderr, runtime)
}

func runAuthPreflight(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := flag.NewFlagSet("auth", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "probe every service and report without changing anything (default)")
	fix := flags.Bool("fix", false, "probe, then repair what can be repaired without a human")
	showEnv := flags.Bool("env", false, "print the environment the terminal of a task that names every declared service would carry (credential values redacted, cache locations in full)")
	positional, err := parseAuthArgs(flags, args)
	if err != nil {
		return 2
	}
	if len(positional) != 1 {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	if *check && *fix {
		fmt.Fprintln(stderr, "goblins auth: --check and --fix are mutually exclusive")
		return 2
	}

	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// A preflight reads the checkout as well as the scope: --fix adopts what
	// the project's own .env already holds, so a bare name has to be a
	// checkout here, exactly as it does for the spawn this clears the way for.
	project, err := runtime.resolveProject(positional[0])
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth: %v\n", err)
		return 1
	}
	scope := auth.ProjectName(project)
	manifest, err := auth.LoadManifest(h.Data, project)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "goblins auth: no manifest for %s\n", scope)
		fmt.Fprintf(stderr, "create %s listing the services this project needs\n", auth.ManifestPath(h.Data, project))
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	store, err := auth.OpenStore()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	runner := execx.OSRunner{}
	checker := auth.Checker{Store: store, Runner: runner, Browser: auth.ChromeBrowser{Runner: runner}, Project: scope}

	ctx := context.Background()
	report := auth.Report{}
	if *fix {
		adopted, unscanned, err := auth.Discover(ctx, store, runner, manifest, project)
		if err != nil {
			fmt.Fprintf(stderr, "goblins auth: adopt existing credentials: %v\n", err)
		}
		if line := auth.IgnoreScanFailedLine(unscanned.IgnoreUnknown); line != "" {
			fmt.Fprintf(stderr, "goblins auth: %s\n", line)
		}
		if line := auth.WorktreeSharedLine(unscanned.WorktreeShared); line != "" {
			fmt.Fprintf(stderr, "goblins auth: %s\n", line)
		}
		if line := auth.LinkCheckFailedLine(unscanned.LinkCheckFailed); line != "" {
			fmt.Fprintf(stderr, "goblins auth: %s\n", line)
		}
		// A credential stored before namespacing lands in the scope that now
		// looks for it, so --fix repairs the state of the migration as well
		// as the state of the services.
		migrated, unreadable, err := auth.Migrate(store, h.Data, project, manifest)
		if err != nil {
			fmt.Fprintf(stderr, "goblins auth: migrate stored credentials: %v\n", err)
		}
		if line := auth.MigrationPausedLine(unreadable); line != "" {
			fmt.Fprintf(stderr, "goblins auth: %s\n", line)
		}
		for _, item := range append(adopted, migrated...) {
			if item.Kept {
				fmt.Fprintf(stdout, "kept stored %s: %s offered a different value, read there for the first time. Edit that line to rotate it.\n", item.Key, item.Origin)
				continue
			}
			verb := "adopted"
			if item.Refreshed {
				verb = "refreshed"
			}
			fmt.Fprintf(stdout, "%s %s from %s\n", verb, item.Key, item.Origin)
		}
		report, err = checker.Fix(ctx, manifest)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		report, err = checker.Check(ctx, manifest)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}

	if err := auth.WriteTable(stdout, report); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *showEnv {
		env, err := auth.InjectEnv(store, scope, manifest, report)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		names := make([]string, 0, len(env))
		for name := range env {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintf(stdout, "\npane environment of a task that names every service (%d variables)\n", len(names))
		for _, name := range names {
			// Redacted: this is an audit of what a goblin receives, not a
			// way to read credentials back out of the store.
			fmt.Fprintf(stdout, "%s=%s\n", name, auth.Redact(env[name]))
		}
		// The audit is project-scoped like the rest of this command: a
		// location this project declares overrides the shared root for both
		// real consumers, so reporting the machine value here would name a
		// directory nothing uses. A project with no worktree manifest simply
		// declares nothing.
		worktreeManifest, err := worktree.Resolve(h.Data, project)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		audit := auth.CacheAudit(h.Caches(), worktreeManifest.Env)
		counts := map[string]int{}
		for _, redirect := range audit {
			counts[redirect.Source]++
		}
		fmt.Fprintf(stdout, "\nshared caches (%d set, %d declared by %s, %d inherited)\n",
			counts[auth.CacheSourceCEO], counts[auth.CacheSourceProject], scope, counts[auth.CacheSourceInherited])
		for _, redirect := range audit {
			// Printed in full: a cache location is a path on this machine and
			// not a credential, and an operator auditing where a goblin builds
			// has to be able to read it. Every source is named, or the audit
			// would be silent about exactly the variable somebody tuned.
			marker := ""
			if redirect.Source != auth.CacheSourceCEO {
				marker = " (" + redirect.Source + ")"
			}
			fmt.Fprintf(stdout, "%s=%s%s\n", redirect.Name, redirect.Path, marker)
		}
	}
	if err := auth.WriteLoginRequest(stdout, report); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !report.OK() {
		return 1
	}
	return 0
}

// parseAuthArgs accepts flags before or after the project, matching the way
// every other goblins command reads its arguments.
func parseAuthArgs(flags *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		args = flags.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}
	return positional, nil
}

func runAuthStore(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := flag.NewFlagSet("auth store", flag.ContinueOnError)
	flags.SetOutput(stderr)
	project := flags.String("project", "", "store in this project's scope instead of the shared scope")
	positional, err := parseAuthArgs(flags, args)
	if err != nil {
		return 2
	}
	if len(positional) == 0 || len(positional) > 2 {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	key, ok := credentialKey(runtime, *project, positional[0], stderr)
	if !ok {
		return 2
	}
	value := ""
	typed, isConsole, err := "", false, error(nil)
	if len(positional) == 1 {
		// A value typed at the console is read without showing it.
		typed, isConsole, err = readHiddenLine(stderr, "Value for "+key.String())
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if len(positional) == 2 {
		value = positional[1]
	} else if isConsole {
		value = typed
	} else {
		// Reading from stdin keeps the secret out of shell history, which is
		// why it is the documented path.
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		value = string(data)
		// Windows PowerShell 5.1 with a UTF-8 console and a BOM-bearing
		// $OutputEncoding writes two BOMs, so strip every leading one.
		removedBOMCount := 0
		for {
			unmarked, hasBOM := strings.CutPrefix(value, "\ufeff")
			if !hasBOM {
				unmarked, hasBOM = strings.CutPrefix(value, "\u00ef\u00bb\u00bf")
			}
			if !hasBOM {
				break
			}
			value = unmarked
			removedBOMCount++
		}
		value = strings.TrimRight(value, "\r\n")
		if removedBOMCount > 0 {
			fmt.Fprintf(stdout, "goblins auth store: leading byte-order marks removed from stdin: %d\n", removedBOMCount)
		}
	}
	if strings.TrimSpace(value) == "" {
		fmt.Fprintln(stderr, "goblins auth store: refusing to store an empty value")
		return 2
	}
	// A value that cannot be the credential its name names, such as the
	// single Ctrl+V a paste with nothing to paste types, is never stored.
	if problem := auth.ValueProblem(key.Name, value); problem != "" {
		fmt.Fprintf(stderr, "goblins auth store: %s. Nothing was stored.\n", problem)
		return 2
	}
	store, err := auth.OpenStore()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := store.Set(key, value); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if isConsole {
		// A board run keeps this output, so a typed value leaves no trace
		// at all, not even its redacted shape.
		fmt.Fprintf(stdout, "stored %s in %s\n", key, store.Describe())
	} else {
		fmt.Fprintf(stdout, "stored %s (%s) in %s\n", key, auth.Redact(value), store.Describe())
	}
	if key.IsShared() {
		fmt.Fprintln(stdout, "shared scope: only services a manifest declares shared will read this")
		return 0
	}
	sayIfUndeclared(runtime, key, stdout)
	// The store changed under a live fleet: regenerate the credential script
	// of every task of this project that can still re-source it. This is the
	// root-cause fix for a goblin reporting services unauthorized after the
	// CEO stored credentials mid-task: its auth.ps1 followed the store.
	refreshProjectAuth(context.Background(), runtime, key.Project, stdout, stderr)
	return 0
}

// sayIfUndeclared says when a name just stored in a project's scope is one no
// service of the project's manifest declares or aliases. Such a name reaches
// no task, since a task carries services and no service holds it, and a store
// that said nothing would read as a credential every goblin now has.
func sayIfUndeclared(runtime commandRuntime, key auth.Key, stdout io.Writer) {
	if runtime.resolveHome == nil {
		return
	}
	h, err := runtime.resolveHome()
	if err != nil {
		return
	}
	manifest, err := auth.LoadManifest(h.Data, key.Project)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	for _, chain := range manifest.CredentialChains() {
		if slices.Contains(chain, key.Name) {
			return
		}
	}
	fmt.Fprintf(stdout, "no service in %s declares %s, so it reaches no task yet. Declare a service for it there, then name that service in a brief or grant it with goblins auth grant\n", auth.ManifestPath("data", key.Project), key.Name)
}

// runAuthRequest files a card for a step only the Overlord can take: the
// page to open, the steps to take there, and the inputs he enters, each a
// secret the board stores the way goblins auth store does or a plain value that
// goes back to the asker. Nothing shaped like a value is taken, and nothing
// refused is repeated. The registered CEO files over the supervisor's pipe; a
// goblin files for its own task from its own terminal. With --wait it waits
// on the card and prints what came of it the moment it closes.
func runAuthRequest(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := flag.NewFlagSet("auth request", flag.ContinueOnError)
	flags.SetOutput(stderr)
	project := flags.String("project", "", "the project whose scope the values are stored in")
	task := flags.String("task", "", "the goblin that needs the values; a goblin names its own task")
	grantService := flags.String("grant", "", "ask the Overlord to grant this declared service to --task on its Command Center card")
	why := flags.String("why", "", "what the card is for, in one line")
	link := flags.String("link", "", "the https page he opens: the exact screen he must act on")
	var steps, plain []string
	flags.Func("step", "one step he takes on that page, shown as a numbered step in the card's header; repeat it for each, in order", func(value string) error {
		steps = append(steps, value)
		return nil
	})
	flags.Func("plain", "a value he enters that comes back to you, such as an account's email, never a secret; repeat it for each", func(value string) error {
		plain = append(plain, value)
		return nil
	})
	labels := map[string]string{}
	flags.Func("label", `what an input is in a few words, as NAME="<words>"; repeat it for each`, func(value string) error {
		name, label, found := strings.Cut(value, "=")
		if !found || name == "" {
			return errors.New(`a label is NAME="<a few words>"`)
		}
		labels[name] = label
		return nil
	})
	messageFile := flags.String("message-file", "", messageFileUsage)
	envFile := flags.String("env-file", "", "a gitignored env file at the root of the project's checkout, such as .env.docker.local, where each value is also set")
	isWindow := flags.Bool("window", false, "the step happens in your own browser: the card's Take control opens it at --link on the board's screen, where he drives it until he hands it back")
	isWait := flags.Bool("wait", false, "wait on the card and print what came of it the moment it closes")
	waitOn := flags.String("wait-on", "", "wait on a card you filed before")
	done := flags.String("done", "", "close a card you filed once you see the step done")
	withdraw := flags.String("withdraw", "", "take back a card nobody needs")
	reopen := flags.String("reopen", "", "bring back a card he closed")
	reason := flags.String("reason", "", "why the card is withdrawn")
	names, err := parseAuthArgs(flags, args)
	if err != nil {
		return 2
	}
	// A wait on him inside a turn of the heavy line keeps every run in line
	// waiting on him too: on 2026-11-12 one held the line for 17 idle
	// minutes while eight runs waited (#2409).
	if (*isWait || *waitOn != "") && os.Getenv(verify.TurnVariable) != "" {
		fmt.Fprintln(stderr, "goblins auth request: this runs inside a turn of the heavy line, so a wait on the Overlord here would keep every run in line waiting on him too. File the card and wait on it outside the heavy run, and give only the heavy part a goblins gate turn of its own.")
		return 2
	}
	if card := cmp.Or(*waitOn, *done, *withdraw, *reopen); card != "" {
		isFiling := *grantService != "" || *project != "" || *why != "" || *link != "" || len(steps) > 0 || *messageFile != "" || len(plain) > 0 || len(labels) > 0 || *envFile != "" || *isWindow || *isWait || len(names) > 0
		modes := len(slices.DeleteFunc([]string{*waitOn, *done, *withdraw, *reopen}, func(id string) bool { return id == "" }))
		switch {
		case isFiling || modes > 1:
			fmt.Fprintln(stderr, "goblins auth request: --wait-on, --done, --withdraw and --reopen each take one card's ID, with only --task and, for --withdraw, --reason")
			return 2
		case (*withdraw != "") != (strings.TrimSpace(*reason) != ""):
			fmt.Fprintln(stderr, "goblins auth request: --withdraw needs --reason, and --reason goes with --withdraw")
			return 2
		}
		h, err := home.Resolve()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *waitOn != "" {
			return waitForCard(context.Background(), h, *waitOn, stdout, stderr)
		}
		step := supervisor.CredentialStep{ID: card, Task: *task, Action: "done"}
		switch {
		case *withdraw != "":
			step.Action, step.Reason = "withdraw", *reason
		case *reopen != "":
			step.Action = "reopen"
		}
		if err := runtime.sendCardStep(h, step); err != nil {
			fmt.Fprintf(stderr, "goblins auth request: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "card %s is %s\n", card, map[string]string{"done": "done", "withdraw": "withdrawn", "reopen": "back in the Command Center"}[step.Action])
		return 0
	}
	if *reason != "" {
		fmt.Fprintln(stderr, "goblins auth request: --reason goes with --withdraw")
		return 2
	}
	if *project == "" || strings.TrimSpace(*why) == "" {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	if *isWindow && !*isWait {
		fmt.Fprintln(stderr, "goblins auth request: --window needs --wait, since you go on once he hands your browser back")
		return 2
	}
	// The browser shown is this terminal's own, which spawn names after its
	// task and points at the browser the supervisor runs for it, the one the
	// board shows.
	if session := os.Getenv(spawn.BrowserSessionVariable); *isWindow && (*task == "" || session != *task) {
		fmt.Fprintf(stderr, "goblins auth request: --window shows your own browser, and this terminal's session is %q, not that of --task %q\n", session, *task)
		return 2
	}
	if *isWindow && !strings.Contains(os.Getenv(spawn.BrowserURLVariable), "/api/browser/devtools?") {
		fmt.Fprintln(stderr, "goblins auth request: --window shows your own browser on the board, and this terminal's browser session is not the one the board runs for you, so he could not see it")
		return 2
	}
	card := supervisor.CredentialRequest{Task: *task, GrantService: *grantService, Names: names, Plain: plain, Why: *why, Link: *link, Steps: steps, EnvFile: *envFile, Window: *isWindow}
	if len(labels) > 0 {
		card.Labels = labels
	}
	if *messageFile != "" {
		if card.Mail, err = supervisor.ReadMail(*messageFile); err != nil {
			fmt.Fprintf(stderr, "goblins auth request: --message-file %v\n", err)
			return 2
		}
	}
	request, err := credentialRequest(runtime, *project, card)
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth request: %v\n", err)
		return 2
	}
	scope := request.Project
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The board checks the file again when it takes the request and before
	// each write; this check refuses it before anything is filed.
	if request.EnvFile != "" {
		if err := supervisor.EnvFileProblem(ctx, request.Repository, request.EnvFile); err != nil {
			fmt.Fprintf(stderr, "goblins auth request: %v\n", err)
			return 2
		}
	}
	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	filed, err := supervisor.FileCredentialRequest(h, request)
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth request: %v\n", err)
		return 1
	}
	if *grantService != "" {
		fmt.Fprintf(stdout, "filed grant request %s for %s: the Overlord grants or denies %s on its Command Center card\n", filed.ID, *task, *grantService)
	} else if len(names)+len(plain) == 0 {
		fmt.Fprintf(stdout, "filed card %s for %s: he takes the step and presses Done on its card in the Command Center\n", filed.ID, scope)
	} else {
		fmt.Fprintf(stdout, "filed credential request %s for %s: %s\n", filed.ID, scope, strings.Join(slices.Concat(names, plain), ", "))
		fmt.Fprintln(stdout, "the Overlord enters the values on its card in the board's Command Center; the CEO hears when they are in, and running goblins of the project are told to re-source their credentials")
	}
	if request.EnvFile != "" {
		fmt.Fprintf(stdout, "each value is also set in %s\n", filepath.Join(request.Repository, request.EnvFile))
	}
	for _, name := range names {
		fmt.Fprintf(stdout, "his terminal fallback on this machine: %s\n", auth.StoreCommand(scope, name))
	}
	if *isWait {
		return waitForCard(context.Background(), h, filed.ID, stdout, stderr)
	}
	return 0
}

// credentialRequest completes card from goblins auth request's arguments with
// the scope goblins auth store would write, and the checkout that scope is named
// for when it is on this machine. It refuses anything shaped like a value
// without repeating it.
func credentialRequest(runtime commandRuntime, project string, card supervisor.CredentialRequest) (supervisor.CredentialRequest, error) {
	// A path is judged by the scope it names: a checkout's parent folders
	// are no part of the request.
	shaped := func(text string) error {
		if shape := auth.SecretShape(text); shape != "" {
			return fmt.Errorf("--project looks like a credential value, not a project: %s", shape)
		}
		return nil
	}
	if !strings.ContainsAny(project, `/\:`) {
		if err := shaped(project); err != nil {
			return supervisor.CredentialRequest{}, err
		}
	}
	scope, err := credentialScope(runtime, project)
	if err != nil {
		return supervisor.CredentialRequest{}, err
	}
	if err := shaped(scope); err != nil {
		return supervisor.CredentialRequest{}, err
	}
	request := card
	request.Project, request.Why = scope, strings.TrimSpace(card.Why)
	if resolved, err := runtime.resolveProject(project); err == nil {
		if checkout, err := filepath.Abs(resolved); err == nil && auth.ProjectName(checkout) == scope {
			if _, err := os.Stat(filepath.Join(checkout, ".git")); err == nil {
				request.Repository = checkout
			}
		}
	}
	return request, supervisor.CredentialRequestProblem(request)
}

// credentialKey builds and validates one store key from the operator's
// arguments, refusing rather than sanitizing so a typo cannot land a
// credential in a scope nobody will look in.
func credentialKey(runtime commandRuntime, project, name string, stderr io.Writer) (auth.Key, bool) {
	key := auth.Shared(name)
	if project != "" {
		scope, err := credentialScope(runtime, project)
		if err != nil {
			fmt.Fprintf(stderr, "goblins auth: %v\n", err)
			return auth.Key{}, false
		}
		key = auth.Key{Project: scope, Name: name}
	}
	if !auth.ValidEnvName(name) {
		fmt.Fprintf(stderr, "goblins auth: %q is not a valid environment variable name\n", name)
		return auth.Key{}, false
	}
	return key, true
}

// credentialScope reduces a project name or checkout path to its scope. A path
// that walks upward is refused rather than reduced: `../escaped` would
// otherwise quietly become the scope `escaped`, and the operator would store a
// credential where nothing will ever look for it.
//
// A bare name that is one of the machine's checkouts becomes that checkout's
// folder name, so a credential stored by name lands in the scope a spawn by
// the same name reads. A name that is no checkout, whether nothing under the
// root carries it or the folder that does holds no .git, keeps the name as the
// scope, which is what a bare name meant before names resolved and is still
// how a scope with no checkout here is addressed. An ambiguous name is
// refused: guessing between two scopes is the same mistake as the one above. A
// projects root that is recorded but cannot be read is refused too, here as
// everywhere: whether the name is a checkout is then unknowable, and a
// credential written into a guessed scope is the silent failure this function
// exists to prevent.
func credentialScope(runtime commandRuntime, project string) (string, error) {
	unusable := fmt.Errorf("%q is not a usable project scope", project)
	separator := func(r rune) bool { return r == '/' || r == '\\' }
	for _, segment := range strings.FieldsFunc(project, separator) {
		// A relative segment is what walks; a name that merely contains dots
		// is one the spawn path already stores credentials under.
		if segment == ".." || segment == "." {
			return "", unusable
		}
	}
	resolved, err := runtime.resolveProject(project)
	switch {
	case errors.Is(err, projectcfg.ErrRootUnset), errors.Is(err, projectcfg.ErrUnknown), errors.Is(err, projectcfg.ErrNotCheckout):
		resolved = project
	case err != nil:
		return "", err
	}
	scope := auth.ProjectName(resolved)
	if !auth.ValidProjectName(scope) {
		return "", unusable
	}
	return scope, nil
}

func runAuthList(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := flag.NewFlagSet("auth list", flag.ContinueOnError)
	flags.SetOutput(stderr)
	project := flags.String("project", "", "list only this project's scope")
	positional, err := parseAuthArgs(flags, args)
	if err != nil {
		return 2
	}
	if len(positional) > 0 {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	store, err := auth.OpenStore()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	keys, err := store.Keys()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	scope := ""
	if *project != "" {
		if scope, err = credentialScope(runtime, *project); err != nil {
			fmt.Fprintf(stderr, "goblins auth list: %v\n", err)
			return 2
		}
	}
	fmt.Fprintf(stdout, "store %s\n", store.Describe())
	listed := 0
	for _, key := range keys {
		if scope != "" && key.Project != scope {
			continue
		}
		fmt.Fprintln(stdout, key)
		listed++
	}
	if listed == 0 {
		fmt.Fprintln(stdout, "no credentials stored")
	}
	return 0
}

func runAuthCopy(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := flag.NewFlagSet("auth copy", flag.ContinueOnError)
	flags.SetOutput(stderr)
	to := flags.String("to", "", "project scope to copy the shared value into")
	from := flags.String("from", "", "project scope to copy from (default: the shared scope)")
	positional, err := parseAuthArgs(flags, args)
	if err != nil {
		return 2
	}
	if len(positional) != 1 || *to == "" {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	source, ok := credentialKey(runtime, *from, positional[0], stderr)
	if !ok {
		return 2
	}
	target, ok := credentialKey(runtime, *to, positional[0], stderr)
	if !ok {
		return 2
	}
	if source == target {
		fmt.Fprintln(stderr, "goblins auth copy: source and target are the same scope")
		return 2
	}
	store, err := auth.OpenStore()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	value, found, err := store.Get(source)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !found || value == "" {
		fmt.Fprintf(stderr, "goblins auth copy: %s is not stored\n", source)
		return 1
	}
	// The source is left in place. A shared value more than one project
	// could claim is not this command's to delete: which project owns it is
	// exactly the question nobody may guess at.
	if err := store.Set(target, value); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "copied %s to %s (%s); %s is unchanged\n", source, target, auth.Redact(value), source)
	if !target.IsShared() {
		sayIfUndeclared(runtime, target, stdout)
		refreshProjectAuth(context.Background(), runtime, target.Project, stdout, stderr)
	}
	return 0
}

// boardCredentialRefresh is the refresh the board runs after a credential
// request's save: goblins auth store's own, returning the goblins it told and
// whatever it would have printed as a problem.
func boardCredentialRefresh(runtime commandRuntime) func(context.Context, string) ([]string, error) {
	return func(ctx context.Context, project string) ([]string, error) {
		var problems strings.Builder
		told := refreshProjectAuth(ctx, runtime, project, io.Discard, &problems)
		if problems.Len() > 0 {
			return told, errors.New(strings.ReplaceAll(strings.TrimSpace(problems.String()), "\n", "; "))
		}
		return told, nil
	}
}

// refreshProjectAuth regenerates the credential script of every live task of
// the project and delivers a re-source notice to each one whose pane is live.
// It is best effort by design: the store write already succeeded, so a fleet
// that cannot be reached must not fail the store. A runtime without the fleet
// seams (tests, offline use) skips the refresh entirely rather than pretending.
// It returns the tasks whose pane took the notice.
func refreshProjectAuth(ctx context.Context, runtime commandRuntime, scope string, stdout, stderr io.Writer) []string {
	if runtime.resolveHome == nil || runtime.authRefresher == nil || runtime.sendText == nil {
		return nil
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth: resolve home: %v\n", err)
		return nil
	}
	refreshed, err := runtime.authRefresher(h).RefreshProject(ctx, scope)
	var told []string
	for _, item := range refreshed.Refreshed {
		fmt.Fprintf(stdout, "refreshed %s auth.ps1 (%d vars)\n", item.ID, item.Vars)
		if deliverRefreshNotice(ctx, runtime, h, item, stderr) {
			told = append(told, item.ID)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth: refresh live task credentials: %v\n", err)
	}
	// A Herdr outage looks exactly like a fleet that went home: records with
	// live worktrees remain, but no pane answers. Say so, or the CEO reads
	// silence as "nothing was live" while every goblin stays on its stale
	// snapshot.
	if len(refreshed.Refreshed) == 0 && refreshed.Unreachable > 0 {
		fmt.Fprintf(stderr, "goblins auth: found %d live task record(s) for %s but no pane could be confirmed reachable; the stored credentials may not have reached any goblin\n", refreshed.Unreachable, scope)
	}
	return told
}

// runAuthGrant gives a running task the credentials of more of its project's
// services, by their names in the manifest: its record names them, so every
// later terminal of the task carries them, and its running terminal is told
// to load its credential script. It is the CEO's act. A goblin that needs a
// service requests a grant card, and this is refused in its terminal
// and in a gate agent's.
//
// With --mcp the names are MCP servers of the project's .mcp.json whose entry
// holds a value, or browser sign-in connectors of the plugins installed on
// this PC, plugin:<plugin>:<server>. A harness reads its servers when it
// starts, so the task is given them at its next terminal.
//
// With --codex-credits it authorizes the task to spend paid Codex credits, on
// the Overlord's word: its codex guard lets Codex start while Codex's
// included allowance is used up, from the supervisor's next fleet reading.
func runAuthGrant(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 2 && args[1] == "--codex-credits" {
		return runCodexCredits(args[0], true, stdout, stderr, runtime)
	}
	isMCP := len(args) > 1 && args[1] == "--mcp"
	if isMCP {
		args = slices.Delete(slices.Clone(args), 1, 2)
	}
	if len(args) < 2 || slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-") }) {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	if isValueShapedTaskID("grant", args[0], stderr) {
		return 2
	}
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprint(stderr, "goblins auth grant: granting a service is the CEO's act, never a goblin's or a gate agent's. ")
		if isMCP {
			fmt.Fprintln(stderr, "Say which MCP server your task needs and why in a blocked report, and the CEO grants it")
		} else {
			fmt.Fprintln(stderr, "Request a service on its Command Center card with goblins auth request --project <project> --task <your-task-id> --grant <service> --why \"<why you need it>\" --wait")
		}
		return 2
	}
	if runtime.resolveHome == nil || runtime.authRefresher == nil {
		fmt.Fprintln(stderr, "goblins auth grant: command runtime is incomplete")
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	id, services := args[0], args[1:]
	if isMCP {
		named, err := runtime.authRefresher(h).GrantMCP(id, services)
		if err != nil {
			fmt.Fprintf(stderr, "goblins auth grant: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "granted %s the MCP servers %s. Its record names %s\n", id, strings.Join(services, ", "), strings.Join(named, ", "))
		fmt.Fprintf(stdout, "A harness reads its MCP servers when it starts, so %s is given them at its next terminal: `goblins switch %s --restart`\n", id, id)
		return 0
	}
	item, carried, err := runtime.authRefresher(h).Grant(context.Background(), id, services)
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth grant: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "granted %s %s. It carries %s\n", id, strings.Join(services, ", "), strings.Join(carried, ", "))
	if item.Live && deliverRefreshNotice(context.Background(), runtime, h, item, stderr) {
		fmt.Fprintf(stdout, "told %s to load %s (%d vars)\n", id, item.Path, item.Vars)
		return 0
	}
	fmt.Fprintf(stdout, "%s has no running terminal that took the notice. Its next terminal starts with them\n", id)
	return 0
}

// runAuthRevoke takes services a task carries out of its record, so no later
// terminal of the task carries them, and rewrites its credential script
// without them. A terminal running now keeps what it already holds of them,
// which only its end takes back, so the command says so and names the
// restart. It is the CEO's act, refused in a goblin's terminal and in a gate
// agent's, as a grant is.
//
// With --mcp the names are MCP servers the task's record names. A harness
// reads its servers when it starts, so the one running now keeps them until
// it ends.
//
// With --codex-credits it withdraws the task's authorization to spend paid
// Codex credits.
func runAuthRevoke(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 2 && args[1] == "--codex-credits" {
		return runCodexCredits(args[0], false, stdout, stderr, runtime)
	}
	isMCP := len(args) > 1 && args[1] == "--mcp"
	if isMCP {
		args = slices.Delete(slices.Clone(args), 1, 2)
	}
	if len(args) < 2 || slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-") }) {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	if isValueShapedTaskID("revoke", args[0], stderr) {
		return 2
	}
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprintln(stderr, "goblins auth revoke: revoking a service is the CEO's act, never a goblin's or a gate agent's. Say in a report which service your task no longer needs, and the CEO revokes it")
		return 2
	}
	if runtime.resolveHome == nil || runtime.authRefresher == nil {
		fmt.Fprintln(stderr, "goblins auth revoke: command runtime is incomplete")
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	id, names := args[0], args[1:]
	if isMCP {
		named, err := runtime.authRefresher(h).RevokeMCP(id, names)
		if err != nil {
			fmt.Fprintf(stderr, "goblins auth revoke: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "revoked the MCP servers %s from %s. Its record names %s\n", strings.Join(names, ", "), id, namesOrNone(named))
		fmt.Fprintf(stdout, "A harness reads its MCP servers when it starts, so the one %s is running now keeps them until it ends. Its next terminal is given none of them whose entry in the project's .mcp.json holds a value, and no connector among them that config/fleet.json does not give every Claude goblin: `goblins switch %s --restart` starts one now\n", id, id)
		return 0
	}
	item, carried, err := runtime.authRefresher(h).Revoke(context.Background(), id, names)
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth revoke: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "revoked %s from %s. Its record names %s\n", strings.Join(names, ", "), id, namesOrNone(carried))
	fmt.Fprintf(stdout, "wrote %s for the services its record names (%d vars)\n", item.Path, item.Vars)
	fmt.Fprintf(stdout, "A terminal of %s running now keeps what it already holds of them, the values it started with and any it loaded from that script, until it ends. Its next terminal carries only the services its record names: `goblins switch %s --restart` starts one now\n", id, id)
	return 0
}

// runCodexCredits authorizes task id to spend paid Codex credits, or withdraws
// that, for goblins auth grant and revoke --codex-credits. It is the CEO's act on
// the Overlord's word, refused in a goblin's terminal and a gate agent's.
func runCodexCredits(id string, isAuthorized bool, stdout, stderr io.Writer, runtime commandRuntime) int {
	command := "goblins auth revoke"
	if isAuthorized {
		command = "goblins auth grant"
	}
	if isValueShapedTaskID(strings.TrimPrefix(command, "goblins auth "), id, stderr) {
		return 2
	}
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprintf(stderr, "%s: authorizing a task to spend paid Codex credits is the CEO's act on the Overlord's word, never a goblin's or a gate agent's. Say why your task needs Codex now in a blocked report\n", command)
		return 2
	}
	if runtime.resolveHome == nil || runtime.authRefresher == nil {
		fmt.Fprintf(stderr, "%s: command runtime is incomplete\n", command)
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := runtime.authRefresher(h).SetCodexCredits(id, isAuthorized); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", command, err)
		return 1
	}
	if isAuthorized {
		fmt.Fprintf(stdout, "authorized %s to spend paid Codex credits. Its codex guard lets Codex start while Codex's included allowance is used up from the supervisor's next fleet reading, within a minute\n", id)
		return 0
	}
	fmt.Fprintf(stdout, "withdrew the authorization of %s to spend paid Codex credits. Its codex guard refuses Codex while Codex's included allowance is used up from the supervisor's next fleet reading, within a minute\n", id)
	return 0
}

// isValueShapedTaskID reports, without repeating it, a task id shaped like a
// credential value, which a command that names a task's services must never
// echo back in a refusal.
func isValueShapedTaskID(command, id string, stderr io.Writer) bool {
	shape := auth.SecretShape(id)
	if shape != "" {
		fmt.Fprintf(stderr, "goblins auth %s: the task id looks like a credential value, not a task id: %s\n", command, shape)
	}
	return shape != ""
}

// namesOrNone joins names for a line, or says none.
func namesOrNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func runAuthRefresh(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, authUsage)
		return 2
	}
	if isValueShapedTaskID("refresh", args[0], stderr) {
		return 2
	}
	if runtime.resolveHome == nil || runtime.authRefresher == nil {
		fmt.Fprintln(stderr, "goblins auth refresh: command runtime is incomplete")
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	item, err := runtime.authRefresher(h).RefreshTask(context.Background(), args[0])
	if err != nil {
		fmt.Fprintf(stderr, "goblins auth refresh: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "refreshed %s auth.ps1 (%d vars)\n", item.ID, item.Vars)
	if item.Live {
		deliverRefreshNotice(context.Background(), runtime, h, item, stderr)
	}
	return 0
}

// deliverRefreshNotice types the one-line re-source notice into the task's
// pane through the existing fleet sender and reports whether the pane took
// it. A failed notice is reported but never fails the refresh: the script on
// disk is already current.
func deliverRefreshNotice(ctx context.Context, runtime commandRuntime, h home.Home, item spawn.Refreshed, stderr io.Writer) bool {
	if runtime.sendText == nil {
		return false
	}
	notice := fmt.Sprintf("credentials refreshed: re-source %s", item.Path)
	// A goblin in a turn takes the notice at its next tool call.
	if err := runtime.sendText(ctx, h, "gb-"+item.ID, notice); err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
		fmt.Fprintf(stderr, "goblins auth: deliver re-source notice to %s: %v\n", item.ID, err)
		return false
	}
	return true
}
