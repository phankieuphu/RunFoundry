package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"runfoundry/internal/adapters/yaml"
	"runfoundry/internal/domain/entity"
)

func (h *handler) draftWorkflow(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Description string `json:"description"`
		ChatID      string `json:"chatId"`
		CurrentYAML string `json:"currentYaml"`
		Provider    string `json:"provider"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	description := strings.TrimSpace(request.Description)
	if description == "" || len(description) > 8000 {
		writeError(w, http.StatusBadRequest, "describe the workflow in 1 to 8000 bytes")
		return
	}
	if h.chats == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow drafting is unavailable")
		return
	}
	providers := h.chats.Providers()
	if !slices.Contains(providers, request.Provider) {
		writeError(w, http.StatusBadRequest, "choose an available agent")
		return
	}

	// Demo mode uses a predictable draft without external provider calls.
	digest := sha256.Sum256([]byte(description))
	definition := entity.Definition{
		ID: fmt.Sprintf("draft-%x", digest[:4]), Version: 1,
		Steps: []entity.Step{{ID: "complete-task", Provider: request.Provider,
			Prompt: "Complete the task described below using the run brief.\n\nTask:\n" +
				strings.NewReplacer("{{", "{ {", "}}", "} }").Replace(description) + "\n\nRun brief:\n{{ input.brief }}"}},
	}
	if !h.live && request.CurrentYAML != "" {
		current, err := yaml.Decode([]byte(request.CurrentYAML))
		if err == nil && h.service.Validate(current) == nil && len(current.Steps) > 0 {
			current.Steps[len(current.Steps)-1].Prompt += "\n\n" + strings.NewReplacer("{{", "{ {", "}}", "} }").Replace(description)
			definition = current
		}
	}
	if h.live {
		if h.draftAgent == nil {
			writeError(w, http.StatusServiceUnavailable, "workflow drafting is unavailable")
			return
		}
		const timeout = 90 * time.Second
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + 5*time.Second))
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		prompt := fmt.Sprintf(`Draft a reusable workflow definition based on the description below. Return only a YAML document.
Use version: 1, id (a short slug), and steps (a list).
Each step needs a unique id, provider, and prompt. Optional fields are timeout (for example "2m"), response_structure (text), and needs.
IDs may include letters, numbers, underscores, and hyphens. Allowed step providers: %s.
Steps run one after another by default: a step without needs waits for the step listed before it.
To run agents in parallel, give them needs: [] (start immediately) or the same list of earlier step IDs; they then run at the same time.
A step that combines parallel results lists all of them, for example needs: [agent-a, agent-b]. needs may only name steps listed earlier.
When the request asks for several agents to work independently, give each its own step, provider, and prompt, and use needs so they run in parallel.
Use {{ input.brief }} for dynamic input and {{ steps.step-id.output }} only for outputs of steps the step needs, directly or through other steps.
Draft the definition without executing the workflow or using tools.

Workflow description:
%s`, strings.Join(providers, ", "), description)

		prompt += toolStepsPrompt + savedWorkflowsPrompt(h.workflows.List())
		if request.CurrentYAML != "" {
			prompt += "\n\nRevise the current form below according to the user request above. Preserve fields the user did not ask to change. Return the complete workflow.\n" + request.CurrentYAML
		}
		output, err := h.draftAgent(ctx, request.Provider, prompt)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "the agent took too long to draft the workflow")
			return
		}
		if err != nil {
			log.Printf("draft workflow with %s: %v", request.Provider, err)
			writeError(w, http.StatusBadGateway, "the agent could not draft the workflow")
			return
		}
		output = strings.TrimSpace(output)
		if first, body, ok := strings.Cut(output, "\n"); ok && strings.HasPrefix(first, "```") {
			output = strings.TrimSpace(strings.TrimSuffix(body, "```"))
		}
		definition, err = yaml.Decode([]byte(output))
		if err != nil {
			writeError(w, http.StatusBadGateway, "the agent did not return valid workflow YAML")
			return
		}
	}
	if err := h.service.Validate(definition); err != nil {
		writeError(w, http.StatusBadGateway, "invalid draft: "+err.Error())
		return
	}
	data, err := yaml.Encode(definition)
	if err != nil {
		actionError(w, err)
		return
	}
	chatID, err := h.chats.RecordExchange(request.ChatID, request.Provider, description, string(data))
	if err != nil {
		actionError(w, err)
		return
	}
	writeWorkflowDefinition(w, definition, chatID)
}

// toolStepsPrompt tells the drafting agent about GitHub, Jira and Signal steps,
// which call a tool instead of an AI and have no prompt.
const toolStepsPrompt = `

Only when the user asks to read from or write to GitHub or Jira, or to send a Signal message, a step may call that tool instead of an AI. Such a step has no prompt; its output is used like an agent's.
- GitHub (provider: github) with action read_pull_request (optional number; empty asks when the run starts), create_issue (title, optional body and labels), create_pull_request (title, head branch, optional base, body, labels, draft), close_issue (number; optional reason: completed or not planned), or close_pull_request (number; closes without merging). Optional repo: owner/name; empty uses the run's repository.
- Jira (provider: jira) with action read_issue (optional issue such as ABC-123; empty asks when the run starts), create_issue (title as the summary, optional body as the description, labels, issue_type such as Bug, and project key; empty project uses the run's), or add_comment (body; optional issue, empty asks when the run starts).
- Signal (provider: signal) with action send (message; optional group_id, a base64 group ID, or recipient, a phone number such as +15551234567, never both; with neither, the group is chosen when the run starts).
title, body and message may use {{ input.brief }} and {{ steps.step-id.output }} like a prompt.`

// savedWorkflowsPrompt tells the drafting agent which saved workflows a step
// may run, so a request to reuse one becomes a Run workflow step.
func savedWorkflowsPrompt(definitions []entity.Definition) string {
	var b strings.Builder
	b.WriteString(`

A step may run a whole saved workflow instead of a prompt: give it id, uses (the workflow ID) and optionally with: {brief: "..."}; it has no provider or prompt.
The brief defaults to {{ input.brief }} and may use {{ steps.step-id.output }} of steps it needs. Its output is that workflow's combined result, used as {{ steps.step-id.output }}.
When the user asks to reuse, call or include an existing workflow, use uses with one of these saved workflows (never the workflow being drafted itself):`)
	listed := 0
	for _, definition := range definitions {
		if listed == 50 {
			break
		}
		names := make([]string, 0, len(definition.Steps))
		for _, step := range definition.Steps {
			names = append(names, step.ID)
		}
		fmt.Fprintf(&b, "\n- %s (steps: %s)", definition.ID, strings.Join(names, ", "))
		listed++
	}
	if listed == 0 {
		b.WriteString("\n(none saved yet)")
	}
	return b.String()
}
