package routing

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type TaskClass string

const (
	Scout          TaskClass = "scout"
	Mechanical     TaskClass = "mechanical"
	Implementation TaskClass = "implementation"
	Architecture   TaskClass = "architecture"
	Review         TaskClass = "review"
	Verification   TaskClass = "verification"
	Debug          TaskClass = "debug"
	Migration      TaskClass = "migration"
	Deployment     TaskClass = "deployment"
	Security       TaskClass = "security"
	Rescue         TaskClass = "rescue"
)

type Assessment struct {
	Class                                          TaskClass
	Risk                                           string
	Complexity                                     string
	CheckedHarness, CheckedModel                   string
	IsVerification                                 bool
	Attempts                                       int
	ExplicitHarness, ExplicitModel, ExplicitEffort string
}

// ExecutionLane is a lane with its name attached: what a spawn actually runs.
type ExecutionLane struct{ Name, Harness, Model, Effort, Note string }

// ChooseExecution names the lane an assessment asks for. An explicit harness
// wins outright. A lane named after the class (scout, mechanical, ...) is used
// when the table defines one; high risk, a high-risk class, or a second
// attempt escalates, and escalation wins over a class-named lane; everything
// else runs on the default lane.
func ChooseExecution(a Assessment, lanes map[string]ExecutionLane, defaultLane, escalateTo string) ExecutionLane {
	if a.ExplicitHarness != "" {
		return ExecutionLane{Name: "explicit", Harness: a.ExplicitHarness, Model: a.ExplicitModel, Effort: a.ExplicitEffort}
	}
	name := defaultLane
	if a.Complexity == "narrow" {
		if _, ok := lanes[string(Mechanical)]; ok {
			name = string(Mechanical)
		}
	}
	if _, ok := lanes[string(a.Class)]; ok {
		name = string(a.Class)
	}
	if escalates(a) && escalateTo != "" {
		name = escalateTo
	}
	l := lanes[name]
	if l.Name == "" {
		l.Name = name
	}
	return l
}

func escalates(a Assessment) bool {
	return a.Risk == "high" || a.Complexity == "deep" || a.Class == Architecture || a.Class == Security || a.Class == Migration || a.Attempts >= 2
}

// Choice is what a spawn runs and why.
type Choice struct {
	ExecutionLane
	// Wanted is the lane the assessment asked for. It differs from Name only
	// when the usable check moved the spawn to another lane.
	Wanted string
	// Notes are the per-lane findings in the order the lanes were tried, so
	// the spawn line can say what was wanted, what ran, and why.
	Notes []string
}

// Usable reports whether a lane can run now, with a note saying what the
// evidence was either way. An empty note is not recorded.
type Usable func(ExecutionLane) (ok bool, note string)

// Choose checks the wanted lane and its declared fallbacks. Escalated work
// never falls back to an undeclared lane. No usable lane is an error naming
// the findings.
func Choose(a Assessment, t Table, usable Usable) (Choice, error) {
	if a.ExplicitHarness == "" && escalates(a) && t.EscalateTo == "" {
		return Choice{}, fmt.Errorf("no escalation lane configured for class=%s risk=%s", a.Class, a.Risk)
	}
	wanted := ChooseExecution(a, t.Lanes, t.DefaultLane, t.EscalateTo)
	c := Choice{ExecutionLane: wanted, Wanted: wanted.Name}
	if usable == nil && a.CheckedModel == "" {
		return c, nil
	}
	order := fallbackOrder(wanted.Name, t)
	if a.CheckedModel != "" {
		var different, same []string
		for _, name := range order {
			lane := t.Lanes[name]
			if a.CheckedHarness == lane.Harness && SameModel(lane.Harness, a.CheckedModel, lane.Model) {
				same = append(same, name)
			} else {
				different = append(different, name)
			}
		}
		order = append(different, same...)
	}
	for _, name := range order {
		lane := t.Lanes[name]
		if a.CheckedModel != "" && (lane.Model == "" || lane.Model == "default") {
			c.Notes = append(c.Notes, name+": verification requires an explicit model")
			continue
		}
		if a.ExplicitModel != "" && lane.Harness != wanted.Harness {
			c.Notes = append(c.Notes, name+": an explicit model stays on "+wanted.Harness)
			continue
		}
		if a.ExplicitModel != "" && lane.Model != a.ExplicitModel {
			c.Notes = append(c.Notes, name+": an explicit model cannot be replaced")
			continue
		}
		ok, note := true, ""
		if usable != nil {
			ok, note = usable(lane)
		}
		if note != "" {
			c.Notes = append(c.Notes, name+": "+note)
		}
		if ok {
			c.ExecutionLane = lane
			return c, nil
		}
	}
	return c, fmt.Errorf("no usable lane: %s", strings.Join(c.Notes, "; "))
}

