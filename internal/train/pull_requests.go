package train

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
)

// pullRequestFields selects what Riders, a train and the supervisor read of a
// pull request in GitHub's GraphQL API: the fields PullRequest holds, the
// pull requests in any state whose head its head branch is, and the check
// rollup of its head as gh's own query asks for it, with the branch each check
// suite ran for, which NewestChecks reads, and how its workflow run ended,
// which UnfinishedRuns reads. The head branch's pull requests are
// a nested connection, which GitHub charges once for every pull request a
// list may return: a dry run of listPullRequestsQuery on 3 Dec 2026 cost 5
// points with it and 4 without.
const pullRequestFields = `number url title headRefName headRefOid baseRefName isDraft isCrossRepository mergeable reviewDecision author{login} headRef{associatedPullRequests(first:2,states:[OPEN,CLOSED,MERGED]){nodes{number}}} labels(first:100){nodes{name}} timelineItems(itemTypes:[LABELED_EVENT],last:100){nodes{...on LabeledEvent{label{name}}}} commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){pageInfo{hasNextPage endCursor} nodes{` + rollupEntry + `}}}}}}`

// rollupEntry selects one entry of a head's check rollup.
const rollupEntry = `__typename ...on CheckRun{id databaseId name status conclusion startedAt completedAt detailsUrl checkSuite{id databaseId app{databaseId} commit{oid} repository{nameWithOwner} branch{name} status conclusion workflowRun{id databaseId runAttempt event url file{path repositoryName} workflow{id databaseId name}}}} ...on StatusContext{context state targetUrl createdAt}`

const listPullRequestsQuery = `query($owner:String!,$name:String!,$base:String,$head:String){repository(owner:$owner,name:$name){pullRequests(states:OPEN,baseRefName:$base,headRefName:$head,first:100,orderBy:{field:CREATED_AT,direction:DESC}){nodes{` + pullRequestFields + `}}}}`

// ViewPullRequestQuery reads one pull request with its state and merge
// readiness, for the callers that judge a head's check rollup themselves.
const ViewPullRequestQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){state mergeStateStatus ` + pullRequestFields + `}}}`

// RollupPageQuery reads the page of the pull request's head check rollup that
// follows $after, with what pullRequestFields asks of each entry, and the head
// it belongs to.
const RollupPageQuery = `query($owner:String!,$name:String!,$number:Int!,$after:String!){repository(owner:$owner,name:$name){pullRequest(number:$number){headRefOid commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{` + rollupEntry + `}}}}}}}}}`

// GraphPullRequest is a pull request as GitHub's GraphQL API gives the
// fields pullRequestFields selects.
type GraphPullRequest struct {
	Number            int    `json:"number"`
	URL               string `json:"url"`
	Title             string `json:"title"`
	State             string `json:"state"`
	HeadRefName       string `json:"headRefName"`
	HeadRefOid        string `json:"headRefOid"`
	BaseRefName       string `json:"baseRefName"`
	IsDraft           bool   `json:"isDraft"`
	IsCrossRepository bool   `json:"isCrossRepository"`
	Mergeable         string `json:"mergeable"`
	MergeStateStatus  string `json:"mergeStateStatus"`
	ReviewDecision    string `json:"reviewDecision"`
	// HeadRef is the pull request's head branch, nil when it is deleted, with
	// the first two pull requests in any state whose head it is.
	HeadRef *struct {
		AssociatedPullRequests struct {
			Nodes []struct {
				Number int `json:"number"`
			} `json:"nodes"`
		} `json:"associatedPullRequests"`
	} `json:"headRef"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	Labels struct {
		Nodes []Label `json:"nodes"`
	} `json:"labels"`
	// Labelled is the pull request's label history: each label put on it,
	// the last 100 of them.
	Labelled struct {
		Nodes []labelEvent `json:"nodes"`
	} `json:"timelineItems"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					Contexts struct {
						Nodes    []GraphCheck `json:"nodes"`
						PageInfo *struct {
							HasNextPage *bool  `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// GraphCheck is one entry of a head's check rollup as GitHub's GraphQL API
