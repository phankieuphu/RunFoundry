package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

// fakeExecutions records calls and answers like the service would. It
// validates policies with the real validator.
type fakeExecutions struct {
	mu         sync.Mutex
	principal  string
	saved      []entity.StoredSupervisionConfig
	saveErr    error
	execution  entity.SupervisedExecution
	executions int
	decisions  []entity.SupervisorDecision
	command    entity.ExecutionCommandRequest
	commandErr error
	attached   *entity.StoredSupervisionConfig
	attachErr  error
	guardErr   error
	guarded    []string
	// chats is where CreateChatConfig stores the chat, as the real
	// repository does in the same transaction as the policy.
	chats ports.ChatRepository
}

func (f *fakeExecutions) CreateChatConfig(ctx context.Context, principal string, chat entity.Chat, config entity.SupervisionConfig) (entity.StoredSupervisionConfig, error) {
	stored, err := f.SaveChatConfig(ctx, principal, chat.ID, config, 0)
	if err != nil {
		return stored, err // neither the chat nor the policy is stored
	}
	if f.chats != nil {
		if err := f.chats.Save(chat); err != nil {
			return entity.StoredSupervisionConfig{}, err
		}
	}
	return stored, nil
}

var _ ports.SupervisedExecutionService = (*fakeExecutions)(nil)

func (f *fakeExecutions) Validate(_ context.Context, workflowID string, draft json.RawMessage) (ports.SupervisionValidation, error) {
	config, issues := services.DecodeSupervisionConfig(draft)
	result := ports.SupervisionValidation{Config: config, Errors: []entity.PolicyIssue{}, Warnings: []entity.PolicyIssue{}}
	if len(issues) > 0 {
		result.Errors = issues
		return result, nil
	}
	var steps []string
	if workflowID != "" {
		steps = []string{"plan", "create-pr"}
	}
	errs, warnings := services.ValidateSupervisionConfig(config, services.DefaultSupervisionBounds, steps)
	result.Errors, result.Warnings = append(result.Errors, errs...), append(result.Warnings, warnings...)
	result.Valid = len(result.Errors) == 0
	return result, nil
}

func (f *fakeExecutions) PrepareChatConfig(ctx context.Context, principal string, draft json.RawMessage) (entity.SupervisionConfig, error) {
	result, _ := f.Validate(ctx, "", draft)
	if !result.Valid {
		return result.Config, &entity.PolicyError{Issues: result.Errors}
	}
	if result.Config.Enabled && principal == "" {
		return result.Config, entity.ErrUnauthenticated
	}
	return result.Config, nil
}

func (f *fakeExecutions) SaveChatConfig(_ context.Context, principal, chatID string, config entity.SupervisionConfig, expected int64) (entity.StoredSupervisionConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.principal = principal
	if f.saveErr != nil {
		return entity.StoredSupervisionConfig{}, f.saveErr
	}
	if int64(len(f.saved)) != expected {
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	stored := entity.StoredSupervisionConfig{ID: "cfg_123", ChatID: chatID, Revision: expected + 1, Config: config, CreatedBy: principal,
		CreatedAt: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}
	f.saved = append(f.saved, stored)
	return stored, nil
}

func (f *fakeExecutions) ChatConfig(_ context.Context, chatID string) (entity.StoredSupervisionConfig, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.saved) == 0 {
		return entity.StoredSupervisionConfig{}, entity.ErrSupervisionConfigNotFound
	}
	return f.saved[len(f.saved)-1], nil
}

