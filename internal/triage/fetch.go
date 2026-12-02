package triage

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
)

const issueQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){
number title body state
closedByPullRequestsReferences(first:10,includeClosedPrs:true){nodes{...pull}}
timelineItems(first:100,itemTypes:[CROSS_REFERENCED_EVENT]){nodes{...on CrossReferencedEvent{source{...pull}}}}
}}}
fragment pull on PullRequest{number title body merged mergedAt repository{nameWithOwner} files(first:25){nodes{path}}}`

const searchQuery = `query($q:String!){search(type:ISSUE,first:6,query:$q){nodes{...on Issue{number title state}}}}`

// titleWord is a word of a title worth searching other titles for.
var titleWord = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]{3,}`)

type pullNode struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Merged     bool   `json:"merged"`
	MergedAt   string `json:"mergedAt"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	Files struct {
		Nodes []struct {
			Path string `json:"path"`
		} `json:"nodes"`
	} `json:"files"`
}

// Fetch reads one issue's case from GitHub: its words, the merged pull
// requests of its own repository that mention it, oldest first, and the
// open issues GitHub's search finds by the words of its title.
func Fetch(ctx context.Context, github *githubapi.Client, repository string, number int) (Case, error) {
	owner, name, isNamed := strings.Cut(repository, "/")
	if !isNamed || owner == "" || name == "" || strings.Contains(name, "/") {
		return Case{}, fmt.Errorf("%q is not an owner/repository name", repository)
	}
	var answer struct {
		Repository struct {
			Issue *struct {
				Number int    `json:"number"`
				Title  string `json:"title"`
				Body   string `json:"body"`
				State  string `json:"state"`
				Closed struct {
					Nodes []pullNode `json:"nodes"`
				} `json:"closedByPullRequestsReferences"`
				Timeline struct {
					Nodes []struct {
						Source *pullNode `json:"source"`
					} `json:"nodes"`
				} `json:"timelineItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := github.GraphQL(ctx, issueQuery, map[string]any{"owner": owner, "name": name, "number": number}, &answer); err != nil {
		return Case{}, fmt.Errorf("issue %s#%d could not be read: %w", repository, number, err)
	}
	issue := answer.Repository.Issue
	if issue == nil {
		return Case{}, fmt.Errorf("issue %s#%d was not found", repository, number)
	}
	if issue.State != "OPEN" {
		return Case{}, fmt.Errorf("issue %s#%d is %s, and triage reads open issues only", repository, number, strings.ToLower(issue.State))
	}
	c := Case{Repository: repository, Number: issue.Number, Title: issue.Title, Body: issue.Body}
	pulls := issue.Closed.Nodes
	for _, node := range issue.Timeline.Nodes {
		if node.Source != nil {
			pulls = append(pulls, *node.Source)
		}
	}
	for _, pull := range pulls {
		if !pull.Merged || !strings.EqualFold(pull.Repository.NameWithOwner, repository) || slices.ContainsFunc(c.MergedPullRequests, func(seen PullRequest) bool { return seen.Number == pull.Number }) {
			continue
		}
		merged := PullRequest{Number: pull.Number, Title: pull.Title, MergedAt: pull.MergedAt, Body: pull.Body}
		for _, file := range pull.Files.Nodes {
			merged.Files = append(merged.Files, file.Path)
		}
		c.MergedPullRequests = append(c.MergedPullRequests, merged)
	}
	slices.SortStableFunc(c.MergedPullRequests, func(a, b PullRequest) int { return strings.Compare(a.MergedAt, b.MergedAt) })
	similar, err := searchSimilar(ctx, github, repository, issue.Number, issue.Title)
	if err != nil {
		return Case{}, err
	}
	c.SimilarIssues = similar
	return c, nil
}

// searchSimilar asks GitHub's search for the open issues of repository whose
// words share any of title's longer words, leaving the issue itself out.
func searchSimilar(ctx context.Context, github *githubapi.Client, repository string, number int, title string) ([]Issue, error) {
	var words []string
	for _, word := range titleWord.FindAllString(title, -1) {
		word = strings.ToLower(word)
		if !slices.Contains(words, word) && len(words) < 6 {
			words = append(words, word)
		}
	}
	if len(words) == 0 {
		return nil, nil
	}
	var answer struct {
		Search struct {
			Nodes []Issue `json:"nodes"`
		} `json:"search"`
	}
	query := fmt.Sprintf("repo:%s is:issue is:open %s", repository, strings.Join(words, " OR "))
	if err := github.GraphQL(ctx, searchQuery, map[string]any{"q": query}, &answer); err != nil {
		return nil, fmt.Errorf("issues like %s#%d could not be searched: %w", repository, number, err)
	}
	var similar []Issue
	for _, found := range answer.Search.Nodes {
		if found.Number != 0 && found.Number != number && len(similar) < maxSimilar {
			similar = append(similar, found)
		}
	}
	return similar, nil
}