// fallbackOrder uses only the capability ordering declared by the policy.
// Model names and unrelated lanes provide no evidence of equivalence. The
// last resort lane comes after every other lane, for the lanes it names.
func fallbackOrder(wanted string, t Table) []string {
	order := []string{wanted}
	seen := map[string]bool{wanted: true}
	add := func(name string) {
		if _, ok := t.Lanes[name]; ok && !seen[name] {
			order = append(order, name)
			seen[name] = true
		}
	}
	for _, name := range t.Fallbacks[wanted] {
		add(name)
	}
	if wanted == t.EscalateTo {
		return order
	}
	add(t.DefaultLane)
	add(t.EscalateTo)
	if slices.Contains(t.LastResort.For, wanted) {
		add(t.LastResort.Lane)
	}
	return order
}

// The classes a brief can ask for, as phrases matched against the ask only.
// Every pattern is a whole word or phrase: "auth" alone matched "author",
// "oauth" and the Authentication boilerplate in every generated brief, so
// every brief used to read as high-risk security work. A migration is asked
// for when the brief says to add, write, apply or run one, or to migrate
// something; one mentioned in passing ("advanced by triggers (migration
// 257)") is not. A rename, investigation, audit or diagnosis is asked for
// only when it leads a sentence or list item: "Rename X to Y" is, while "the
// rename sweep" in a bug report, "add a rename action" and "add an audit log"
// are not.
var (
	securityAsk     = regexp.MustCompile(`\b(security|vulnerabilit(y|ies)|exploit|cve-\d+|xss|csrf|sql injection|access control|stripe|billing|payment (flow|processing|link)s?)\b`)
	migrationAsk    = regexp.MustCompile(`\b(add|write|create|generate|apply|run|ship|land|author|commit)\b[^.;\n]{0,60}\bmigrations?\b|\bmigrate\b`)
	architectureAsk = regexp.MustCompile(`\b(architecture|architectural|rearchitect)\b`)
	rescueAsk       = regexp.MustCompile(`\b(rescue|salvage)\b`)
	scoutAsk        = regexp.MustCompile(`(?:^|[\n.!?:]|[-*]\s)\s*(investigate|investigation|audit|diagnose|diagnosis)\b|\b(scout|feasibility)\b`)
	debugAsk        = regexp.MustCompile(`\b(fix|fixes|bug|bugs|regression|regressions|crash|crashes|broken|failing|root[- ]cause)\b`)
	deploymentAsk   = regexp.MustCompile(`\b(deploy|deploys|deployment|redeploy)\b`)
	reviewAsk       = regexp.MustCompile(`\breview\b[^.;\n]{0,30}\b(pr|prs|pull requests?|diff|branch|changes?|code|merges?)\b`)
	verificationAsk = regexp.MustCompile(`^\s*(?:[-*]\s+|\d+[.)]\s+)?(?:(?:independently\s+)?(?:verify|validate)|independent verification)\b`)
	readAsk         = regexp.MustCompile(`^\s*(?:[-*]\s+|\d+[.)]\s+)?(search|read|summarize)\b`)
	mechanicalAsk   = regexp.MustCompile(`(?:^|[\n.!?:]|[-*]\s)\s*rename\b[^.,;\n]{0,50}\b(to|as|into)\b|\b(mechanical|typos?)\b|\bdocs?[- ]only\b`)
	narrowAsk       = regexp.MustCompile(`\b(narrow|single[- ]file|tightly specified|mechanical)\b`)
	deepAsk         = regexp.MustCompile(`\b(complex|cross[- ]cutting|multi[- ]stage)\b`)

	kindLine  = regexp.MustCompile(`(?m)^kind:\s*(\S+)`)
	taskLine  = regexp.MustCompile(`(?m)^## task(?:[ \t]+[^\n]*)?\n`)
	codeSpan  = regexp.MustCompile("`[^`\n]*`")
	pathToken = regexp.MustCompile(`\S*/\S*`)
)

