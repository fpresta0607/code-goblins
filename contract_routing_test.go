package codegoblins

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestSharedCoreFitsTheSmallestHarnessAndRoutesItsProcedures(t *testing.T) {
	core, err := fs.ReadFile(Contract, "AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(core) >= 30*1024 {
		t.Errorf("AGENTS.md is %d bytes; keep the complete shared core below 30 KiB", len(core))
	}
	coreRoutes := localReferences("AGENTS.md", core)
	for _, topic := range []string{"dispatch", "authentication", "worktrees", "services", "supervision", "delivery", "decisions", "afk", "home", "root-issues"} {
		t.Run(topic, func(t *testing.T) {
			name := "docs/contract/" + topic + ".md"
			if !slices.Contains(coreRoutes, contractReference{file: name}) {
				t.Errorf("the core has no discoverable route to %s", topic)
			}
			if _, err := fs.Stat(Contract, name); err != nil {
				t.Errorf("the binary does not ship %s: %v", name, err)
			}
			skill := shipped(t, "ceo-"+topic)
			header, _, isClosed := strings.Cut(strings.TrimPrefix(skill, "---\n"), "\n---\n")
			if !strings.HasPrefix(skill, "---\n") || !isClosed {
				t.Fatal("skill discovery metadata is missing or unclosed")
			}
			var metadata struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}
			if err := yaml.Unmarshal([]byte(header), &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.Name != "ceo-"+topic || strings.TrimSpace(metadata.Description) == "" {
				t.Errorf("invalid skill discovery metadata: %+v", metadata)
			}
		})
	}
}

func contractInventoryOwners(t *testing.T) map[string]contractReference {
	t.Helper()
	inventory, err := fs.ReadFile(Contract, "docs/contract/ownership.md")
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]contractReference{}
	isSectionInventory := false
	for _, line := range strings.Split(string(inventory), "\n") {
		if strings.HasPrefix(line, "## ") {
			isSectionInventory = strings.TrimSpace(line[3:]) == "Section inventory"
		}
		if !isSectionInventory || !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|\r"), "|")
		if len(cells) != 2 {
			t.Fatalf("invalid section inventory row: %s", line)
		}
		references := localReferences("docs/contract/ownership.md", []byte(cells[1]))
		if len(references) == 0 {
			continue
		}
		section := strings.TrimSpace(cells[0])
		if _, exists := owners[section]; exists || len(references) != 1 {
			t.Fatalf("section %q must have exactly one owner", section)
		}
		owners[section] = references[0]
	}
	return owners
}

func TestRoutedContractKeepsAuthorityAndCustodyBoundaries(t *testing.T) {
	owners := contractInventoryOwners(t)
	want := map[string]contractReference{}
	for file, sections := range map[string][]string{
		"AGENTS.md":                                          {"Prime directives", "The loop: ask away → done", "Secondmates", "Escalation", "Cut from this build", "Microsoft Defender", "Memory", "Restart is a non-event"},
		"docs/contract/dispatch.md":                          {"Dispatching", "Heavy local runs", "Dispatch policy"},
		"docs/contract/dispatch-brief.md":                    {"Briefing and checking the area"},
		"docs/contract/dispatch-workers.md":                  {"Helper goblins", "Goblin names", "Naming a project", "Switching a running goblin"},
		"docs/contract/dispatch-idle.md":                     {"The fleet never idles"},
		"docs/contract/dispatch-pausing.md":                  {"Pausing and automatic resume"},
		"docs/contract/dispatch-resume.md":                   {"Resume order and admission"},
		"docs/contract/dispatch-routing.md":                  {"Model routing"},
		"docs/contract/authentication.md":                    {"Project authentication", "The credential store", "Fetching keys with the browser", "A browser step only he can take"},
		"docs/contract/authentication-credentials.md":        {"Credentials by need"},
		"docs/contract/authentication-sandbox.md":            {"The credential gate and the sandbox", "Status words are earned"},
		"docs/contract/worktrees.md":                         {"Project worktree environment", "Share caches, never share materialized environments", "A release a week old, never a fresher one", "Code that runs at every Python start"},
		"docs/contract/services.md":                          {"Project local services"},
		"docs/contract/delivery.md":                          {"Delivery"},
		"docs/contract/delivery-ci.md":                       {"What CI runs", "The board's render budget"},
		"docs/contract/delivery-merge-trains.md":             {"Merge trains"},
		"docs/contract/delivery-train-landing.md":            {"When a train run is red"},
		"docs/contract/supervision.md":                       {"Supervision"},
		"docs/contract/supervision-watched-work.md":          {"Watched processes and worker wakes"},
		"docs/contract/supervision-restart-and-allowance.md": {"Restart, resource and allowance wakes"},
		"docs/contract/supervision-ci-and-pull-requests.md":  {"CI, pull request and supervisor wakes"},
		"docs/contract/supervision-session.md":               {"The CEO's own session"},
		"docs/contract/decisions.md":                         {"Reporting surface", "User decisions on the board"},
		"docs/contract/decisions-deliveries.md":              {"Deliveries, answers and run requests"},
		"docs/contract/afk.md":                               {"AFK mode"},
		"docs/contract/root-issues.md":                       {"Root issues"},
		"docs/contract/home.md":                              {"The CEO home"},
		"docs/contract/home-janitor.md":                      {"The janitor"},
		"docs/contract/home-janitor-caches.md":               {"Cache trimming and disk reports"},
		"docs/contract/defender.md":                          {"Working quietly beside Microsoft Defender"},
		"docs/contract/memory.md":                            {"Startup memory and retrieval", "Owners and startup", "Rulings by scope", "Catalog schema", "Budgets and exceptions", "Lossless planning and pinned offload"},
	} {
		for _, section := range sections {
			want[section] = contractReference{file, headingAnchor(section)}
		}
	}
	if !maps.Equal(owners, want) {
		t.Errorf("section ownership differs from the pre-extraction inventory:\ngot %v\nwant %v", owners, want)
	}
}

func TestEveryExtractedSectionHasAnInventoryOwner(t *testing.T) {
	owners := contractInventoryOwners(t)
	for section, owner := range owners {
		body, err := fs.ReadFile(Contract, owner.file)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(headingAnchors(body), owner.anchor) {
			t.Errorf("section %q has no destination at %s#%s", section, owner.file, owner.anchor)
		}
	}
	entries, err := fs.ReadDir(Contract, "docs/contract")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "ownership.md" {
			continue
		}
		file := path.Join("docs/contract", entry.Name())
		body, err := fs.ReadFile(Contract, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, heading := range markdownHeading.FindAllStringSubmatch(string(body), -1) {
			section := strings.TrimSpace(heading[1])
			if owners[section] != (contractReference{file, headingAnchor(section)}) {
				t.Errorf("unlisted section %q in %s", section, file)
			}
		}
	}
}

// A skill and goblins help contract enter a contract at its first file, so
// each file it continues in, named <first>-<topic>.md, is linked from there.
func TestEveryContinuationFileIsRoutedFromItsContractEntry(t *testing.T) {
	files, err := fs.Glob(Contract, "docs/contract/*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		stem := strings.TrimSuffix(path.Base(file), ".md")
		for index, character := range stem {
			if character != '-' {
				continue
			}
			entry := path.Join("docs/contract", stem[:index]+".md")
			body, err := fs.ReadFile(Contract, entry)
			if err != nil {
				continue
			}
			if !slices.ContainsFunc(localReferences(entry, body), func(reference contractReference) bool { return reference.file == file }) {
				t.Errorf("%s continues the %s contract but %s does not link to it", file, entry, entry)
			}
			break
		}
	}
}
