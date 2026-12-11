package ports

import "context"

type workDirKey struct{}

// WithWorkDir returns ctx carrying dir, the folder a provider should run in.
// Without one, a provider uses a private temporary folder.
func WithWorkDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, workDirKey{}, dir)
}

// WorkDir returns the folder set with WithWorkDir, or "" when none was set.
// A provider must not delete or modify it beyond what its sandbox allows.
func WorkDir(ctx context.Context) string {
	dir, _ := ctx.Value(workDirKey{}).(string)
	return dir
}

// Provider generates the final text for a workflow step.
// Implementations should stop work when the context is canceled.
type Provider interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// StreamingProvider also reports text while it is generated. onText receives
// each new piece in order, on the calling goroutine; the returned text is the
// complete answer and may differ from the pieces (for example, trimmed).
type StreamingProvider interface {
	Provider
	GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error)
}
