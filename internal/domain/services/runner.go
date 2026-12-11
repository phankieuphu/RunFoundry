package services

import (
	"context"
	"fmt"
	"maps"

	"ai-workflow-runner/internal/domain/ports"
)

// Runner dispatches workflow steps to the configured providers.
type Runner struct {
	providers map[string]ports.Provider
}

func NewRunner(providers map[string]ports.Provider) *Runner {
	return &Runner{providers: maps.Clone(providers)}
}

// RunStep sends a rendered prompt to the provider selected by the workflow.
func (r *Runner) RunStep(ctx context.Context, providerID, prompt string) (string, error) {
	return r.StreamStep(ctx, providerID, prompt, nil)
}

// StreamStep is RunStep that also passes text to onText while it is
// generated, when the provider can stream. Other providers just return the
// complete answer.
func (r *Runner) StreamStep(ctx context.Context, providerID, prompt string, onText func(string)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	provider := r.providers[providerID]
	if provider == nil {
		return "", fmt.Errorf("provider %q is not configured", providerID)
	}
	if streaming, ok := provider.(ports.StreamingProvider); ok && onText != nil {
		return streaming.GenerateStream(ctx, prompt, onText)
	}
	return provider.Generate(ctx, prompt)
}
