package aiprovider

import (
	"context"
	"strings"
	"time"

	"ai-workflow-runner/internal/domain/ports"
)

// Demo returns a fixed response so the app can run without signed-in CLIs.
// It streams the response a word at a time, like a real provider.
type Demo string

// demoWordDelay paces the demo stream.
const demoWordDelay = 40 * time.Millisecond

func (d Demo) Generate(ctx context.Context, prompt string) (string, error) {
	return d.GenerateStream(ctx, prompt, nil)
}

func (d Demo) GenerateStream(ctx context.Context, _ string, onText func(string)) (string, error) {
	if onText == nil {
		return string(d), ctx.Err()
	}
	text := string(d)
	for len(text) > 0 {
		// Each piece is one word with the spaces before it.
		next := len(text) - len(strings.TrimLeft(text, " \n"))
		if i := strings.IndexAny(text[next:], " \n"); i >= 0 {
			next += i
		} else {
			next = len(text)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(demoWordDelay):
		}
		onText(text[:next])
		text = text[next:]
	}
	return string(d), nil
}

func DemoProviders() map[string]ports.Provider {
	return map[string]ports.Provider{
		"codex":       Demo("1. Introduce the boxing fitness session.\n2. Lead a gentle warmup.\n3. Finish with a cooldown."),
		"claude":      Demo("Scene 1. Coach introduces the session in an empty gym.\nScene 2. Participants warm up side by side.\nScene 3. Coach closes with a cooldown."),
		"antigravity": Demo("1. Wide shot of an instructor welcoming a class in a bright gym.\n2. Side view of participants warming up in sync.\n3. Slow pullback as the class ends."),
	}
}