// gives it: a check run, with a status and a conclusion, or a commit
// status, with a state.
type GraphCheck struct {
	NodeID      string `json:"id"`
	DatabaseID  int64  `json:"databaseId"`
	Kind        string `json:"__typename"`
	Name        string `json:"name"`
	Context     string `json:"context"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion"`
	State       string `json:"state"`
	StartedAt   string `json:"startedAt"`
	CompletedAt string `json:"completedAt"`
	CreatedAt   string `json:"createdAt"`
	DetailsURL  string `json:"detailsUrl"`
	TargetURL   string `json:"targetUrl"`
	CheckSuite  struct {
		NodeID     string `json:"id"`
		DatabaseID int64  `json:"databaseId"`
		App        struct {
			DatabaseID int64 `json:"databaseId"`
		} `json:"app"`
		Commit struct {
			OID string `json:"oid"`
		} `json:"commit"`
		Repository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
		// Branch is the branch the suite ran for, nil when GitHub does not
		// name one.
		Branch *struct {
			Name string `json:"name"`
		} `json:"branch"`
		// Status and Conclusion are the suite's, which for a GitHub Actions
		// suite are its workflow run's.
		Status      string `json:"status"`
		Conclusion  string `json:"conclusion"`
		WorkflowRun *struct {
			NodeID     string `json:"id"`
			DatabaseID int64  `json:"databaseId"`
			RunAttempt int    `json:"runAttempt"`
			Event      string `json:"event"`
			URL        string `json:"url"`
			File       *struct {
				Path           string `json:"path"`
				RepositoryName string `json:"repositoryName"`
			} `json:"file"`
			Workflow struct {
				NodeID     string `json:"id"`
				DatabaseID int64  `json:"databaseId"`
				Name       string `json:"name"`
			} `json:"workflow"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`
}

// Check is the entry as gh's check rollup gave it, which a train's record
// keeps: a commit status starts when it was set.
func (c GraphCheck) Check() Check {
	check := Check{Kind: c.Kind, Name: c.Name, Context: c.Context, Status: c.Status, Conclusion: c.Conclusion, State: c.State, DetailsURL: c.DetailsURL, TargetURL: c.TargetURL, StartedAt: c.StartedAt, CompletedAt: c.CompletedAt}
	check.WorkflowName = c.WorkflowName()
	// Keep ordinary source checks byte-equivalent to their saved proof.
	if c.Kind == "CheckRun" && c.Name == nativeAttestationName {
		check.DatabaseID, check.NodeID = c.DatabaseID, c.NodeID
		check.SuiteID, check.SuiteNodeID, check.AppID = c.CheckSuite.DatabaseID, c.CheckSuite.NodeID, c.CheckSuite.App.DatabaseID
		check.Repository, check.HeadSHA = c.CheckSuite.Repository.NameWithOwner, c.CheckSuite.Commit.OID
		if run := c.CheckSuite.WorkflowRun; run != nil {
			check.RunID, check.RunNodeID, check.RunAttempt, check.Event = run.DatabaseID, run.NodeID, run.RunAttempt, run.Event
			check.WorkflowID, check.WorkflowNodeID = run.Workflow.DatabaseID, run.Workflow.NodeID
			if run.File != nil {
				check.WorkflowPath, check.WorkflowRepository = run.File.Path, run.File.RepositoryName
			}
		}
	}
	if c.Kind == "StatusContext" {
		check.StartedAt = c.CreatedAt
	}
	return check
}

// WorkflowName names the GitHub Actions workflow a check run belongs to, and
// is empty for another app's check, such as GitGuardian's, and for a commit
// status.
func (c GraphCheck) WorkflowName() string {
	if c.CheckSuite.WorkflowRun == nil {
		return ""
	}
	return c.CheckSuite.WorkflowRun.Workflow.Name
}

// Rollup is the check rollup of the pull request's head, every entry, the
// draft job's check too.
func (p GraphPullRequest) Rollup() []GraphCheck {
	var rollup []GraphCheck
	for _, node := range p.Commits.Nodes {
		if node.Commit.StatusCheckRollup != nil {
			rollup = append(rollup, node.Commit.StatusCheckRollup.Contexts.Nodes...)
		}
	}
	return rollup
}

// NextRollupPage is the cursor after the head check rollup's last read page,
// when GitHub says another page follows it and names where it starts.
func (p GraphPullRequest) NextRollupPage() (string, bool) {
	for _, node := range p.Commits.Nodes {
		if rollup := node.Commit.StatusCheckRollup; rollup != nil {
			if page := rollup.Contexts.PageInfo; page != nil && page.HasNextPage != nil && *page.HasNextPage && page.EndCursor != "" {
				return page.EndCursor, true
			}
		}
	}
	return "", false
}

// AddRollupPage adds the entries of page, the rollup page RollupPageQuery
// read of the same head, to the pull request's, with page's page info.
func (p *GraphPullRequest) AddRollupPage(page GraphPullRequest) {
	for index := range p.Commits.Nodes {
		rollup := p.Commits.Nodes[index].Commit.StatusCheckRollup
		if rollup == nil {
			continue
		}
		for _, node := range page.Commits.Nodes {
			if next := node.Commit.StatusCheckRollup; next != nil {
				rollup.Contexts.Nodes = append(rollup.Contexts.Nodes, next.Contexts.Nodes...)
				rollup.Contexts.PageInfo = next.Contexts.PageInfo
			}
		}
	}
}

func (p GraphPullRequest) completeChecks() bool {
	for _, node := range p.Commits.Nodes {
		if rollup := node.Commit.StatusCheckRollup; rollup != nil {
			page := rollup.Contexts.PageInfo
			if page == nil || page.HasNextPage == nil || *page.HasNextPage {
				return false
			}
		}
	}
	return true
}

// Checks is the head's newest checks (NewestChecks) as a train reads them:
// a check a newer run superseded keeps no pull request off a train (#3156).
func (p GraphPullRequest) Checks() Checks {
	checks := Checks{}
	for _, entry := range p.NewestChecks() {
		checks = append(checks, entry.Check())
	}
	return checks
}

// PullRequest is the pull request as Riders reads it. Whether its
// repository's pull requests land held is the repository's to say, so
// LandsHeld is left for the reader that knows the repository to set.
func (p GraphPullRequest) PullRequest() PullRequest {
	pr := PullRequest{Number: p.Number, URL: p.URL, Title: p.Title, HeadRefName: p.HeadRefName, HeadRefOid: p.HeadRefOid, BaseRefName: p.BaseRefName, IsDraft: p.IsDraft, IsCrossRepository: p.IsCrossRepository, Mergeable: p.Mergeable, ReviewDecision: p.ReviewDecision, Labels: p.Labels.Nodes, Checks: p.Checks(), Workflows: p.sourceWorkflows(), IsCheckRollupIncomplete: !p.completeChecks()}
	for _, run := range p.UnfinishedRuns() {
		pr.UnfinishedRuns = append(pr.UnfinishedRuns, run.String())
	}
	pr.Author.Login = p.Author.Login
	pr.HasCarriedHold = isHeld(pr) || slices.ContainsFunc(p.Labelled.Nodes, func(event labelEvent) bool { return strings.EqualFold(event.Label.Name, HoldLabel) })
	return pr
}

// labelEvent is one label put on a pull request.
type labelEvent struct {
	Label Label `json:"label"`
}

// ListPullRequests lists the first 100 open pull requests of repository,
// owner/name, newest first, as gh pr list does: those into base and from
// head, each only when it is not empty.
func ListPullRequests(ctx context.Context, github *githubapi.Client, repository, base, head string) ([]GraphPullRequest, error) {
	owner, name, isFull := strings.Cut(repository, "/")
	if !isFull || owner == "" || name == "" {
		return nil, fmt.Errorf("%q is not an owner/name repository", repository)
	}
	variables := map[string]any{"owner": owner, "name": name}
	if base != "" {
		variables["base"] = base
	}
	if head != "" {
		variables["head"] = head
	}
	var data struct {
		Repository *struct {
			PullRequests *struct {
				Nodes []GraphPullRequest `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	if err := github.GraphQL(ctx, listPullRequestsQuery, variables, &data); err != nil {
		return nil, err
	}
	if data.Repository == nil || data.Repository.PullRequests == nil {
		return nil, fmt.Errorf("GitHub listed no open pull requests of %s", repository)
	}
	return data.Repository.PullRequests.Nodes, nil
}

// viewPullRequest reads the pull request at url, a github.com pull request's
// address, with its state and merge readiness.
func viewPullRequest(ctx context.Context, github *githubapi.Client, url string) (GraphPullRequest, error) {
	parts := strings.Split(strings.TrimPrefix(url, "https://github.com/"), "/")
	number, err := strconv.Atoi(parts[len(parts)-1])
	if !strings.HasPrefix(url, "https://github.com/") || len(parts) != 4 || parts[0] == "" || parts[1] == "" || parts[2] != "pull" || err != nil {
		return GraphPullRequest{}, fmt.Errorf("%s is not a github.com pull request's address", url)
	}
	var data struct {
		Repository *struct {
			PullRequest *GraphPullRequest `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := github.GraphQL(ctx, ViewPullRequestQuery, map[string]any{"owner": parts[0], "name": parts[1], "number": number}, &data); err != nil {
		return GraphPullRequest{}, err
	}
	if data.Repository == nil || data.Repository.PullRequest == nil {
		return GraphPullRequest{}, fmt.Errorf("GitHub gave no pull request at %s", url)
	}
	return *data.Repository.PullRequest, nil
}

// withoutDraftState is rollup less the workflows' draft job's check, which
// reads whether the pull request is a draft and tests nothing, whatever it
// concluded.
func withoutDraftState(rollup Checks) Checks {
	return slices.DeleteFunc(rollup, func(check Check) bool { return check.Kind == "CheckRun" && check.Name == DraftStateCheck })
}