func (f *fakeExecutions) ResolveRunConfig(ctx context.Context, principal, chatID string, revision int64, _ entity.Definition) (entity.StoredSupervisionConfig, error) {
	if principal == "" {
		return entity.StoredSupervisionConfig{}, entity.ErrUnauthenticated
	}
	stored, err := f.ChatConfig(ctx, chatID)
	if err != nil {
		return stored, err
	}
	if revision != 0 && revision != stored.Revision {
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	return stored, nil
}

func (f *fakeExecutions) Attach(_ context.Context, principal, runID string, config entity.StoredSupervisionConfig) (entity.SupervisedExecution, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.principal, f.attached = principal, &config
	if f.attachErr != nil {
		return entity.SupervisedExecution{}, false, f.attachErr
	}
	f.execution.RunID = runID
	return f.execution, true, nil
}

func (f *fakeExecutions) Execution(context.Context, string) (entity.SupervisedExecution, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.executions++
	if f.execution.RunID == "" {
		return entity.SupervisedExecution{}, entity.ErrExecutionNotFound
	}
	return f.execution, nil
}

func (f *fakeExecutions) Decisions(_ context.Context, _ string, limit int, cursor string) ([]entity.SupervisorDecision, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cursor == "bad" {
		return nil, "", errors.Join(entity.ErrInvalid, errors.New("invalid cursor"))
	}
	if len(f.decisions) > limit {
		return f.decisions[:limit], "next-page", nil
	}
	return f.decisions, "", nil
}

func (f *fakeExecutions) Command(_ context.Context, principal, runID string, request entity.ExecutionCommandRequest) (ports.SupervisionCommandResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.principal, f.command = principal, request
	if f.commandErr != nil {
		return ports.SupervisionCommandResult{}, f.commandErr
	}
	next := f.execution
	next.Revision++
	next.Status = entity.ExecutionRetrying
	return ports.SupervisionCommandResult{Accepted: true, RequestID: request.RequestID, Execution: next}, nil
}

func (f *fakeExecutions) GuardRunControl(_ context.Context, principal, _ string, action string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.principal = principal
	f.guarded = append(f.guarded, action)
	if f.guardErr != nil {
		return false, f.guardErr
	}
	return action == "cancel", nil
}

var paused = entity.SupervisedExecution{RunID: "run_123", Status: entity.ExecutionPaused, Revision: 12, CurrentStepID: "merge-pr", RetryCount: 1,
	Intervention: &entity.Intervention{ID: "int_123", Reason: "approval_required", Message: "A required review is missing.",
		AvailableResolutions: []string{"recheck_approval"}, DeadlineAt: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)},
	UpdatedAt: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}

func executionHandler(t *testing.T, fake *fakeExecutions) (http.Handler, http.Handler, ports.ChatService) {
	t.Helper()
	store := &chatStore{chats: make(map[string]entity.Chat)}
	fake.chats = store
	chats, err := services.NewChatService(services.NewRunner(map[string]ports.Provider{"claude": echoProvider{}}), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chats.Close() })
	runs := &modelStartRecorder{run: entity.Run{ID: "run_123", State: entity.Running, Definition: entity.Definition{ID: "feature-implementation"}}}
	inner := New("127.0.0.1:7340", Options{Runs: runs, Workflows: modelWorkflow{}, Chats: chats, Executions: fake, LocalSessionKey: testSessionKey})
	return signedIn(inner), inner, chats
}

const supervisedChatBody = `{"provider":"claude","content":"Implement the requested feature and create a PR.","supervision":{
	"schemaVersion":1,"enabled":true,"instructions":"Pause when a required approval is missing.","decisionMode":"hybrid","rules":[],
	"retryPolicy":{"maxRetries":3,"initialDelaySeconds":5,"maxDelaySeconds":300,"backoff":"exponential",
		"eligibleErrors":["network_timeout","rate_limited","server_error"],"fallback":"pause"},
	"limits":{"maxLoopIterations":100,"executionTimeoutSeconds":3600,"interventionTimeoutSeconds":86400},"requestedCapabilities":[]}}`

