package shipped

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/release"
)

// Getter reads one page of GitHub's REST API into into. A *githubapi.Client
// is one.
type Getter interface {
	Get(ctx context.Context, path string, into any) error
}

// Reading is what GitHub records of a merge commit going live.
type Reading struct {
	Kind, Live string
	// Address is where the change is live, set once it is. Environment and
	// Page are the deploy's environment and its page, and Commit the commit
	// it deployed.
	Address, Environment, Page, Commit string
}

// deployment is one of a repository's deployments as GitHub lists them,
// newest first, with its newest status once it is read.
type deployment struct {
	ID          int64     `json:"id"`
	SHA         string    `json:"sha"`
	Ref         string    `json:"ref"`
	Environment string    `json:"environment"`
	CreatedAt   time.Time `json:"created_at"`
	state       string
	environment string
	page        string
}

type deploymentStatus struct {
	State          string `json:"state"`
	EnvironmentURL string `json:"environment_url"`
	TargetURL      string `json:"target_url"`
	LogURL         string `json:"log_url"`
}

// isPreview says the deployment is a preview of a branch, which is not the
// project going live.
func (d deployment) isPreview() bool {
	return strings.Contains(strings.ToLower(d.Environment), "preview")
}

// Classify reads how repository's merge commit goes live and whether it has.
// Code Goblins itself is an install: it is live once an update installs a
// build that holds the commit, which GitHub's deploys never say. Any other
// repository is on-merge when GitHub records a deploy of the commit, or its
// deploys name their own commit as their ref, as Vercel's do, which are
// created as the commit merges. It goes live later when GitHub records deploys
// of other commits, and is unseen when it records none.
func Classify(ctx context.Context, github Getter, repository, commit string) (Reading, error) {
	if strings.EqualFold(repository, release.Repository) {
		return Reading{Kind: KindInstall, Live: LiveNot}, nil
	}
	own, err := deploysOf(ctx, github, repository, "deployments?sha="+url.QueryEscape(commit))
	if err != nil {
		return Reading{}, err
	}
	if len(own) > 0 {
		return reading(ctx, github, repository, KindOnMerge, own[0])
	}
	recent, err := deploysOf(ctx, github, repository, "deployments?per_page=30")
	if err != nil {
		return Reading{}, err
	}
	for _, deploy := range recent {
		if deploy.Ref == deploy.SHA {
			return Reading{Kind: KindOnMerge, Live: LiveGoing}, nil
		}
	}
	if len(recent) > 0 {
		return Reading{Kind: KindLater, Live: LiveNot}, nil
	}
	return Reading{Kind: KindUnseen, Live: LiveMerged}, nil
}

// deploysOf lists repository's deployments of the query, the ones that are
// not previews, newest first, each with its newest status.
func deploysOf(ctx context.Context, github Getter, repository, query string) ([]deployment, error) {
	var listed []deployment
	if err := github.Get(ctx, "repos/"+repository+"/"+query, &listed); err != nil {
		return nil, fmt.Errorf("read the deployments of %s: %w", repository, err)
	}
	var deploys []deployment
	for _, deploy := range listed {
		if !deploy.isPreview() {
			deploys = append(deploys, deploy)
		}
	}
	return deploys, nil
}

// statusOf reads a deployment's newest status into it: queued until GitHub
// records one.
func statusOf(ctx context.Context, github Getter, repository string, deploy deployment) (deployment, error) {
	var statuses []deploymentStatus
	if err := github.Get(ctx, fmt.Sprintf("repos/%s/deployments/%d/statuses", repository, deploy.ID), &statuses); err != nil {
		return deployment{}, fmt.Errorf("read the status of deployment %d of %s: %w", deploy.ID, repository, err)
	}
	deploy.state = "queued"
	if len(statuses) > 0 {
		newest := statuses[0]
		deploy.state, deploy.environment = newest.State, newest.EnvironmentURL
		deploy.page = newest.LogURL
		if deploy.page == "" {
			deploy.page = newest.TargetURL
		}
	}
	return deploy, nil
}

// isLive says the deployment went live. A deployment a later one replaced
// reads inactive, after it was live.
func (d deployment) isLive() bool { return d.state == "success" || d.state == "inactive" }

// isFailed says the deployment did not go live.
func (d deployment) isFailed() bool { return d.state == "failure" || d.state == "error" }

// reading is what a deployment says of its commit going live, with the
// address it is live at.
func reading(ctx context.Context, github Getter, repository, kind string, deploy deployment) (Reading, error) {
	deploy, err := statusOf(ctx, github, repository, deploy)
	if err != nil {
		return Reading{}, err
	}
	read := Reading{Kind: kind, Live: LiveGoing, Environment: deploy.Environment, Page: deploy.page, Commit: deploy.SHA}
	switch {
	case deploy.isFailed():
		read.Live = LiveFailed
	case deploy.isLive():
		read.Live = LiveLive
		if read.Address, err = addressOf(ctx, github, repository, deploy.environment); err != nil {
			return Reading{}, err
		}
	}
	return read, nil
}

// addressOf is where repository is live: its homepage when that is an https
// address, such as precisiondocs.ai, and otherwise the deploy's own.
func addressOf(ctx context.Context, github Getter, repository, deployed string) (string, error) {
	var described struct {
		Homepage string `json:"homepage"`
	}
	if err := github.Get(ctx, "repos/"+repository, &described); err != nil {
		return "", fmt.Errorf("read %s: %w", repository, err)
	}
	if strings.HasPrefix(described.Homepage, "https://") {
		return described.Homepage, nil
	}
	if strings.HasPrefix(deployed, "https://") {
		return deployed, nil
	}
	return "", nil
}
