package handler

import (
	"log"
	"net/http"
	"time"

	"runfoundry/internal/domain/entity"
)

// supervisionJSON is a run's supervision as the shared API contract
// describes it.
type supervisionJSON struct {
	RunID     string     `json:"runId"`
	SessionID *string    `json:"sessionId"`
	Status    string     `json:"status"`
	Eligible  bool       `json:"eligible"`
	Reason    *string    `json:"reason"`
	Revision  int64      `json:"revision"`
	UpdatedAt *time.Time `json:"updatedAt"`
	ErrorCode string     `json:"errorCode,omitempty"`
}

type retrySupervisionRequest struct {
	ExpectedRevision *int64 `json:"expectedRevision"`
}

func toSupervisionJSON(view entity.SupervisionView) supervisionJSON {
	result := supervisionJSON{RunID: view.RunID, Status: string(view.Status), Eligible: view.Eligible,
		Revision: view.Revision, ErrorCode: view.ErrorCode}
	if view.SessionID != "" {
		id := view.SessionID
		result.SessionID = &id
	}
	if view.Reason != "" {
		reason := view.Reason
		result.Reason = &reason
	}
	if !view.UpdatedAt.IsZero() {
		updated := view.UpdatedAt.UTC()
		result.UpdatedAt = &updated
	}
	return result
}

func (h *handler) getSupervision(w http.ResponseWriter, r *http.Request) {
	view, err := h.supervision.Status(r.Context(), principalOf(r), r.PathValue("id"))
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toSupervisionJSON(view))
}

// supervise turns the supervisor on: 202 for a new session, 200 with the
// same session for a repeated request.
func (h *handler) supervise(w http.ResponseWriter, r *http.Request) {
	var request superviseRequest
	if !decodeAPIJSON(w, r, &request, true) {
		return
	}
	if request.ChatID != "" || present(request.Config) || request.SupervisionConfigRevision != nil {
		h.superviseWithPolicy(w, r, request)
		return
	}
	if h.supervision == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "send chatId or config to supervise the run with a policy")
		return
	}
	view, created, err := h.supervision.Activate(r.Context(), principalOf(r), r.PathValue("id"))
	if err != nil {
		apiError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	writeJSON(w, status, toSupervisionJSON(view))
}

func (h *handler) retrySupervision(w http.ResponseWriter, r *http.Request) {
	var request retrySupervisionRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ExpectedRevision == nil || *request.ExpectedRevision < 1 {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "expectedRevision must be a positive revision")
		return
	}
	view, err := h.supervision.Retry(r.Context(), principalOf(r), r.PathValue("id"), *request.ExpectedRevision)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toSupervisionJSON(view))
}

// supervisionOf returns the run's supervision for embedding in a run
// response, or nil when supervision is not served or cannot be read.
func (h *handler) supervisionOf(r *http.Request, runID string) *supervisionJSON {
	if h.supervision == nil {
		return nil
	}
	view, err := h.supervision.Status(r.Context(), principalOf(r), runID)
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("read supervision of run %s: %v", runID, err)
		}
		return nil
	}
	result := toSupervisionJSON(view)
	return &result
}
