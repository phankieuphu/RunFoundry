package ports

import "context"

// Provider generates the final text for a workflow step.
// Implementations should stop work when the context is canceled.
type Provider interface {
	Generate(ctx context.Context, prompt string) (string, error)
}
