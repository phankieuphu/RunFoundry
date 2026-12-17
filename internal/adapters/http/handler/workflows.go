package handler

import (
	"net/http"

	"runfoundry/internal/adapters/yaml"
	"runfoundry/internal/domain/entity"
)

type workflowYAMLRequest struct {
	YAML string `json:"yaml"`
}

func (h *handler) listWorkflows(w http.ResponseWriter, r *http.Request) {
	definitions := h.workflows.List()
	workflows := make([]workflowJSON, 0, len(definitions))
	for _, definition := range definitions {
		workflows = append(workflows, h.toWorkflowJSON(definition))
	}
	writeJSON(w, http.StatusOK, workflows)
}

func (h *handler) getWorkflow(w http.ResponseWriter, r *http.Request) {
	definition, err := h.workflows.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toWorkflowJSON(definition))
}

// getEstimates returns how long each step of a workflow usually takes, from
// its earlier runs. It works for workflows that were since deleted, so old
// runs still show estimates.
func (h *handler) getEstimates(w http.ResponseWriter, r *http.Request) {
	estimates, err := h.service.Estimates(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	type estimateJSON struct {
		Ms      int64 `json:"ms"`
		Samples int   `json:"samples"`
	}
	steps := make(map[string]estimateJSON, len(estimates))
	for step, estimate := range estimates {
		steps[step] = estimateJSON{Ms: estimate.Duration.Milliseconds(), Samples: estimate.Samples}
	}
	writeJSON(w, http.StatusOK, struct {
		Steps map[string]estimateJSON `json:"steps"`
	}{steps})
}

func (h *handler) createWorkflow(w http.ResponseWriter, r *http.Request) {
	definition, ok := decodeWorkflowYAML(w, r)
	if !ok {
		return
	}
	if err := h.workflows.Create(definition); err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.toWorkflowJSON(definition))
}

func (h *handler) updateWorkflowDefinition(w http.ResponseWriter, r *http.Request) {
	definition, ok := decodeWorkflowYAML(w, r)
	if !ok {
		return
	}
	if err := h.workflows.Update(r.PathValue("id"), definition); err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toWorkflowJSON(definition))
}

func (h *handler) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	if err := h.workflows.Delete(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) getWorkflowDefinition(w http.ResponseWriter, r *http.Request) {
	definition, err := h.workflows.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeWorkflowDefinition(w, definition, "")
}

func writeWorkflowDefinition(w http.ResponseWriter, definition entity.Definition, chatID string) {
	data, err := yaml.Encode(definition)
	if err != nil {
		actionError(w, err)
		return
	}
	type editableStep struct {
		stepJSON
		Prompt            string `json:"prompt"`
		ResponseStructure string `json:"responseStructure,omitempty"`
		// Sequential is true when the step omits needs and so follows the
		// step before it; the editor keeps such steps implicit.
		Sequential bool `json:"sequential,omitempty"`
	}
	stepsJSON := toStepsJSON(definition)
	steps := make([]editableStep, 0, len(definition.Steps))
	for i, step := range definition.Steps {
		steps = append(steps, editableStep{
			stepJSON:          stepsJSON[i],
			Prompt:            step.Prompt,
			ResponseStructure: step.ResponseStructure,
			Sequential:        step.Needs == nil,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		ID      string `json:"id"`
		ChatID  string `json:"chatId,omitempty"`
		YAML    string `json:"yaml"`
		Retries int    `json:"retries,omitempty"`
		// OnWarning and Supervisor are kept by the editor when it saves.
		OnWarning  string             `json:"onWarning,omitempty"`
		Supervisor *entity.Supervisor `json:"supervisor,omitempty"`
		Steps      []editableStep     `json:"steps"`
	}{ChatID: chatID, ID: definition.ID, YAML: string(data), Retries: definition.Retries,
		OnWarning: definition.OnWarning, Supervisor: definition.Supervisor, Steps: steps})
}

// decodeWorkflowYAML reads {"yaml": "..."} and parses it strictly.
func decodeWorkflowYAML(w http.ResponseWriter, r *http.Request) (entity.Definition, bool) {
	var request workflowYAMLRequest
	if !decodeJSON(w, r, &request) {
		return entity.Definition{}, false
	}
	definition, err := yaml.Decode([]byte(request.YAML))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return entity.Definition{}, false
	}
	return definition, true
}
