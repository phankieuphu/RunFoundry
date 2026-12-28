package github

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// PullRequestState implements ports.PullRequestStatus with one read-only
// `gh pr view` call. It never merges, approves, reruns checks or changes
// anything: supervise mode only reads this state for pr.* and ci.* rules.
func (c CLI) PullRequestState(ctx context.Context, repo string, number int) (entity.PullRequestState, error) {
	if err := checkRepo(repo); err != nil {
		return entity.PullRequestState{}, err
	}
	if number <= 0 {
		return entity.PullRequestState{}, fmt.Errorf("%w: pull request number must be positive", entity.ErrInvalid)
	}
	out, err := c.run(ctx, maxJSONBytes, "pr", "view", strconv.Itoa(number), "--repo", repo, "--json",
		"number,url,state,isDraft,mergeable,reviewDecision,headRefOid,statusCheckRollup")
	switch {
	case err != nil && strings.Contains(err.Error(), "Could not resolve to a PullRequest"):
		return entity.PullRequestState{}, fmt.Errorf("pull request #%d was not found in %s", number, repo)
	case err != nil:
		return entity.PullRequestState{}, err
	}
	return parsePullRequestState(repo, out)
}

var _ ports.PullRequestStatus = CLI{}

type checkJSON struct {
	Typename   string `json:"__typename"`
	Name       string `json:"name"`
	Context    string `json:"context"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

func parsePullRequestState(repo string, out []byte) (entity.PullRequestState, error) {
	var pr struct {
		Number            int         `json:"number"`
		URL               string      `json:"url"`
		State             string      `json:"state"`
		IsDraft           bool        `json:"isDraft"`
		Mergeable         string      `json:"mergeable"`
		ReviewDecision    string      `json:"reviewDecision"`
		HeadRefOid        string      `json:"headRefOid"`
		StatusCheckRollup []checkJSON `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal(out, &pr); err != nil {
		return entity.PullRequestState{}, fmt.Errorf("read gh pr view: %w", err)
	}
	state := entity.PullRequestState{Repo: repo, Number: pr.Number, URL: pr.URL, Draft: pr.IsDraft,
		Mergeable: pr.Mergeable == "MERGEABLE", ReviewDecision: pr.ReviewDecision, HeadSHA: pr.HeadRefOid,
		FailedChecks: []string{}, PendingChecks: []string{}}
	switch pr.State {
	case "MERGED":
		state.Status, state.Merged = entity.PullRequestMerged, true
	case "CLOSED":
		state.Status = entity.PullRequestClosed
	default:
		state.Status = entity.PullRequestOpen
	}
	for _, check := range pr.StatusCheckRollup {
		name := check.Name
		if name == "" {
			name = check.Context
		}
		switch checkOutcome(check) {
		case entity.CIFailure:
			state.FailedChecks = append(state.FailedChecks, name)
		case entity.CIPending:
			state.PendingChecks = append(state.PendingChecks, name)
		}
	}
	slices.Sort(state.FailedChecks)
	slices.Sort(state.PendingChecks)
	switch {
	case len(pr.StatusCheckRollup) == 0:
		state.CIStatus = entity.CINone
	case len(state.FailedChecks) > 0:
		state.CIStatus = entity.CIFailure
	case len(state.PendingChecks) > 0:
		state.CIStatus = entity.CIPending
	default:
		state.CIStatus = entity.CISuccess
	}
	return state, nil
}

// checkOutcome reduces a check run or a commit status to success, failure
// or pending. Unknown values count as pending, never as success.
func checkOutcome(c checkJSON) string {
	if c.Typename == "StatusContext" || (c.Status == "" && c.State != "") {
		switch c.State {
		case "SUCCESS":
			return entity.CISuccess
		case "FAILURE", "ERROR":
			return entity.CIFailure
		}
		return entity.CIPending
	}
	if c.Status != "COMPLETED" {
		return entity.CIPending
	}
	switch c.Conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return entity.CISuccess
	case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE", "STALE":
		return entity.CIFailure
	}
	return entity.CIPending
}
