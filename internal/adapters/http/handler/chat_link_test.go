package handler

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

type chatStore struct {
	mu    sync.Mutex
	chats map[string]entity.Chat
}

func (m *chatStore) Save(chat entity.Chat) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	chat.Messages = slices.Clone(chat.Messages)
	m.chats[chat.ID] = chat
	return nil
}

func (m *chatStore) Get(id string) (entity.Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	chat, ok := m.chats[id]
	if !ok {
		return entity.Chat{}, entity.ErrChatNotFound
	}
	return chat, nil
}

func (m *chatStore) List() ([]entity.Chat, error) { return nil, nil }

// knownRuns answers Get for the runs it holds.
type knownRuns struct {
	ports.RunService
	runs map[string]entity.Run
}

func (k knownRuns) Get(id string) (entity.Run, error) {
	run, ok := k.runs[id]
	if !ok {
		return entity.Run{}, entity.ErrNotFound
	}
	return run, nil
}

type echoProvider struct{}

func (echoProvider) Generate(context.Context, string) (string, error) { return "ok", nil }

func TestChatRunLink(t *testing.T) {
	chats, err := services.NewChatService(services.NewRunner(map[string]ports.Provider{"claude": echoProvider{}}),
		&chatStore{chats: make(map[string]entity.Chat)})
	if err != nil {
		t.Fatal(err)
	}
	defer chats.Close()
	h := New("127.0.0.1:7340", Options{Runs: knownRuns{runs: map[string]entity.Run{"run-1042": {ID: "run-1042"}}}, Chats: chats})
	_, body := doJSON(t, h, http.MethodPost, "/api/chats", `{"provider":"claude","content":"hi"}`)
	id, _ := body["id"].(string)
	if id == "" {
		t.Fatalf("create: %v", body)
	}

	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodPut, "/api/chats/" + id + "/run", `{"runId":"nope"}`, http.StatusNotFound, codeRunNotFound},
		{http.MethodPut, "/api/chats/" + id + "/run", `{"runId":""}`, http.StatusBadRequest, codeInvalidRequest},
		{http.MethodPut, "/api/chats/missing/run", `{"runId":"run-1042"}`, http.StatusNotFound, codeChatNotFound},
	} {
		recorder, body := doJSON(t, h, tc.method, tc.path, tc.body)
		if recorder.Code != tc.status || body["code"] != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, recorder.Code, recorder.Body)
		}
	}

	recorder, body := doJSON(t, h, http.MethodPut, "/api/chats/"+id+"/run", `{"runId":"run-1042"}`)
	if recorder.Code != http.StatusOK || body["runId"] != "run-1042" {
		t.Fatalf("link: %d %s", recorder.Code, recorder.Body)
	}
	if _, body = doJSON(t, h, http.MethodGet, "/api/chats/"+id, ""); body["runId"] != "run-1042" {
		t.Fatalf("get after link: %v", body)
	}
	recorder, body = doJSON(t, h, http.MethodDelete, "/api/chats/"+id+"/run", "")
	if _, linked := body["runId"]; recorder.Code != http.StatusOK || linked {
		t.Fatalf("unlink: %d %s", recorder.Code, recorder.Body)
	}
}
