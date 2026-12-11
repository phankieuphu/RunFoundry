package jira

import (
	"context"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// DryRun reads from Jira but creates nothing: demo mode uses it so trying a
// workflow never creates real issues or comments.
type DryRun struct {
	ports.Jira
}

func (DryRun) CreateIssue(context.Context, string, entity.NewJiraIssue) (entity.JiraCreated, error) {
	return entity.JiraCreated{DryRun: true}, nil
}

func (DryRun) FindIssue(context.Context, string, string) (entity.JiraCreated, bool, error) {
	return entity.JiraCreated{}, false, nil
}

func (DryRun) AddComment(_ context.Context, key, _ string) (entity.JiraCreated, error) {
	return entity.JiraCreated{Key: key, DryRun: true}, nil
}

func (DryRun) FindComment(context.Context, string, string) (entity.JiraCreated, bool, error) {
	return entity.JiraCreated{}, false, nil
}
