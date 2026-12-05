// Package cloudplace chooses where a task runs among the cloud places beside
// this PC and the machines that work for its board (#3400,
// docs/plans/2026-12-03-cloud-places-design.md): a Claude Code cloud session,
// a Codex cloud task or a GitHub-hosted runner.
package cloudplace

import (
	"cmp"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// Task is what the chooser reads of one task.
type Task struct {
	// RunsOn is its project's Runs on, and ByHand the place its brief's
	// Delivery section names on a place: line, which wins.
	RunsOn string
	ByHand string
	// Repository is the GitHub repository its work lands in.
	Repository Repository
	// Issue is the address of the GitHub issue it claims, its only ask a
	// cloud place is sent, or "" for none.
	Issue string
	// Mode is its delivery mode, Need what its brief's Authentication
	// section asks for, and HasServices whether its project runs local
	// services.
	Mode        string
	Need        auth.Need
	HasServices bool
}

// Repository is what GitHub says of a task's repository: whether anyone may
// read it, its default branch and whether that branch refuses a direct push.
// A zero Name is a repository that could not be read.
type Repository struct {
	Name          string
	IsPublic      bool
	DefaultBranch string
	IsProtected   bool
}

// Room is whether a place can take a task now, and the words that say why.
type Room struct {
	IsOpen  bool
	Why     string
	Account string
}

// Choice is where a task runs: a cloud place, fleetlink.ThisPC when it
// cannot leave, or no place while it waits for room. The zero Choice is a
// task the chooser leaves to Runs on's Where.
type Choice struct {
	Place     string
	Why       string
	IsWaiting bool
}

// Choose is where task runs, given the room at each cloud place. A task
// whose wanted place, the one named by hand or else its project's, is no
// cloud place is not the chooser's. One that cannot leave stays on this PC.
// Otherwise the first place in the rule's order with room takes it, and
// with none it waits, saying why for each place it tried.
func Choose(task Task, rooms map[string]Room) Choice {
	wanted := cmp.Or(task.ByHand, task.RunsOn)
	if !fleetlink.IsCloud(wanted) {
		return Choice{}
	}
	if why := staysBecause(task); why != "" {
		return Choice{Place: fleetlink.ThisPC, Why: why}
	}
	candidates := []string{wanted}
	if wanted == fleetlink.Cloud {
		candidates = []string{fleetlink.ClaudeCloud, fleetlink.CodexCloud}
		if task.Repository.IsPublic {
			candidates = []string{fleetlink.GitHubRunner, fleetlink.ClaudeCloud, fleetlink.CodexCloud}
		}
	}
	var short []string
	for _, place := range candidates {
		room, isRead := rooms[place]
		switch {
		case place == fleetlink.GitHubRunner && !task.Repository.IsPublic:
			room = Room{Why: "a private repository never runs on a GitHub-hosted runner, whose minutes it would bill"}
		case !isRead:
			room = Room{Why: "its room was not read"}
		}
		if room.IsOpen {
			return Choice{Place: place, Why: describe(task) + "; " + room.Why}
		}
		short = append(short, place+": "+room.Why)
	}
	return Choice{Why: "No cloud place has room: " + strings.Join(short, "; "), IsWaiting: true}
}

// staysBecause is why task cannot leave this PC, or "" when it can.
func staysBecause(task Task) string {
	var others []string
	for _, service := range task.Need.Services {
		if service != "github" {
			others = append(others, service)
		}
	}
	switch {
	case task.Repository.Name == "":
		return "Its repository on GitHub is not known, so no cloud place can reach it"
	case task.HasServices:
		return "Its project runs local services, which no cloud place has"
	case task.Mode == "local-only":
		return "Its delivery mode is local-only, so its work is never published"
	case task.Need.IsUnstated || task.Need.IsMCPUnstated:
		return "Its brief does not say which credentials and MCP servers it needs"
	case len(task.Need.MCPServers) > 0:
		return "Its brief names MCP server " + strings.Join(task.Need.MCPServers, ", ") + ", which no cloud place holds"
	case len(others) > 0:
		return "Its brief names credentials for " + strings.Join(others, ", ") + ", which no cloud place holds"
	case task.Issue == "":
		return "It claims no GitHub issue, the only ask a cloud place is sent"
	case !task.Repository.IsProtected:
		return "Its repository's default branch " + task.Repository.DefaultBranch + " takes a direct push, which nothing would stop a cloud place making"
	}
	return ""
}

// describe names the task's repository's kind and the issue it claims, as
// the reason a place took it begins.
func describe(task Task) string {
	kind := "private repository"
	if task.Repository.IsPublic {
		kind = "public repository"
	}
	return kind + "; issue #" + task.Issue[strings.LastIndex(task.Issue, "/")+1:]
}
