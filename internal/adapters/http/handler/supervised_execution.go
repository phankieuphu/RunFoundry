package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// Supervise mode: chat policies, validation, supervised execution status,
// decision history and commands, as docs/openapi.yaml describes them.

// supervisionMetaJSON is the supervision summary of a chat.
type supervisionMetaJSON struct {
	Enabled  bool   `json:"enabled"`
	ConfigID string `json:"configId"`
	Revision int64  `json:"revision"`
}

// createChatResponse extends {"id"} when the chat was created with a
// supervision policy.
type createChatResponse struct {
	ID          string               `json:"id"`
	Provider    string               `json:"provider"`
	RunID       *string              `json:"runId"`
	Supervision *supervisionMetaJSON `json:"supervision"`
}

// chatSupervisionJSON is a chat's stored policy.
type chatSupervisionJSON struct {
	ChatID    string                   `json:"chatId"`
	ConfigID  string                   `json:"configId"`
	Revision  int64                    `json:"revision"`
	Config    entity.SupervisionConfig `json:"config"`
	CreatedBy string                   `json:"createdBy"`
	CreatedAt time.Time                `json:"createdAt"`
}

type putChatSupervisionRequest struct {
	// ExpectedRevision is the revision the change is based on; 0 when the
	// chat has no policy yet.
	ExpectedRevision *int64          `json:"expectedRevision"`
	Config           json.RawMessage `json:"config"`
}

type validateSupervisionRequest struct {
	WorkflowID string          `json:"workflowId"`
	Config     json.RawMessage `json:"config"`
}

type validationJSON struct {
	Valid    bool                 `json:"valid"`
	Errors   []entity.PolicyIssue `json:"errors"`
	Warnings []entity.PolicyIssue `json:"warnings"`
}

type interventionJSON struct {
	ID                   string            `json:"id"`
	Reason               string            `json:"reason"`
	Message              string            `json:"message"`
	Details              map[string]string `json:"details,omitempty"`
	AvailableResolutions []string          `json:"availableResolutions"`
	DeadlineAt           time.Time         `json:"deadlineAt"`
}

