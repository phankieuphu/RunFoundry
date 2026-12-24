package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type memoryChats struct {
	mu    sync.Mutex
	chats map[string]entity.Chat
}

func (m *memoryChats) Save(chat entity.Chat) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	chat.Messages = slices.Clone(chat.Messages)
	m.chats[chat.ID] = chat
	return nil
}

func (m *memoryChats) Get(id string) (entity.Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	chat, ok := m.chats[id]
	if !ok {
		return entity.Chat{}, entity.ErrChatNotFound
	}
	chat.Messages = slices.Clone(chat.Messages)
	return chat, nil
}

func (m *memoryChats) List() ([]entity.Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var chats []entity.Chat
	for _, chat := range m.chats {
		chat.Messages = nil
		chats = append(chats, chat)
	}
	return chats, nil
}

type providerFunc func(context.Context, string) (string, error)

func (f providerFunc) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt)
}

func waitChat(t *testing.T, service ports.ChatService, id string) entity.Chat {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		chat, err := service.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if !chat.Pending() {
			return chat
		}
		if time.Now().After(deadline) {
			t.Fatalf("reply still pending: %+v", chat.Messages)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestChatConversation(t *testing.T) {
	var prompts []string
	var mu sync.Mutex
	runner := NewRunner(map[string]ports.Provider{
		"echo": providerFunc(func(_ context.Context, prompt string) (string, error) {
			mu.Lock()
			prompts = append(prompts, prompt)
			n := len(prompts)
			mu.Unlock()
			if n == 2 {
				return "", errors.New("provider down")
			}
			return "  reply " + string(rune('0'+n)) + "\n", nil
		}),
	})
	repo := &memoryChats{chats: make(map[string]entity.Chat)}
	service, err := NewChatService(runner, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()

	if _, err := service.Create("missing", "hi"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("unknown provider returned %v", err)
	}
	if _, err := service.Create("echo", "   "); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("blank message returned %v", err)
	}

	id, err := service.Create("echo", "Hello\nthere")
	if err != nil {
		t.Fatal(err)
	}
	chat := waitChat(t, service, id)
	if chat.Title != "Hello there" || len(chat.Messages) != 2 || chat.Messages[1].Content != "reply 1" {
		t.Fatalf("first exchange: %+v", chat)
	}
	if prompts[0] != "Hello\nthere" {
		t.Fatalf("first prompt should be the message itself, got %q", prompts[0])
	}

	if err := service.Send(id, "second"); err != nil {
		t.Fatal(err)
	}
	chat = waitChat(t, service, id)
	if last := chat.Messages[3]; last.State != entity.Failed || last.Error != "provider down" {
		t.Fatalf("failed reply: %+v", last)
	}

	if err := service.Send(id, "third"); err != nil {
		t.Fatal(err)
	}
	chat = waitChat(t, service, id)
	if len(chat.Messages) != 6 || chat.Messages[5].Content != "reply 3" {
		t.Fatalf("third exchange: %+v", chat.Messages)
	}
	want := "User:\nHello\nthere\n\nAssistant:\nreply 1\n\nUser:\nsecond\n\nUser:\nthird\n\nAssistant:\n"
	if !strings.HasSuffix(prompts[2], want) || strings.Contains(prompts[2], "provider down") {
		t.Fatalf("transcript prompt:\n%s", prompts[2])
	}
}

func TestChatCancelBusyAndRecovery(t *testing.T) {
	started := make(chan struct{}, 1)
	runner := NewRunner(map[string]ports.Provider{
		"block": providerFunc(func(ctx context.Context, _ string) (string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		}),
	})
	repo := &memoryChats{chats: make(map[string]entity.Chat)}
	service, err := NewChatService(runner, repo)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Create("block", "hi")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := service.Send(id, "again"); !errors.Is(err, entity.ErrChatBusy) {
		t.Fatalf("send while pending returned %v", err)
	}
	if err := service.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if reply := waitChat(t, service, id).Messages[1]; reply.State != entity.Canceled {
		t.Fatalf("canceled reply: %+v", reply)
	}
	if err := service.Cancel(id); !errors.Is(err, entity.ErrState) {
		t.Fatalf("cancel with nothing pending returned %v", err)
	}

	// Shutdown interrupts a pending reply.
	if err := service.Send(id, "again"); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	chat, _ := repo.Get(id)
	if reply := chat.Messages[3]; reply.State != entity.Interrupted {
		t.Fatalf("reply after Close: %+v", reply)
	}

	// A reply left running by a crash is marked interrupted on startup.
	chat.Messages = append(chat.Messages,
		entity.Message{Role: entity.User, Content: "x", State: entity.Succeeded},
		entity.Message{Role: entity.Assistant, State: entity.Running})
	repo.Save(chat)
	restarted, err := NewChatService(runner, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if reply := waitChat(t, restarted, id).Messages[5]; reply.State != entity.Interrupted {
		t.Fatalf("stranded reply: %+v", reply)
	}
}

func TestChatPromptTruncatesOldestTurns(t *testing.T) {
	big := strings.Repeat("a", entity.MaxPromptBytes/3)
	chat := entity.Chat{Messages: []entity.Message{
		{Role: entity.User, Content: "first " + big, State: entity.Succeeded},
		{Role: entity.Assistant, Content: "second " + big, State: entity.Succeeded},
		{Role: entity.User, Content: "third " + big, State: entity.Succeeded},
		{Role: entity.Assistant, Content: "fourth", State: entity.Succeeded},
		{Role: entity.User, Content: "fifth", State: entity.Succeeded},
	}}
	prompt, err := chat.Prompt()
	if err != nil {
		t.Fatal(err)
	}
	if len(prompt) > entity.MaxPromptBytes || strings.Contains(prompt, "first ") ||
		!strings.Contains(prompt, "Earlier messages were omitted") || !strings.Contains(prompt, "third ") {
		t.Fatalf("prompt not truncated as expected: %d bytes", len(prompt))
	}
}

func TestWorkflowDraftFollowUpAppearsInSameHistoryEntry(t *testing.T) {
	repo := &memoryChats{chats: make(map[string]entity.Chat)}
	service, err := NewChatService(NewRunner(nil), repo)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.RecordExchange("", "agent", "First idea", "First draft")
	if err != nil {
		t.Fatal(err)
	}
	nextID, err := service.RecordExchange(id, "agent", "Revise step two", "Revised draft")
	if err != nil {
		t.Fatal(err)
	}
	history, err := service.List()
	if err != nil || len(history) != 1 || nextID != id || history[0].Title != "First idea" {
		t.Fatalf("history = %+v, err = %v", history, err)
	}
	chat, err := service.Get(id)
	if err != nil || len(chat.Messages) != 4 || chat.Messages[3].Content != "Revised draft" {
		t.Fatalf("chat = %+v, err = %v", chat, err)
	}
}

// A chat links to a run explicitly; a reply in progress keeps the link.
func TestChatLinkRun(t *testing.T) {
	release := make(chan struct{})
	runner := NewRunner(map[string]ports.Provider{
		"slow": providerFunc(func(ctx context.Context, _ string) (string, error) {
			select {
			case <-release:
				return "answer", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}),
	})
	service, err := NewChatService(runner, &memoryChats{chats: make(map[string]entity.Chat)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if err := service.LinkRun("missing", "run-1"); !errors.Is(err, entity.ErrChatNotFound) {
		t.Fatalf("missing chat = %v", err)
	}
	id, err := service.Create("slow", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.LinkRun(id, "bad/id"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("invalid run ID = %v", err)
	}
	// Linked while the reply is pending: saving the reply keeps the link.
	if err := service.LinkRun(id, "run-1042"); err != nil {
		t.Fatal(err)
	}
	close(release)
	chat := waitChat(t, service, id)
	if chat.RunID != "run-1042" || chat.Messages[1].Content != "answer" {
		t.Fatalf("chat = %+v", chat)
	}
	if err := service.LinkRun(id, ""); err != nil {
		t.Fatal(err)
	}
	if chat, _ := service.Get(id); chat.RunID != "" {
		t.Fatalf("unlinked chat = %+v", chat)
	}
}
