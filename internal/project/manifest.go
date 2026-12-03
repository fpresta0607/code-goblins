package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

type Command []string

type Service struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Provider    string   `json:"provider,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Location    string   `json:"location,omitempty"`
	Env         []string `json:"env,omitempty"`
	Endpoint    string   `json:"endpoint,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
	Health      Command  `json:"health,omitempty"`
	Deploy      Command  `json:"deploy,omitempty"`
}

type DeployTarget struct {
	Name        string  `json:"name"`
	Provider    string  `json:"provider,omitempty"`
	Environment string  `json:"environment,omitempty"`
	Command     Command `json:"command"`
	Verify      Command `json:"verify,omitempty"`
}

type Deployment struct {
	Required bool           `json:"required"`
	Targets  []DeployTarget `json:"targets,omitempty"`
}
type Verification struct {
	Fast           []Command `json:"fast,omitempty"`
	Full           []Command `json:"full,omitempty"`
	Deep           []Command `json:"deep,omitempty"`
	ChangedOnly    bool      `json:"changed_only,omitempty"`
	MaxFastSeconds int       `json:"max_fast_seconds,omitempty"`
	MaxFullSeconds int       `json:"max_full_seconds,omitempty"`
	Reuse          *Reuse    `json:"reuse,omitempty"`
	// IsEveryTestInCI says the project's CI runs every test, its browser
	// suite too, on each pull request, so its no-mistakes goblins run the
	// named tests of their change and leave whole suites to CI (#3066).
	IsEveryTestInCI bool `json:"ci_runs_every_test,omitempty"`
}

type TestEnvironment struct {
	PythonVersion string `json:"python_version"`
}

// LightTest declares the project's gate Test step light: a command expected
// to use at most MemoryMiB of memory, which is ended once it has run
// LimitMinutes. A light Test takes its turn beside the machine's heavy line
// when free memory covers its estimate, rather than waiting behind long
// suites for a slot.
type LightTest struct {
	MemoryMiB    int `json:"memory_mib"`
	LimitMinutes int `json:"limit_minutes"`
}

// HostedCIEvidence is the test_evidence of a project whose pull request's
// hosted CI run is its test evidence: the gate's Test step runs only the
// quick checks and the tests the change added or edited, and CI runs every
// test before the merge.
const HostedCIEvidence = "hosted-ci"

// Reuse declares what a tier's checks read besides the files git sees, so
// that a pass of the tier on the same source with the same of these is taken
// again instead of run (verify.ReadReuseKey). A tier with none declared runs
// every time.
type Reuse struct {
	// Tiers are the tiers whose passes are taken again, of fast, full and
	// deep: a tier not named here runs every time.
	Tiers []string `json:"tiers"`
	// Inputs are files and folders inside the worktree that git ignores and
	// the checks read, as a build a package embeds.
	Inputs []string `json:"inputs,omitempty"`
	// Tools are commands whose output names a tool the checks run, as go
	// version does.
	Tools []Command `json:"tools,omitempty"`
	// Environment names the variables the checks read.
	Environment []string `json:"environment,omitempty"`
	// MaxAgeHours is how old a pass may be, a day unless set and a week at
	// most, as long as a pass is kept.
	MaxAgeHours int `json:"max_age_hours,omitempty"`
}

// MaxAge is how old a pass may be.
func (r Reuse) MaxAge() time.Duration {
	if r.MaxAgeHours == 0 {
		return 24 * time.Hour
	}
	return time.Duration(r.MaxAgeHours) * time.Hour
}

type Security struct {
	Mode     string    `json:"mode,omitempty"`
	Fast     []Command `json:"fast,omitempty"`
	Deep     []Command `json:"deep,omitempty"`
	Triggers []string  `json:"triggers,omitempty"`
}
type Hygiene struct {
	SupersedeClean  bool      `json:"supersede_clean,omitempty"`
	DeadCode        []Command `json:"dead_code,omitempty"`
	AggressiveClean bool      `json:"aggressive_clean,omitempty"`
}