// executionJSON is a SupervisedExecution of the shared contract.
type executionJSON struct {
	RunID           string            `json:"runId"`
	Status          string            `json:"status"`
	Revision        int64             `json:"revision"`
	CurrentStepID   *string           `json:"currentStepId"`
	RetryCount      int               `json:"retryCount"`
	LoopIteration   int               `json:"loopIteration"`
	NextAttemptAt   *time.Time        `json:"nextAttemptAt"`
	AllowedCommands []string          `json:"allowedCommands"`
	Intervention    *interventionJSON `json:"intervention"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// decisionJSON is a SupervisorDecision of the shared contract.
type decisionJSON struct {
	ID            string    `json:"id"`
	RunID         string    `json:"runId"`
	StepID        *string   `json:"stepId"`
	Action        string    `json:"action"`
	Source        string    `json:"source"`
	Explanation   string    `json:"explanation"`
	ErrorCategory *string   `json:"errorCategory"`
	Outcome       string    `json:"outcome"`
	CreatedAt     time.Time `json:"createdAt"`
	// Actor is who decided (a person, or the supervisor); InitiatedBy the
	// person on whose authority the execution ran. Both are optional.
	Actor       *auditActorJSON `json:"actor,omitempty"`
	InitiatedBy *auditActorJSON `json:"initiatedBy,omitempty"`
}

type decisionsJSON struct {
	Items      []decisionJSON `json:"items"`
	NextCursor *string        `json:"nextCursor"`
}

type commandRequest struct {
	Command          string `json:"command"`
	StepID           string `json:"stepId"`
	ExpectedRevision *int64 `json:"expectedRevision"`
	RequestID        string `json:"requestId"`
	Reason           string `json:"reason"`
	InterventionID   string `json:"interventionId"`
	Resolution       string `json:"resolution"`
}

type commandResponse struct {
	Accepted  bool          `json:"accepted"`
	RequestID string        `json:"requestId"`
	Execution executionJSON `json:"execution"`
}

// superviseRequest is the optional body of POST /api/runs/{id}/supervise:
// empty activates the supervisor as before; a chat policy or an inline
// policy starts a supervised execution with it instead.
type superviseRequest struct {
	ChatID                    string          `json:"chatId"`
	SupervisionConfigRevision *int64          `json:"supervisionConfigRevision"`
	Config                    json.RawMessage `json:"config"`
}

type superviseResponse struct {
	supervisionJSON
	Execution *executionJSON `json:"execution,omitempty"`
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toExecutionJSON(e entity.SupervisedExecution) executionJSON {
	result := executionJSON{RunID: e.RunID, Status: string(e.Status), Revision: e.Revision, CurrentStepID: optional(e.CurrentStepID),
		RetryCount: e.RetryCount, LoopIteration: e.LoopIteration, AllowedCommands: e.AllowedCommands(), UpdatedAt: e.UpdatedAt.UTC()}
	if !e.NextActionAt.IsZero() {
		next := e.NextActionAt.UTC()
		result.NextAttemptAt = &next
	}
	if i := e.Intervention; i != nil {
		resolutions := i.AvailableResolutions
		if resolutions == nil {
			resolutions = []string{}
		}
		result.Intervention = &interventionJSON{ID: i.ID, Reason: i.Reason, Message: i.Message, Details: i.Details,
			AvailableResolutions: resolutions, DeadlineAt: i.DeadlineAt.UTC()}
	}
	return result
}

// executionFor is the execution as caller sees it: the commands and
// resolutions offered are those the caller's permissions allow. Without a
// caller (no identities) the state alone decides.
func executionFor(caller *entity.Principal, e entity.SupervisedExecution) executionJSON {
	result := toExecutionJSON(e)
	if caller == nil {
		return result
	}
	result.AllowedCommands = entity.PermittedCommands(*caller, e)
	if result.Intervention != nil {
		result.Intervention.AvailableResolutions = entity.PermittedResolutions(*caller, e)
	}
	return result
}

func (h *handler) executionView(r *http.Request, e entity.SupervisedExecution) executionJSON {
	if caller, ok := callerOf(r); ok {
		return executionFor(&caller, e)
	}
	return executionFor(nil, e)
}

// actorLabels names the actors that are not individual users.
func actorLabel(id string) string {
	switch entity.PrincipalKindOf(id) {
	case entity.PrincipalLocal:
		return "Local user"
	case entity.PrincipalSharedToken:
		return "Shared token"
	case entity.PrincipalUser:
		return "Unknown user"
	}
	switch id {
	case "supervisor", "system:supervisor":
		return "Supervisor"
	case "run-controls":
		return "Run controls"
	case "system:scheduler":
		return "Scheduler"
	}
	return "System"
}

// actorNames resolves stored actor IDs to display attribution, once per
// ID. Historical actors keep their original identity.
type actorNames struct {
	identity ports.IdentityService
	cache    map[string]auditActorJSON
}

func (n *actorNames) actor(ctx context.Context, id string, snapshot *entity.AuditActor) *auditActorJSON {
	if id == "" {
		return nil
	}
	if snapshot != nil {
		result := toAuditActorJSON(*snapshot)
		return &result
	}
	if cached, ok := n.cache[id]; ok {
		return &cached
	}
	actor := entity.AuditActor{ID: id, Type: entity.PrincipalKindOf(id), DisplayName: actorLabel(id)}
	if n.identity != nil && actor.Type == entity.PrincipalUser {
		if named, err := n.identity.ActorName(ctx, id); err == nil {
			actor = named
		}
	}
	result := toAuditActorJSON(actor)
	if n.cache == nil {
		n.cache = make(map[string]auditActorJSON)
	}
	n.cache[id] = result
	return &result
}

func (n *actorNames) decision(ctx context.Context, d entity.SupervisorDecision) decisionJSON {
	result := toDecisionJSON(d)
	result.Actor = n.actor(ctx, d.Actor, d.ActorSnapshot)
	if d.InitiatedBy != "" && d.InitiatedBy != d.Actor {
		result.InitiatedBy = n.actor(ctx, d.InitiatedBy, nil)
	}
	return result
}

func toDecisionJSON(d entity.SupervisorDecision) decisionJSON {
	return decisionJSON{ID: d.ID, RunID: d.RunID, StepID: optional(d.StepID), Action: d.Action, Source: d.Source,
		Explanation: d.Explanation, ErrorCategory: optional(d.ErrorCategory), Outcome: d.Outcome, CreatedAt: d.CreatedAt.UTC()}
}

func toChatSupervisionJSON(stored entity.StoredSupervisionConfig) chatSupervisionJSON {
	return chatSupervisionJSON{ChatID: stored.ChatID, ConfigID: stored.ID, Revision: stored.Revision, Config: stored.Config,
		CreatedBy: stored.CreatedBy, CreatedAt: stored.CreatedAt.UTC()}
}

func present(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// createSupervisedChat creates a chat with its policy: the policy is
// validated first, then the chat and the policy are stored in one
// transaction, so neither exists without the other.
func (h *handler) createSupervisedChat(w http.ResponseWriter, r *http.Request, request createChatRequest) {
	if !h.permit(w, r, entity.PermPolicyWrite, "chat", "") {
		return
	}
	if h.executions == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervise mode is not available")
		return
	}
	principal := principalOf(r)
	config, err := h.executions.PrepareChatConfig(r.Context(), principal, request.Supervision)
	if err != nil {
		apiError(w, err)
		return
	}
	var stored entity.StoredSupervisionConfig
	id, err := h.chats.CreateWith(request.Provider, request.Content, func(chat entity.Chat) error {
		saved, err := h.executions.CreateChatConfig(r.Context(), principal, chat, config)
		stored = saved
		return err
	})
	if err != nil {
		if errors.Is(err, entity.ErrInvalid) && !errors.Is(err, entity.ErrInvalidPolicy) {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
			return
		}
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, createChatResponse{ID: id, Provider: request.Provider,
		Supervision: &supervisionMetaJSON{Enabled: stored.Config.Enabled, ConfigID: stored.ID, Revision: stored.Revision}})
}

func (h *handler) chatExists(w http.ResponseWriter, id string) bool {
	if _, err := h.chats.Get(id); err != nil {
		apiError(w, err)
		return false
	}
	return true
}

func (h *handler) getChatSupervision(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !h.chatExists(w, id) {
		return
	}
	stored, err := h.executions.ChatConfig(r.Context(), id)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChatSupervisionJSON(stored))
}

// putChatSupervision stores the next revision of a chat's policy. It
// applies to runs started afterwards; running runs keep their snapshots.
func (h *handler) putChatSupervision(w http.ResponseWriter, r *http.Request) {
	var request putChatSupervisionRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ExpectedRevision == nil || *request.ExpectedRevision < 0 {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "expectedRevision is required (0 when the chat has no policy yet)")
		return
	}
	if !present(request.Config) {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "config is required")
		return
	}
	principal := principalOf(r)
	if principal == "" {
		apiError(w, entity.ErrUnauthenticated)
		return
	}
	id := r.PathValue("id")
	if !h.chatExists(w, id) {
		return
	}
	config, err := h.executions.PrepareChatConfig(r.Context(), principal, request.Config)
	if err != nil {
		apiError(w, err)
		return
	}
	stored, err := h.executions.SaveChatConfig(r.Context(), principal, id, config, *request.ExpectedRevision)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChatSupervisionJSON(stored))
}

// validateSupervision checks a draft without storing or running it. A
// draft may be partial; the documented defaults fill the rest.
func (h *handler) validateSupervision(w http.ResponseWriter, r *http.Request) {
	var request validateSupervisionRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	result, err := h.executions.Validate(r.Context(), strings.TrimSpace(request.WorkflowID), request.Config)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, validationJSON{Valid: result.Valid, Errors: result.Errors, Warnings: result.Warnings})
}

func (h *handler) getExecution(w http.ResponseWriter, r *http.Request) {
	execution, err := h.executions.Execution(r.Context(), r.PathValue("id"))
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.executionView(r, execution))
}

func (h *handler) listDecisions(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit := 50
	if value := query.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	items, next, err := h.executions.Decisions(r.Context(), r.PathValue("id"), limit, query.Get("cursor"))
	if err != nil {
		apiError(w, err)
		return
	}
	result := decisionsJSON{Items: make([]decisionJSON, 0, len(items)), NextCursor: optional(next)}
	names := &actorNames{identity: h.identity}
	for _, item := range items {
		result.Items = append(result.Items, names.decision(r.Context(), item))
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) executionCommand(w http.ResponseWriter, r *http.Request) {
	var request commandRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ExpectedRevision == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "expectedRevision is required")
		return
	}
	result, err := h.executions.Command(r.Context(), principalOf(r), r.PathValue("id"), entity.ExecutionCommandRequest{
		Command: request.Command, StepID: strings.TrimSpace(request.StepID), ExpectedRevision: *request.ExpectedRevision,
		RequestID: strings.TrimSpace(request.RequestID), Reason: request.Reason, InterventionID: request.InterventionID, Resolution: request.Resolution,
	})
	caller, identified := callerOf(r)
	if err != nil {
		if identified && h.identity != nil && errors.Is(err, entity.ErrPermissionDenied) {
			// The service refused on the execution's current state; the
			// denial is audited like a route denial.
			h.identity.RecordDenied(r.Context(), caller, "supervision."+request.Command, "run", r.PathValue("id"), "permission_denied")
		}
		apiError(w, err)
		return
	}
	if identified && h.identity != nil {
		h.identity.RecordAllowed(r.Context(), caller, "supervision."+request.Command, "run", r.PathValue("id"),
			map[string]string{"revision": strconv.FormatInt(result.Execution.Revision, 10), "requestId": result.RequestID})
	}
	writeJSON(w, http.StatusAccepted, commandResponse{Accepted: result.Accepted, RequestID: result.RequestID, Execution: h.executionView(r, result.Execution)})
}

// superviseWithPolicy starts a supervised execution of an existing run
// with a chat's policy or an inline one: 202 when it starts, 200 when the
// run already had one. Linking a chat alone never changes a run; this
// explicit request does.
func (h *handler) superviseWithPolicy(w http.ResponseWriter, r *http.Request, request superviseRequest) {
	if h.executions == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervise mode is not available")
		return
	}
	principal := principalOf(r)
	runID := r.PathValue("id")
	run, err := h.service.Get(runID)
	if err != nil {
		apiError(w, err)
		return
	}
	var stored entity.StoredSupervisionConfig
	switch {
	case request.ChatID != "" && present(request.Config):
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "send either chatId or config, not both")
		return
	case request.ChatID != "":
		revision := int64(0)
		if request.SupervisionConfigRevision != nil {
			revision = *request.SupervisionConfigRevision
		}
		if !h.chatExists(w, request.ChatID) {
			return
		}
		stored, err = h.executions.ResolveRunConfig(r.Context(), principal, request.ChatID, revision, run.Definition)
	default:
		if request.SupervisionConfigRevision != nil {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervisionConfigRevision needs chatId")
			return
		}
		// An inline policy is new policy: operators use approved (saved)
		// chat policies instead.
		if !h.permit(w, r, entity.PermPolicyWrite, "run", runID) {
			return
		}
		var config entity.SupervisionConfig
		config, err = h.executions.PrepareChatConfig(r.Context(), principal, request.Config)
		stored = entity.StoredSupervisionConfig{Config: config}
	}
	if err != nil {
		apiError(w, err)
		return
	}
	execution, created, err := h.executions.Attach(r.Context(), principal, runID, stored)
	if err != nil {
		apiError(w, err)
		return
	}
	response := superviseResponse{supervisionJSON: supervisionJSON{RunID: runID, Status: string(entity.SupervisionInactive)}}
	if current := h.supervisionOf(r, runID); current != nil {
		response.supervisionJSON = *current
	}
	result := h.executionView(r, execution)
	response.Execution = &result
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	writeJSON(w, status, response)
}

// guardRunControl sends a legacy run action of a run with an active
// supervised execution through the same checks as supervision commands.
// It reports whether the request was answered.
func (h *handler) guardRunControl(w http.ResponseWriter, r *http.Request, action string) bool {
	if h.executions == nil {
		return false
	}
	handled, err := h.executions.GuardRunControl(r.Context(), principalOf(r), r.PathValue("id"), action)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return false // the legacy handler answers in its own format
		}
		apiError(w, err)
		return true
	}
	if handled {
		w.WriteHeader(http.StatusNoContent)
	}
	return handled
}

// ---- Live events ----

// supervisionEventJSON is the envelope of the supervise-mode events.
type supervisionEventJSON struct {
	EventID    string    `json:"eventId"`
	RunID      string    `json:"runId"`
	Revision   int64     `json:"revision"`
	OccurredAt time.Time `json:"occurredAt"`
	Data       any       `json:"data"`
}

type namedEvent struct {
	name string
	data any
}

// executionEvents tracks what one stream already sent and returns the
// supervise-mode events for the latest state. The first call sends the
// current execution but not the existing decisions, which the client
// fetches as a snapshot.
type executionEvents struct {
	executions ports.SupervisedExecutionService
	runID      string
	last       *entity.SupervisedExecution
	seen       map[string]string
	primed     bool
	// metrics, when set, records how long a change took to reach the
	// stream.
	metrics ports.SupervisionMetrics
	// caller, when set, narrows the offered commands; the stream's
	// identity check updates it when the caller's permissions change.
	caller *entity.Principal
	names  *actorNames
}

func (e *executionEvents) decision(ctx context.Context, d entity.SupervisorDecision) decisionJSON {
	if e.names == nil {
		e.names = &actorNames{}
	}
	return e.names.decision(ctx, d)
}

func (e *executionEvents) next(ctx context.Context) []namedEvent {
	execution, err := e.executions.Execution(ctx, e.runID)
	if err != nil {
		return nil
	}
	var events []namedEvent
	envelope := func(id string, data any) supervisionEventJSON {
		return supervisionEventJSON{EventID: id, RunID: e.runID, Revision: execution.Revision, OccurredAt: execution.UpdatedAt.UTC(), Data: data}
	}
	revisionID := e.runID + ":" + strconv.FormatInt(execution.Revision, 10)
	if e.last == nil || execution.Revision > e.last.Revision {
		prev := e.last
		events = append(events, namedEvent{"supervision.execution.updated", envelope("execution:"+revisionID, executionFor(e.caller, execution))})
		if e.metrics != nil && prev != nil {
			e.metrics.EventDelivered("supervision.execution.updated", time.Since(execution.UpdatedAt))
		}
		if execution.Status == entity.ExecutionRetrying && (prev == nil || prev.Status != entity.ExecutionRetrying || !prev.NextActionAt.Equal(execution.NextActionAt)) {
			data := map[string]any{"stepId": optional(execution.CurrentStepID), "retryCount": execution.RetryCount, "nextAttemptAt": execution.NextActionAt.UTC()}
			events = append(events, namedEvent{"supervision.retry.scheduled", envelope("retry:"+revisionID, data)})
		}
		if i := execution.Intervention; i != nil && (prev == nil || prev.Intervention == nil || prev.Intervention.ID != i.ID) {
			events = append(events, namedEvent{"supervision.intervention.required", envelope("intervention:"+i.ID+":required", executionFor(e.caller, execution).Intervention)})
		}
		if prev != nil && prev.Intervention != nil && (execution.Intervention == nil || execution.Intervention.ID != prev.Intervention.ID) {
			id := prev.Intervention.ID
			events = append(events, namedEvent{"supervision.intervention.resolved", envelope("intervention:"+id+":resolved", map[string]string{"id": id})})
		}
		e.last = &execution
	}
	decisions, _, err := e.executions.Decisions(ctx, e.runID, 50, "")
	if err != nil {
		return events
	}
	if e.seen == nil {
		e.seen = make(map[string]string)
	}
	for i := len(decisions) - 1; i >= 0; i-- { // oldest first
		d := decisions[i]
		outcome, known := e.seen[d.ID]
		e.seen[d.ID] = d.Outcome
		if !e.primed {
			continue
		}
		switch {
		case !known:
			events = append(events, namedEvent{"supervision.decision.created", envelope("decision:"+d.ID+":created", e.decision(ctx, d))})
		case outcome != d.Outcome:
			events = append(events, namedEvent{"supervision.decision.updated", envelope("decision:"+d.ID+":"+d.Outcome, e.decision(ctx, d))})
		}
	}
	e.primed = true
	return events
}