// droppedSections are headings whose text is not the ask: what not to do,
// and the boilerplate every generated brief carries, how its work is
// verified included.
var droppedSections = []string{"constraints", "verification", "authentication", "commits", "delivery", "non-goals", "out of scope"}

// Classify reads what a brief asks for and freezes it into a class and risk.
//
// The Delivery kind decides scout outright: the CEO already classified a
// scout when briefing it, and a ship never becomes a scout because its task
// says "investigate". Otherwise only the ask is read: the sections that say
// what not to do (Constraints) and the generated boilerplate (Verification,
// Authentication, Commits, Delivery) are dropped, as are code spans and paths,
// so a brief that says "do not touch billing" or reads docs/architecture.md
// is not billing or architecture work. High-risk classes are matched first,
// then the cheaper ones, and the default is ordinary implementation.
//
// ponytail: keyword rules over the ask, not a model call. The ceiling is a
// brief whose ask names another class's subject in passing ("keep the
// security scan green"); the upgrade is a small classifier model behind the
// same Assessment, with these rules as its test set.
func Classify(brief string) Assessment {
	a := Assessment{Class: Implementation, Risk: "normal", Complexity: "normal"}
	kind := deliveryKind(brief)
	ask := AskText(brief)
	taskAsk := ask
	if heading := taskLine.FindStringIndex(ask); heading != nil {
		taskAsk, _, _ = strings.Cut(ask[heading[1]:], "\n## ")
	}
	a.IsVerification = verificationAsk.MatchString(taskAsk)
	if deepAsk.MatchString(ask) {
		a.Complexity = "deep"
	} else if narrowAsk.MatchString(ask) {
		a.Complexity = "narrow"
	}
	switch {
	case securityAsk.MatchString(ask):
		a.Class, a.Risk = Security, "high"
	case migrationAsk.MatchString(ask):
		a.Class, a.Risk = Migration, "high"
	case architectureAsk.MatchString(ask):
		a.Class, a.Risk = Architecture, "high"
	case rescueAsk.MatchString(ask):
		a.Class, a.Risk = Rescue, "high"
	case kind == "" && scoutAsk.MatchString(ask):
		a.Class = Scout
	case a.IsVerification:
		a.Class = Verification
	case reviewAsk.MatchString(ask):
		a.Class = Review
	case kind == "" && readAsk.MatchString(taskAsk):
		a.Class = Scout
	case debugAsk.MatchString(ask):
		a.Class = Debug
	case deploymentAsk.MatchString(ask):
		a.Class = Deployment
	case mechanicalAsk.MatchString(ask):
		a.Class = Mechanical
	}
	if kind == "scout" {
		a.Class = Scout
	}
	return a
}

// deliveryKind reads the "kind:" line a generated brief's Delivery section
// carries, lowercased, or "" when the brief has none.
func deliveryKind(brief string) string {
	m := kindLine.FindStringSubmatch(brief)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

// AskText is the brief lowercased with the dropped sections, code spans and
// path tokens removed: the words that say what the brief asks for.
func AskText(brief string) string {
	var kept []string
	drop := false
	for _, line := range strings.Split(strings.ReplaceAll(brief, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			heading := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "## ")))
			drop = false
			for _, name := range droppedSections {
				if strings.HasPrefix(heading, name) {
					drop = true
				}
			}
		}
		if !drop {
			kept = append(kept, line)
		}
	}
	text := strings.ToLower(strings.Join(kept, "\n"))
	text = codeSpan.ReplaceAllString(text, " ")
	return pathToken.ReplaceAllString(text, " ")
}