// Trains is how the project's merge trains land its pull requests.
type Trains struct {
	// LandLoneRiderOnItsRun lets a train of one pull request land it on its
	// own green CI run, with no train run, when that run tested its head
	// merged onto the base as it is now (train.Repository.LandsLoneRider).
	// It holds only where a pull request's own run starts every job a
	// train's run would, so a project whose workflows test less on a pull
	// request's own run leaves it off.
	LandLoneRiderOnItsRun bool `json:"land_lone_rider_on_its_run,omitempty"`
	// LoneRiderWaitMinutes is how long one finished pull request waits for a
	// second to share a train run with before it rides alone, 10 minutes
	// unless set. One that can land on its own run waits no longer than 10
	// minutes, since that costs no run at all.
	LoneRiderWaitMinutes int `json:"lone_rider_wait_minutes,omitempty"`
}

// maxLoneRiderWaitMinutes bounds a lone rider's wait: a day's merges should
// not wait on one.
const maxLoneRiderWaitMinutes = 240

type Lane struct {
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}
type Routing struct {
	DefaultLane string          `json:"default_lane,omitempty"`
	EscalateTo  string          `json:"escalate_to,omitempty"`
	Lanes       map[string]Lane `json:"lanes,omitempty"`
}
type Budget struct {
	WarnContextTokens    int `json:"warn_context_tokens,omitempty"`
	CompactContextTokens int `json:"compact_context_tokens,omitempty"`
	RestartContextTokens int `json:"restart_context_tokens,omitempty"`
	MaxRepairRounds      int `json:"max_repair_rounds,omitempty"`
}
type Manifest struct {
	Project         string            `json:"project"`
	IssueRepository string            `json:"issue_repository,omitempty"`
	Services        []Service         `json:"services,omitempty"`
	Deployment      Deployment        `json:"deployment,omitempty"`
	Verification    Verification      `json:"verification,omitempty"`
	Delivery        DeliveryPolicy    `json:"delivery,omitzero"`
	TestEnvironment *TestEnvironment  `json:"test_environment,omitempty"`
	LightTest       *LightTest        `json:"light_test,omitempty"`
	TestEvidence    string            `json:"test_evidence,omitempty"`
	Security        Security          `json:"security,omitempty"`
	Hygiene         Hygiene           `json:"hygiene,omitempty"`
	Trains          Trains            `json:"trains,omitzero"`
	Routing         Routing           `json:"routing,omitempty"`
	Budgets         map[string]Budget `json:"budgets,omitempty"`

	// RiskPaths are the project's own paths whose change keeps a gate run's
	// checks on the strongest model however small it is, by rule, beside
	// the rules every project has, as pipeline.SizeChecks reads them.
	RiskPaths map[string][]string `json:"risk_paths,omitempty"`
}

var issueRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
var exactPythonVersion = regexp.MustCompile(`^3\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func Path(dataDir, projectName string) string {
	return filepath.Join(dataDir, "projects", projectName, "project.json")
}
func Load(path string) (Manifest, error) {
	b, err := fsx.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("project manifest: %w", err)
	}
	if dec.More() {
		return Manifest{}, errors.New("project manifest: trailing JSON")
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}
func LoadForCheckout(dataDir, checkout string) (Manifest, string, error) {
	name := filepath.Base(filepath.Clean(checkout))
	p := Path(dataDir, name)
	m, err := Load(p)
	return m, p, err
}
func (m Manifest) Validate() error {
	if err := m.Delivery.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(m.Project) == "" {
		return errors.New("project manifest: project is required")
	}
	if m.TestEnvironment != nil && !exactPythonVersion.MatchString(m.TestEnvironment.PythonVersion) {
		return errors.New("project manifest: test_environment.python_version must be an exact Python 3 version, such as 3.12.10")
	}
	if m.LightTest != nil && (m.LightTest.MemoryMiB <= 0 || m.LightTest.LimitMinutes <= 0) {
		return errors.New("project manifest: light_test needs memory_mib and limit_minutes over zero: the memory its Test is expected to use and how long it may run")
	}
	switch {
	case m.TestEvidence != "" && m.TestEvidence != HostedCIEvidence:
		return fmt.Errorf("project manifest: test_evidence %q is not %s", m.TestEvidence, HostedCIEvidence)
	case m.TestEvidence == HostedCIEvidence && m.LightTest == nil:
		return errors.New("project manifest: test_evidence hosted-ci needs light_test, the bound its gate Test runs under")
	}
	for rule, paths := range m.RiskPaths {
		if rule == "" || strings.ContainsFunc(rule, unicode.IsSpace) || len(paths) == 0 {
			return fmt.Errorf("project manifest: risk_paths %q needs a rule name of one word and at least one path", rule)
		}
		for _, pattern := range paths {
			if _, err := path.Match(pattern, ""); strings.TrimSpace(pattern) == "" || err != nil {
				return fmt.Errorf("project manifest: risk_paths %s names %q, which is no path pattern", rule, pattern)
			}
			if strings.Contains(pattern, `\`) {
				return fmt.Errorf("project manifest: risk_paths %s names %q, but a path is written with /, as git writes it, and a \\ matches no folder", rule, pattern)
			}
			if strings.Contains(pattern, "**") {
				return fmt.Errorf("project manifest: risk_paths %s names %q, but ** is not read: a name with no slash already matches at any depth", rule, pattern)
			}
		}
	}
	if m.IssueRepository != "" {
		_, name, _ := strings.Cut(m.IssueRepository, "/")
		if !issueRepository.MatchString(m.IssueRepository) || name == "." || name == ".." {
			return errors.New("project manifest: issue_repository must be a GitHub repository in owner/name form")
		}
	}
	seen := map[string]bool{}
	for _, s := range m.Services {
		if strings.TrimSpace(s.Name) == "" {
			return errors.New("project manifest: service name is required")
		}
		if seen[s.Name] {
			return fmt.Errorf("project manifest: duplicate service %q", s.Name)
		}
		seen[s.Name] = true
		if strings.TrimSpace(s.Kind) == "" {
			return fmt.Errorf("project manifest: service %q kind is required", s.Name)
		}
		if err := validateCommand(s.Health); err != nil {
			return fmt.Errorf("project manifest: service %q health: %w", s.Name, err)
		}
		if err := validateCommand(s.Deploy); err != nil {
			return fmt.Errorf("project manifest: service %q deploy: %w", s.Name, err)
		}
	}
	for _, s := range m.Services {
		for _, d := range s.DependsOn {
			if !seen[d] {
				return fmt.Errorf("project manifest: service %q depends on unknown service %q", s.Name, d)
			}
		}
	}
	targets := map[string]bool{}
	for _, t := range m.Deployment.Targets {
		if t.Name == "" {
			return errors.New("project manifest: deployment target name is required")
		}
		if targets[t.Name] {
			return fmt.Errorf("project manifest: duplicate deployment target %q", t.Name)
		}
		targets[t.Name] = true
		if len(t.Command) == 0 {
			return fmt.Errorf("project manifest: deployment target %q command is required", t.Name)
		}
		if err := validateCommand(t.Command); err != nil {
			return err
		}
		if err := validateCommand(t.Verify); err != nil {
			return err
		}
	}
	if reuse := m.Verification.Reuse; reuse != nil {
		if len(reuse.Tiers) == 0 {
			return errors.New("project manifest: reuse names no tier")
		}
		for _, tier := range reuse.Tiers {
			if tier != "fast" && tier != "full" && tier != "deep" {
				return fmt.Errorf("project manifest: reuse tier %q is not fast, full or deep", tier)
			}
		}
		for _, input := range reuse.Inputs {
			if !filepath.IsLocal(filepath.FromSlash(input)) {
				return fmt.Errorf("project manifest: reuse input %q is not a path inside the worktree", input)
			}
		}
		for _, tool := range reuse.Tools {
			if len(tool) == 0 || tool[0] == "" {
				return errors.New("project manifest: reuse tool command is empty")
			}
			if err := validateCommand(tool); err != nil {
				return err
			}
		}
		for _, variable := range reuse.Environment {
			if strings.TrimSpace(variable) != variable || variable == "" || strings.Contains(variable, "=") {
				return fmt.Errorf("project manifest: reuse variable %q is no variable name", variable)
			}
		}
		if reuse.MaxAgeHours < 0 || reuse.MaxAgeHours > 168 {
			return errors.New("project manifest: reuse max_age_hours is not from 0 to 168")
		}
	}
	if wait := m.Trains.LoneRiderWaitMinutes; wait < 0 || wait > maxLoneRiderWaitMinutes {
		return fmt.Errorf("project manifest: trains lone_rider_wait_minutes is not from 0 to %d", maxLoneRiderWaitMinutes)
	}
	if m.Deployment.Required && len(m.Deployment.Targets) == 0 {
		return errors.New("project manifest: deployment.required needs at least one target")
	}
	switch m.Security.Mode {
	case "", "off", "changed", "risk", "scheduled", "always":
	default:
		return fmt.Errorf("project manifest: invalid security mode %q", m.Security.Mode)
	}
	for name, l := range m.Routing.Lanes {
		if l.Harness == "" {
			return fmt.Errorf("project manifest: routing lane %q harness is required", name)
		}
	}
	if m.Routing.DefaultLane != "" {
		if _, ok := m.Routing.Lanes[m.Routing.DefaultLane]; !ok {
			return fmt.Errorf("project manifest: default lane %q is undefined", m.Routing.DefaultLane)
		}
	}
	if m.Routing.EscalateTo != "" {
		if _, ok := m.Routing.Lanes[m.Routing.EscalateTo]; !ok {
			return fmt.Errorf("project manifest: escalation lane %q is undefined", m.Routing.EscalateTo)
		}
	}
	return nil
}
func validateCommand(c Command) error {
	for _, a := range c {
		if strings.ContainsRune(a, '\x00') {
			return errors.New("command contains NUL")
		}
	}
	return nil
}
func (m Manifest) Capsule() string {
	var b strings.Builder
	b.WriteString("PROJECT RUNTIME\n")
	for _, s := range m.Services {
		fmt.Fprintf(&b, "- %s: kind=%s", s.Name, s.Kind)
		if s.Provider != "" {
			fmt.Fprintf(&b, " provider=%s", s.Provider)
		}
		if s.Environment != "" {
			fmt.Fprintf(&b, " env=%s", s.Environment)
		}
		if s.Location != "" {
			fmt.Fprintf(&b, " location=%s", s.Location)
		}
		if len(s.Env) > 0 {
			fmt.Fprintf(&b, " credentials=%s (injected; values withheld)", strings.Join(s.Env, ","))
		}
		if s.Endpoint != "" {
			fmt.Fprintf(&b, " endpoint=%s", s.Endpoint)
		}
		b.WriteByte('\n')
	}
	if m.Deployment.Required {
		b.WriteString("Delivery: production deployment is required; CI alone is insufficient.\n")
	} else {
		b.WriteString("Delivery: production deployment is not required by project policy.\n")
	}
	for _, t := range m.Deployment.Targets {
		fmt.Fprintf(&b, "- deploy %s (%s): %s\n", t.Name, t.Provider, strings.Join(t.Command, " "))
		if len(t.Verify) > 0 {
			fmt.Fprintf(&b, "  verify: %s\n", strings.Join(t.Verify, " "))
		}
	}
	return b.String()
}

func (s Security) NeedsDeep(changed []string) bool {
	if s.Mode == "always" || s.Mode == "scheduled" {
		return true
	}
	if s.Mode != "risk" {
		return false
	}
	for _, p := range changed {
		low := strings.ToLower(p)
		for _, t := range s.Triggers {
			if strings.Contains(low, strings.ToLower(t)) {
				return true
			}
		}
	}
	return false
}
