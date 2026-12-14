package aiprovider

import (
	"context"
	"fmt"
	"time"

	"runfoundry/internal/domain/ports"
)

// IDs lists the CLI providers in display order.
var IDs = []string{"codex", "claude", "antigravity"}

// Catalog returns metadata for all supported CLI providers and planned
// extension points so the UI and API clearly distinguish active providers
// from future adapters.
func Catalog() []ports.ProviderDescriptor {
	return []ports.ProviderDescriptor{
		{
			ID:                 "codex",
			Name:               "OpenAI Codex CLI",
			Kind:               ports.ProviderKindCLI,
			Description:        "Executes coding and reasoning tasks via the locally signed-in Codex CLI session.",
			DefaultConcurrency: 2,
			Implemented:        true,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true, SessionAuth: true, Resume: true},
		},
		{
			ID:                 "claude",
			Name:               "Claude Code",
			Kind:               ports.ProviderKindCLI,
			Description:        "Executes agentic software tasks via the locally signed-in Claude Code CLI.",
			DefaultConcurrency: 2,
			Implemented:        true,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true, SessionAuth: true, Resume: true},
		},
		{
			ID:                 "antigravity",
			Name:               "Google Antigravity",
			Kind:               ports.ProviderKindCLI,
			Description:        "Executes workflows via the locally authenticated Antigravity CLI.",
			DefaultConcurrency: 2,
			Implemented:        true,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true, SessionAuth: true, Resume: false},
		},
		{
			ID:                 "gemini-cli",
			Name:               "Gemini CLI",
			Kind:               ports.ProviderKindCLI,
			Description:        "Planned adapter for Google Gemini CLI sessions.",
			DefaultConcurrency: 2,
			Implemented:        false,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true, SessionAuth: true},
		},
		{
			ID:                 "opencode",
			Name:               "OpenCode",
			Kind:               ports.ProviderKindCLI,
			Description:        "Planned adapter for OpenCode terminal agent sessions.",
			DefaultConcurrency: 2,
			Implemented:        false,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true, SessionAuth: true},
		},
		{
			ID:                 "local-llm",
			Name:               "Local LLMs (Ollama / vLLM)",
			Kind:               ports.ProviderKindLocal,
			Description:        "Planned adapter for local OpenAI-compatible inference servers.",
			DefaultConcurrency: 1,
			Implemented:        false,
			Capabilities:       ports.ProviderCapabilities{Streaming: true},
		},
		{
			ID:                 "shell",
			Name:               "Shell & Scripts",
			Kind:               ports.ProviderKindShell,
			Description:        "Planned sandboxed shell command step runner.",
			DefaultConcurrency: 4,
			Implemented:        false,
			Capabilities:       ports.ProviderCapabilities{Streaming: true, Workspace: true},
		},
	}
}

// CheckCatalog probes all implemented providers (or reports demo status when
// live is false) and returns the full provider catalog with live health.
func CheckCatalog(ctx context.Context, live bool) []ports.ProviderStatus {
	catalog := Catalog()
	cliProviders := CLIProviders(false)
	statuses := make([]ports.ProviderStatus, 0, len(catalog))
	for _, desc := range catalog {
		st := ports.ProviderStatus{ProviderDescriptor: desc}
		if !desc.Implemented {
			st.Status = "Planned extension"
			statuses = append(statuses, st)
			continue
		}
		if !live {
			st.Available = true
			st.Status = "Demo mode (sample responses)"
			statuses = append(statuses, st)
			continue
		}
		cli, ok := cliProviders[desc.ID]
		if !ok {
			st.Error = "provider not registered"
			statuses = append(statuses, st)
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		version, status, err := cli.Check(checkCtx)
		cancel()
		st.Version = version
		st.Status = status
		if err != nil {
			st.Error = err.Error()
		} else {
			st.Available = true
		}
		statuses = append(statuses, st)
	}
	return statuses
}

// CLIProviders returns the CLI providers. With fullAccess they run without
// sandbox or permission checks (see Provider.FullAccess).
func CLIProviders(fullAccess bool) map[string]Provider {
	providers := map[string]Provider{
		"codex": NewCodex(), "claude": NewClaude(), "antigravity": NewAntigravity(),
	}
	if fullAccess {
		for id, provider := range providers {
			providers[id] = provider.FullAccess()
		}
	}
	return providers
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