func TestCreateSupervisedChat(t *testing.T) {
	fake := &fakeExecutions{}
	h, anonymous, chats := executionHandler(t, fake)
	recorder, body := doJSON(t, h, http.MethodPost, "/api/chats", supervisedChatBody)
	supervision, _ := body["supervision"].(map[string]any)
	if recorder.Code != http.StatusCreated || body["provider"] != "claude" || body["runId"] != nil ||
		supervision["enabled"] != true || supervision["configId"] != "cfg_123" || supervision["revision"] != float64(1) {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if fake.principal != entity.LocalPrincipal || fake.saved[0].ChatID != body["id"] || fake.saved[0].Config.Instructions == "" {
		t.Fatalf("saved = %+v by %q", fake.saved, fake.principal)
	}

	// Without supervision the original contract is unchanged.
	recorder, body = doJSON(t, h, http.MethodPost, "/api/chats", `{"provider":"claude","content":"hi"}`)
	if recorder.Code != http.StatusCreated || len(body) != 1 || body["id"] == "" {
		t.Fatalf("plain chat: %d %s", recorder.Code, recorder.Body)
	}

	before, _ := chats.List()
	// An enabled policy needs a signed-in principal.
	recorder, body = doJSON(t, anonymous, http.MethodPost, "/api/chats", supervisedChatBody)
	if recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized {
		t.Fatalf("anonymous: %d %s", recorder.Code, recorder.Body)
	}
	// Invalid and unsafe policies are refused with details, and no chat is created.
	invalid := `{"provider":"claude","content":"x","supervision":{"enabled":true,"rules":[{"id":"r","type":"if",
		"condition":{"field":"error.nope","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}}`
	recorder, body = doJSON(t, h, http.MethodPost, "/api/chats", invalid)
	details, _ := body["details"].([]any)
	if recorder.Code != http.StatusUnprocessableEntity || body["code"] != codeInvalidPolicy || len(details) != 1 ||
		details[0].(map[string]any)["path"] != "rules[0].condition.field" {
		t.Fatalf("invalid policy: %d %s", recorder.Code, recorder.Body)
	}
	unsafe := `{"provider":"claude","content":"x","supervision":{"enabled":true,"rules":[{"id":"r","type":"if","script":"curl evil",
		"condition":{"field":"error.category","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}}`
	if recorder, body = doJSON(t, h, http.MethodPost, "/api/chats", unsafe); recorder.Code != http.StatusUnprocessableEntity || body["code"] != codeUnsafeExpression {
		t.Fatalf("unsafe policy: %d %s", recorder.Code, recorder.Body)
	}
	// A storage failure for the policy creates no chat either.
	fake.saveErr = errors.New("database down")
	if recorder, _ = doJSON(t, h, http.MethodPost, "/api/chats", supervisedChatBody); recorder.Code != http.StatusInternalServerError {
		t.Fatalf("storage failure: %d %s", recorder.Code, recorder.Body)
	}
	if after, _ := chats.List(); len(after) != len(before) {
		t.Fatalf("chats created despite refused policies: %d -> %d", len(before), len(after))
	}
}

func TestChatSupervisionGetAndPut(t *testing.T) {
	fake := &fakeExecutions{}
	h, anonymous, _ := executionHandler(t, fake)
	_, body := doJSON(t, h, http.MethodPost, "/api/chats", `{"provider":"claude","content":"hi"}`)
	id := body["id"].(string)
	if recorder, body := doJSON(t, h, http.MethodGet, "/api/chats/"+id+"/supervision", ""); recorder.Code != http.StatusNotFound || body["code"] != codeSupervisionNotFound {
		t.Fatalf("no policy: %d %s", recorder.Code, recorder.Body)
	}
	if recorder, body := doJSON(t, h, http.MethodGet, "/api/chats/missing/supervision", ""); recorder.Code != http.StatusNotFound || body["code"] != codeChatNotFound {
		t.Fatalf("missing chat: %d %s", recorder.Code, recorder.Body)
	}
	put := `{"expectedRevision":0,"config":{"enabled":true}}`
	if recorder, _ := doJSON(t, anonymous, http.MethodPut, "/api/chats/"+id+"/supervision", put); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous put: %d", recorder.Code)
	}
	recorder, body := doJSON(t, h, http.MethodPut, "/api/chats/"+id+"/supervision", put)
	config, _ := body["config"].(map[string]any)
	retry, _ := config["retryPolicy"].(map[string]any)
	if recorder.Code != http.StatusOK || body["revision"] != float64(1) || retry["maxRetries"] != float64(3) {
		t.Fatalf("put: %d %s", recorder.Code, recorder.Body)
	}
	if recorder, body = doJSON(t, h, http.MethodPut, "/api/chats/"+id+"/supervision", put); recorder.Code != http.StatusConflict || body["code"] != codeStaleRevision {
		t.Fatalf("stale put: %d %s", recorder.Code, recorder.Body)
	}
	if recorder, _ = doJSON(t, h, http.MethodPut, "/api/chats/"+id+"/supervision", `{"config":{}}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing revision: %d", recorder.Code)
	}
	if recorder, body = doJSON(t, h, http.MethodGet, "/api/chats/"+id+"/supervision", ""); recorder.Code != http.StatusOK || body["configId"] != "cfg_123" {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body)
	}
}

func TestValidateSupervision(t *testing.T) {
	h, anonymous, _ := executionHandler(t, &fakeExecutions{})
	// Validation needs no sign-in and accepts partial drafts.
	recorder, body := doJSON(t, anonymous, http.MethodPost, "/api/supervision/validate",
		`{"workflowId":"feature-implementation","config":{"schemaVersion":1,"enabled":true,"rules":[]}}`)
	if recorder.Code != http.StatusOK || body["valid"] != true || len(body["errors"].([]any)) != 0 {
		t.Fatalf("valid: %d %s", recorder.Code, recorder.Body)
	}
	recorder, body = doJSON(t, h, http.MethodPost, "/api/supervision/validate", `{"workflowId":"feature-implementation","config":{"rules":[
		{"id":"r","type":"if","condition":{"field":"error.nope","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}}`)
	errs, _ := body["errors"].([]any)
	if recorder.Code != http.StatusOK || body["valid"] != false || len(errs) != 1 {
		t.Fatalf("invalid: %d %s", recorder.Code, recorder.Body)
	}
	first := errs[0].(map[string]any)
	if first["path"] != "rules[0].condition.field" || first["code"] != "UNKNOWN_FIELD" || first["message"] != "The selected field is unavailable." {
		t.Fatalf("error = %v", first)
	}
	// Step references are checked against the workflow.
	_, body = doJSON(t, h, http.MethodPost, "/api/supervision/validate", `{"workflowId":"feature-implementation","config":{"rules":[
		{"id":"r","type":"if","condition":{"field":"steps.deploy.status","operator":"eq","value":"failed"},"then":[{"action":"pause"}]}]}}`)
	if body["valid"] != false || !strings.Contains(recorder.Body.String()+toJSON(body), "UNKNOWN_STEP") {
		t.Fatalf("unknown step: %v", body)
	}
}

func toJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func TestExecutionStatusAndDecisions(t *testing.T) {
	fake := &fakeExecutions{}
	h, _, _ := executionHandler(t, fake)
	if recorder, body := doJSON(t, h, http.MethodGet, "/api/runs/run_123/supervision/execution", ""); recorder.Code != http.StatusNotFound || body["code"] != codeSupervisionNotFound {
		t.Fatalf("no execution: %d %s", recorder.Code, recorder.Body)
	}
	fake.execution = paused
	recorder, body := doJSON(t, h, http.MethodGet, "/api/runs/run_123/supervision/execution", "")
	intervention, _ := body["intervention"].(map[string]any)
	if recorder.Code != http.StatusOK || body["status"] != "paused" || body["revision"] != float64(12) || body["currentStepId"] != "merge-pr" ||
		body["nextAttemptAt"] != nil || toJSON(body["allowedCommands"]) != `["resume","retry","resolve","stop"]` ||
		intervention["id"] != "int_123" || intervention["deadlineAt"] != "2026-12-29T10:00:00Z" {
		t.Fatalf("execution: %d %s", recorder.Code, recorder.Body)
	}
	fake.decisions = []entity.SupervisorDecision{
		{ID: "decision_2", RunID: "run_123", Action: "pause", Source: "safety", Explanation: "Approval missing.", Outcome: "succeeded", CreatedAt: paused.UpdatedAt},
		{ID: "decision_1", RunID: "run_123", StepID: "create-pr", Action: "retry", Source: "default", ErrorCategory: "network_timeout",
			Explanation: "GitHub timed out and no matching PR was found.", Outcome: "succeeded", CreatedAt: paused.UpdatedAt},
	}
	recorder, body = doJSON(t, h, http.MethodGet, "/api/runs/run_123/supervision/decisions?limit=1", "")
	items, _ := body["items"].([]any)
	if recorder.Code != http.StatusOK || len(items) != 1 || body["nextCursor"] != "next-page" {
		t.Fatalf("decisions: %d %s", recorder.Code, recorder.Body)
	}
	first := items[0].(map[string]any)
	if first["stepId"] != nil || first["errorCategory"] != nil || first["source"] != "safety" {
		t.Fatalf("decision = %v", first)
	}
	if _, body = doJSON(t, h, http.MethodGet, "/api/runs/run_123/supervision/decisions", ""); body["nextCursor"] != nil {
		t.Fatalf("last page cursor: %v", body)
	}
	for _, query := range []string{"?limit=0", "?limit=500", "?limit=x", "?cursor=bad"} {
		if recorder, _ := doJSON(t, h, http.MethodGet, "/api/runs/run_123/supervision/decisions"+query, ""); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", query, recorder.Code)
		}
	}
}

func TestExecutionCommands(t *testing.T) {
	fake := &fakeExecutions{execution: paused}
	h, anonymous, _ := executionHandler(t, fake)
	body := `{"command":"retry","stepId":"create-pr","expectedRevision":12,"requestId":"f349e378-a21c-4bd2-90ef-05386a77d601","reason":"Repository access has been restored."}`
	recorder, response := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervision/commands", body)
	execution, _ := response["execution"].(map[string]any)
	if recorder.Code != http.StatusAccepted || response["accepted"] != true || response["requestId"] != "f349e378-a21c-4bd2-90ef-05386a77d601" ||
		execution["status"] != "retrying" || execution["revision"] != float64(13) {
		t.Fatalf("command: %d %s", recorder.Code, recorder.Body)
	}
	if fake.principal != entity.LocalPrincipal || fake.command.StepID != "create-pr" || fake.command.ExpectedRevision != 12 {
		t.Fatalf("command sent = %+v by %q", fake.command, fake.principal)
	}
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervision/commands", `{"command":"stop","requestId":"x"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing revision: %d", recorder.Code)
	}
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervision/commands", `{"command":"stop","expectedRevision":1,"requestId":"x","extra":1}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", recorder.Code)
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{entity.ErrUnauthenticated, http.StatusUnauthorized, codeUnauthorized},
		{entity.ErrActionForbidden, http.StatusForbidden, codeActionForbidden},
		{entity.ErrNotFound, http.StatusNotFound, codeRunNotFound},
		{entity.ErrStaleRevision, http.StatusConflict, codeStaleRevision},
		{entity.ErrInvalidTransition, http.StatusConflict, codeInvalidTransition},
		{entity.ErrIdempotencyConflict, http.StatusConflict, codeIdempotency},
		{entity.ErrInvalid, http.StatusBadRequest, codeInvalidRequest},
	} {
		fake.commandErr = tc.err
		recorder, response := doJSON(t, anonymous, http.MethodPost, "/api/runs/run_123/supervision/commands", body)
		if recorder.Code != tc.status || response["code"] != tc.code {
			t.Errorf("%v: %d %s", tc.err, recorder.Code, recorder.Body)
		}
	}
}

func TestStartRunWithChatPolicy(t *testing.T) {
	fake := &fakeExecutions{execution: entity.SupervisedExecution{Status: entity.ExecutionPending, Revision: 1}}
	store := &chatStore{chats: make(map[string]entity.Chat)}
	fake.chats = store
	chats, err := services.NewChatService(services.NewRunner(map[string]ports.Provider{"claude": echoProvider{}}), store)
	if err != nil {
		t.Fatal(err)
	}
	defer chats.Close()
	runs := &cancelRecorder{modelStartRecorder: modelStartRecorder{run: entity.Run{ID: "run-1042", State: entity.Running, Definition: entity.Definition{ID: "w"}}}}
	inner := New("127.0.0.1:7340", Options{Runs: runs, Workflows: modelWorkflow{}, Chats: chats, Executions: fake, LocalSessionKey: testSessionKey})
	h := signedIn(inner)
	_, created := doJSON(t, h, http.MethodPost, "/api/chats", supervisedChatBody)
	chatID := created["id"].(string)

	start := `{"workflow":"feature-implementation","inputs":{"brief":"b"},"chatId":"` + chatID + `","supervise":true,"supervisionConfigRevision":1}`
	recorder, body := doJSON(t, h, http.MethodPost, "/api/runs", start)
	execution, _ := body["execution"].(map[string]any)
	if recorder.Code != http.StatusCreated || body["id"] != "run-1042" || execution["status"] != "pending" {
		t.Fatalf("start: %d %s", recorder.Code, recorder.Body)
	}
	// The policy replaces the AI supervisor and is snapshotted for the run.
	if !runs.input.Unsupervised || runs.input.Supervise || fake.attached == nil || fake.attached.Revision != 1 {
		t.Fatalf("input %+v, attached %+v", runs.input, fake.attached)
	}
	// The run is created on hold and released only once supervision is
	// stored, so no step runs unsupervised.
	if !runs.input.Hold || !slices.Equal(runs.resumed, []string{"run-1042"}) {
		t.Fatalf("hold %v, resumed %v", runs.input.Hold, runs.resumed)
	}
	if chat, _ := chats.Get(chatID); chat.RunID != "run-1042" {
		t.Fatalf("chat not linked: %q", chat.RunID)
	}
	for _, tc := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"stale revision", `{"workflow":"w","inputs":{"brief":"b"},"chatId":"` + chatID + `","supervise":true,"supervisionConfigRevision":7}`, http.StatusConflict, codeStaleRevision},
		{"unknown chat", `{"workflow":"w","inputs":{"brief":"b"},"chatId":"nope","supervise":true}`, http.StatusNotFound, codeChatNotFound},
		{"revision without chat", `{"workflow":"w","inputs":{"brief":"b"},"supervise":true,"supervisionConfigRevision":1}`, http.StatusBadRequest, codeInvalidRequest},
		{"revision without supervise", `{"workflow":"w","inputs":{"brief":"b"},"chatId":"` + chatID + `","supervisionConfigRevision":1}`, http.StatusBadRequest, codeInvalidRequest},
	} {
		if recorder, body := doJSON(t, h, http.MethodPost, "/api/runs", tc.body); recorder.Code != tc.status || body["code"] != tc.code {
			t.Errorf("%s: %d %s", tc.name, recorder.Code, recorder.Body)
		}
	}
	if recorder, body := doJSON(t, inner, http.MethodPost, "/api/runs", start); recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized {
		t.Fatalf("anonymous supervised start: %d %s", recorder.Code, recorder.Body)
	}
	// When the execution cannot start, the run on hold is discarded and
	// never released: zero steps run.
	fake.attachErr = errors.New("database down")
	runs.resumed = nil
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs", start); recorder.Code != http.StatusInternalServerError || runs.canceled != "run-1042" || len(runs.resumed) != 0 {
		t.Fatalf("attach failure: %d, canceled %q, resumed %v", recorder.Code, runs.canceled, runs.resumed)
	}
}

