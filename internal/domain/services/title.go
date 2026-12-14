package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// TitleFunc writes a short title for text: a chat's first exchange or a
// run's brief.
type TitleFunc func(ctx context.Context, text string) (string, error)

// titleTimeout bounds one title request; titles are written in the
// background, so a slow or failing provider only leaves the first-message
// title in place.
const titleTimeout = 45 * time.Second

// maxTitleInput is how much of the text the title prompt includes.
const maxTitleInput = 4000

// titleModels lists, fastest first, the providers that may write titles and
// the cheap model each uses.
var titleModels = []struct {
	provider string
	model    ports.Model
}{
	{"claude", ports.Model{Name: "haiku", Effort: "low"}},
	{"codex", ports.Model{Effort: "low"}},
	{"antigravity", ports.Model{Name: "gemini-4-neon-low", Effort: "low"}},
}

// NewTitler returns a TitleFunc that asks the fastest configured provider for
// a 3 to 6 word title in the language of the text.
func NewTitler(runner *Runner) TitleFunc {
	return func(ctx context.Context, text string) (string, error) {
		for _, candidate := range titleModels {
			if runner.providers[candidate.provider] == nil {
				continue
			}
			if len(text) > maxTitleInput {
				text = text[:maxTitleInput]
			}
			prompt := "Write a short title (3 to 6 words) that names the topic of the text below. " +
				"Use the same language as the text. Reply with the title only: no quotes, no markdown, no trailing period.\n\n" +
				"<text>\n" + strings.ToValidUTF8(text, "") + "\n</text>"
			ctx, cancel := context.WithTimeout(ports.WithModel(ctx, candidate.model), titleTimeout)
			defer cancel()
			reply, err := runner.RunStep(ctx, candidate.provider, prompt)
			if err != nil {
				return "", err
			}
			if title := cleanTitle(reply); title != "" {
				return title, nil
			}
			return "", errors.New("provider returned no title")
		}
		return "", errors.New("no provider can write titles")
	}
}

// cleanTitle keeps the first non-empty line of a model's reply, without
// quotes, markdown or a "Title:" label, cut to a title's length.
func cleanTitle(reply string) string {
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#*-> ")
		if label, rest, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(label), "title") {
			line = rest
		}
		line = strings.Trim(line, " \t\"'`*“”‘’.")
		if line != "" {
			return entity.ChatTitle(line)
		}
	}
	return ""
}
