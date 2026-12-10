package aiprovider

import (
	"context"

	"ai-workflow-runner/internal/domain/ports"
)

// Demo returns a fixed response so the app can run without signed-in CLIs.
type Demo string

func (d Demo) Generate(ctx context.Context, _ string) (string, error) {
	return string(d), ctx.Err()
}

func DemoProviders() map[string]ports.Provider {
	return map[string]ports.Provider{
		"codex":       Demo("1. Introduce the boxing fitness session.\n2. Lead a gentle warmup.\n3. Finish with a cooldown."),
		"claude":      Demo("Scene 1. Coach introduces the session in an empty gym.\nScene 2. Participants warm up side by side.\nScene 3. Coach closes with a cooldown."),
		"antigravity": Demo("1. Wide shot of an instructor welcoming a class in a bright gym.\n2. Side view of participants warming up in sync.\n3. Slow pullback as the class ends."),
	}
}