func TestStartRunWithInlinePolicy(t *testing.T) {
	fake := &fakeExecutions{execution: entity.SupervisedExecution{Status: entity.ExecutionPending, Revision: 1}}
	runs := &cancelRecorder{modelStartRecorder: modelStartRecorder{run: entity.Run{ID: "run-7", State: entity.Running, Definition: entity.Definition{ID: "w"}}}}
	inner := New("127.0.0.1:7340", Options{Runs: runs, Workflows: modelWorkflow{}, Executions: fake, LocalSessionKey: testSessionKey})
	h := signedIn(inner)

	start := `{"workflow":"feature-implementation","inputs":{"brief":"b"},"supervise":true,"supervision":{"schemaVersion":1,"enabled":true,"retryPolicy":{"maxRetries":2}}}`
	recorder, body := doJSON(t, h, http.MethodPost, "/api/runs", start)
	execution, _ := body["execution"].(map[string]any)
	if recorder.Code != http.StatusCreated || body["id"] != "run-1042" || execution["status"] != "pending" {
		t.Fatalf("start: %d %s", recorder.Code, recorder.Body)
	}
	if !runs.input.Unsupervised || runs.input.Supervise || fake.attached == nil || fake.attached.Config.RetryPolicy.MaxRetries != 2 || fake.attached.ChatID != "" {
		t.Fatalf("input %+v, attached %+v", runs.input, fake.attached)
	}
	for _, tc := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"without supervise", `{"workflow":"w","inputs":{"brief":"b"},"supervision":{"enabled":true}}`, http.StatusBadRequest, codeInvalidRequest},
		{"with chat", `{"workflow":"w","inputs":{"brief":"b"},"supervise":true,"chatId":"c","supervision":{"enabled":true}}`, http.StatusBadRequest, codeInvalidRequest},
		{"disabled", `{"workflow":"w","inputs":{"brief":"b"},"supervise":true,"supervision":{"enabled":false}}`, http.StatusBadRequest, codeInvalidRequest},
		{"unknown step", `{"workflow":"w","inputs":{"brief":"b"},"supervise":true,"supervision":{"enabled":true,"rules":[{"id":"r","type":"if","condition":{"field":"steps.nope.status","operator":"eq","value":"failed"},"then":[{"action":"pause"}]}]}}`, http.StatusUnprocessableEntity, codeInvalidPolicy},
		{"unsafe", `{"workflow":"w","inputs":{"brief":"b"},"supervise":true,"supervision":{"enabled":true,"rules":[{"id":"r","type":"if","condition":{"field":"error.message","operator":"eval","value":"x"},"then":[{"action":"pause"}]}]}}`, http.StatusUnprocessableEntity, ""},
	} {
		recorder, body := doJSON(t, h, http.MethodPost, "/api/runs", tc.body)
		if recorder.Code != tc.status || (tc.code != "" && body["code"] != tc.code) {
			t.Errorf("%s: %d %s", tc.name, recorder.Code, recorder.Body)
		}
	}
	if recorder, body := doJSON(t, inner, http.MethodPost, "/api/runs", start); recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized {
		t.Fatalf("anonymous inline start: %d %s", recorder.Code, recorder.Body)
	}
}

