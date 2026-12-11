package aiprovider

import (
	"context"
	"fmt"
	"time"
)

// IDs lists the CLI providers in display order.
var IDs = []string{"codex", "claude", "antigravity"}

func CLIProviders() map[string]Provider {
	return map[string]Provider{
		"codex": NewCodex(), "claude": NewClaude(), "antigravity": NewAntigravity(),
	}
}

// Checked verifies the CLI is installed and signed in before each generation.
type Checked struct {
	Provider
	ID string
}

func (p Checked) Generate(ctx context.Context, prompt string) (string, error) {
	return p.GenerateStream(ctx, prompt, nil)
}

func (p Checked) GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	_, _, err := p.Check(checkCtx)
	cancel()
	if err != nil {
		return "", fmt.Errorf("%s unavailable, run -check-providers for details: %w", p.ID, err)
	}
	return p.Provider.GenerateStream(ctx, prompt, onText)
}
