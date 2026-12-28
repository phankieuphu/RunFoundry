package github

import (
	"context"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// DryRun reads from GitHub but changes nothing: demo mode uses it so trying a
// workflow never opens or closes real issues or pull requests.
type DryRun struct {
	ports.GitHub
}

func (DryRun) CreateIssue(context.Context, string, entity.NewIssue) (entity.Created, error) {
	return entity.Created{DryRun: true}, nil
}

func (DryRun) FindOpenIssue(context.Context, string, string) (entity.Created, bool, error) {
	return entity.Created{}, false, nil
}

func (DryRun) FindOpenPullRequest(context.Context, string, string, string) (entity.Created, bool, error) {
	return entity.Created{}, false, nil
}

func (DryRun) CreatePullRequest(context.Context, string, entity.NewPullRequest) (entity.Created, error) {
	return entity.Created{DryRun: true}, nil
}

func (DryRun) CloseIssue(_ context.Context, _ string, issue entity.Created, _ string) (entity.Created, error) {
	issue.DryRun = true
	return issue, nil
}

func (DryRun) ClosePullRequest(_ context.Context, _ string, pr entity.Created) (entity.Created, error) {
	pr.DryRun = true
	return pr, nil
}

// PullRequestState reads, so demo mode reads real state when the wrapped
// client can.
func (d DryRun) PullRequestState(ctx context.Context, repo string, number int) (entity.PullRequestState, error) {
	status, ok := d.GitHub.(ports.PullRequestStatus)
	if !ok {
		return entity.PullRequestState{}, entity.ErrGitHubUnavailable
	}
	return status.PullRequestState(ctx, repo, number)
}