type cancelRecorder struct {
	modelStartRecorder
	canceled string
	resumed  []string
}

func (c *cancelRecorder) Cancel(id string) error {
	c.canceled = id
	return nil
}

// Resume records the release of a run started on hold.
func (c *cancelRecorder) Resume(id string) error {
	c.resumed = append(c.resumed, id)
	return nil
}

func TestSuperviseExistingRunWithPolicy(t *testing.T) {
	fake := &fakeExecutions{execution: entity.SupervisedExecution{Status: entity.ExecutionPending, Revision: 1}}
	h, _, _ := executionHandler(t, fake)
	recorder, body := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervise", `{"config":{"enabled":true}}`)
	execution, _ := body["execution"].(map[string]any)
	if recorder.Code != http.StatusAccepted || execution["runId"] != "run_123" || body["runId"] != "run_123" {
		t.Fatalf("supervise with policy: %d %s", recorder.Code, recorder.Body)
	}
	if fake.attached == nil || !fake.attached.Config.Enabled || fake.attached.Config.RetryPolicy.MaxRetries != 3 {
		t.Fatalf("attached = %+v", fake.attached)
	}
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervise", `{"chatId":"c","config":{"enabled":true}}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("both chat and config: %d", recorder.Code)
	}
	// Without activation sessions an empty body has nothing to activate.
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/run_123/supervise", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty body: %d %s", recorder.Code, recorder.Body)
	}
}

