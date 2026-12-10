package handler

import (
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"ai-workflow-runner/internal/domain/entity"
)

// maxRequestBytes bounds a JSON request body: a brief plus some envelope.
const maxRequestBytes = entity.MaxPromptBytes + 64<<10

type infoResponse struct {
	Live bool `json:"live"`
	// Providers a chat can use; empty when chats are not served.
	Providers []string `json:"providers"`
}

type stepJSON struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Timeout  string `json:"timeout,omitempty"`
}

type workflowJSON struct {
	ID      string     `json:"id"`
	Version int        `json:"version"`
	Steps   []stepJSON `json:"steps"`
}

type runSummaryJSON struct {
	ID       string    `json:"id"`
	Workflow string    `json:"workflow"`
	State    string    `json:"state"`
	Created  time.Time `json:"created"`
}

type attemptJSON struct {
	Step   int    `json:"step"`
	State  string `json:"state"`
	Output string `json:"output"`
	Error  string `json:"error"`
}

type runJSON struct {
	runSummaryJSON
	Brief    string        `json:"brief"`
	Steps    []stepJSON    `json:"steps"`
	Attempts []attemptJSON `json:"attempts"`
}

type startRequest struct {
	Workflow string            `json:"workflow"`
	Inputs   map[string]string `json:"inputs"`
}

type startResponse struct {
	ID string `json:"id"`
}

func (h *handler) info(w http.ResponseWriter, r *http.Request) {
	info := infoResponse{Live: h.live, Providers: []string{}}
	if h.chats != nil {
		info.Providers = h.chats.Providers()
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *handler) listWorkflows(w http.ResponseWriter, r *http.Request) {
	h.mu.RLock()
	workflows := make([]workflowJSON, 0, len(h.names))
	for _, name := range h.names {
		workflows = append(workflows, toWorkflowJSON(h.definitions[name]))
	}
	h.mu.RUnlock()
	writeJSON(w, http.StatusOK, workflows)
}

func (h *handler) getWorkflow(w http.ResponseWriter, r *http.Request) {
	definition, ok := h.workflow(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "workflow not found")
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowJSON(definition))
}

func (h *handler) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.List()
	if err != nil {
		actionError(w, err)
		return
	}
	summaries := make([]runSummaryJSON, 0, len(runs))
	for _, run := range runs {
		summaries = append(summaries, toRunSummaryJSON(run))
	}
	writeJSON(w, http.StatusOK, summaries)
}

func (h *handler) startRun(w http.ResponseWriter, r *http.Request) {
	var request startRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	definition, ok := h.workflow(request.Workflow)
	if !ok {
		writeError(w, http.StatusBadRequest, "choose a workflow")
		return
	}
	brief := request.Inputs["brief"]
	if strings.TrimSpace(brief) == "" || len(brief) > entity.MaxPromptBytes {
		writeError(w, http.StatusBadRequest, "brief must be non-empty and at most 1 MiB")
		return
	}
	id, err := h.service.Start(definition, brief)
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, startResponse{ID: id})
}

func (h *handler) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toRunJSON(run))
}

func (h *handler) cancelRun(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Cancel(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) retryRun(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Retry(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) exportRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	markdown, err := run.Markdown()
	if err != nil {
		actionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": run.Definition.ID + ".md"}))
	if _, err := w.Write([]byte(markdown)); err != nil {
		log.Print(err)
	}
}

func toWorkflowJSON(definition entity.Definition) workflowJSON {
	return workflowJSON{ID: definition.ID, Version: definition.Version, Steps: toStepsJSON(definition.Steps)}
}

func toStepsJSON(steps []entity.Step) []stepJSON {
	result := make([]stepJSON, len(steps))
	for i, step := range steps {
		result[i] = stepJSON{ID: step.ID, Provider: step.Provider, Timeout: step.Timeout}
	}
	return result
}

func toRunSummaryJSON(run entity.Run) runSummaryJSON {
	return runSummaryJSON{ID: run.ID, Workflow: run.Definition.ID, State: string(run.State), Created: run.Created}
}

func toRunJSON(run entity.Run) runJSON {
	attempts := make([]attemptJSON, len(run.Attempts))
	for i, attempt := range run.Attempts {
		attempts[i] = attemptJSON{Step: attempt.Step, State: string(attempt.State), Output: attempt.Output, Error: attempt.Error}
	}
	return runJSON{
		runSummaryJSON: toRunSummaryJSON(run),
		Brief:          run.Brief,
		Steps:          toStepsJSON(run.Definition.Steps),
		Attempts:       attempts,
	}
}

// decodeJSON reads a JSON request body into value. On failure it writes the
// error response and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	// Requiring JSON also keeps plain cross-site HTML forms from changing state.
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send the request as application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Print(err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func actionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrNotFound), errors.Is(err, entity.ErrChatNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, entity.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, entity.ErrBusy), errors.Is(err, entity.ErrChatBusy), errors.Is(err, entity.ErrState):
		writeError(w, http.StatusConflict, err.Error())
	default:
		log.Print(err)
		writeError(w, http.StatusInternalServerError, "workflow operation failed")
	}
}