func TestLegacyRunControlsAreGuarded(t *testing.T) {
	fake := &fakeExecutions{}
	h, _, _ := executionHandler(t, fake)
	if recorder := doRequest(h, http.MethodPost, "/api/runs/run_123/cancel"); recorder.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d %s", recorder.Code, recorder.Body)
	}
	fake.guardErr = entity.ErrInvalidTransition
	recorder := doRequest(h, http.MethodPost, "/api/runs/run_123/retry")
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), codeInvalidTransition) {
		t.Fatalf("guarded retry: %d %s", recorder.Code, recorder.Body)
	}
	for _, path := range []string{"pause", "resume", "continue"} {
		doRequest(h, http.MethodPost, "/api/runs/run_123/"+path)
	}
	if strings.Join(fake.guarded, ",") != "cancel,retry,pause,resume,continue" {
		t.Fatalf("guarded = %v", fake.guarded)
	}
}

func doRequest(h http.Handler, method, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://127.0.0.1:7340"+path, nil)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

func TestRunEventsIncludeSupervisedExecution(t *testing.T) {
	runs := &watchRecorder{modelStartRecorder{run: entity.Run{ID: "run_123", State: entity.Running, Definition: entity.Definition{ID: "w"}}}}
	fake := &fakeExecutions{execution: paused, decisions: []entity.SupervisorDecision{{ID: "d1", RunID: "run_123", Action: "pause",
		Source: "safety", Outcome: "succeeded", CreatedAt: paused.UpdatedAt}}}
	server := httptest.NewServer(nil)
	defer server.Close()
	server.Config.Handler = New(strings.TrimPrefix(server.URL, "http://"), Options{Runs: runs, Executions: fake})
	response, err := http.Get(server.URL + "/api/runs/run_123/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	events := string(data)
	// The execution is sent once per revision; the intervention once; the
	// existing decision is part of the snapshot the client fetches.
	if strings.Count(events, "event: supervision.execution.updated") != 1 || strings.Count(events, "event: supervision.intervention.required") != 1 ||
		strings.Contains(events, "supervision.decision.created") || !strings.Contains(events, `"eventId":"execution:run_123:12"`) ||
		!strings.Contains(events, `"revision":12`) || !strings.Contains(events, `"occurredAt":"2026-12-28T10:00:00Z"`) {
		t.Fatalf("events:\n%s", events)
	}
}

func TestExecutionEventsReportChanges(t *testing.T) {
	fake := &fakeExecutions{execution: paused}
	events := &executionEvents{executions: fake, runID: "run_123"}
	ctx := context.Background()
	names := func(list []namedEvent) string {
		var n []string
		for _, e := range list {
			n = append(n, e.name)
		}
		return strings.Join(n, ",")
	}
	if got := names(events.next(ctx)); got != "supervision.execution.updated,supervision.intervention.required" {
		t.Fatalf("first = %s", got)
	}
	if got := names(events.next(ctx)); got != "" {
		t.Fatalf("unchanged = %s", got)
	}
	retrying := paused
	retrying.Revision, retrying.Status, retrying.Intervention = 13, entity.ExecutionRetrying, nil
	retrying.NextActionAt = paused.UpdatedAt.Add(5 * time.Second)
	fake.execution = retrying
	fake.decisions = []entity.SupervisorDecision{{ID: "d2", RunID: "run_123", Action: "retry", Source: "human", Outcome: "pending", CreatedAt: paused.UpdatedAt}}
	if got := names(events.next(ctx)); got != "supervision.execution.updated,supervision.retry.scheduled,supervision.intervention.resolved,supervision.decision.created" {
		t.Fatalf("after retry = %s", got)
	}
	fake.decisions[0].Outcome = "succeeded"
	if got := names(events.next(ctx)); got != "supervision.decision.updated" {
		t.Fatalf("after outcome = %s", got)
	}
}

func TestMetricsEndpointIsBehindTheToken(t *testing.T) {
	served := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "supervision_jobs_pending 0\n") })
	h := New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Metrics: served, AuthToken: "secret"})
	if recorder := doAuthorized(t, h, http.MethodGet, "/api/metrics", "", "wrong"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", recorder.Code)
	}
	recorder := doAuthorized(t, h, http.MethodGet, "/api/metrics", "", "secret")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "supervision_jobs_pending") {
		t.Fatalf("metrics: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := doRequest(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}}), http.MethodGet, "/api/metrics"); recorder.Code != http.StatusNotFound {
		t.Fatalf("without metrics: %d", recorder.Code)
	}
}
