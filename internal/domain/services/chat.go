package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// chatReplyTimeout bounds one provider call for a chat reply.
const chatReplyTimeout = 2 * time.Minute

type ChatService struct {
	runner     *Runner
	feed       *feed
	repository ports.ChatRepository
	mu         sync.Mutex
	replies    map[string]context.CancelFunc
	wg         sync.WaitGroup
	closed     bool
	storageErr error
}

// NewChatService marks replies left pending by a previous process as interrupted.
func NewChatService(runner *Runner, repository ports.ChatRepository) (ports.ChatService, error) {
	chats, err := repository.List()
	if err != nil {
		return nil, err
	}
	for _, summary := range chats {
		chat, err := repository.Get(summary.ID)
		if err != nil {
			return nil, err
		}
		if chat.Pending() {
			// Keep the partial reply saved before the stop.
			chat.FinishReply(entity.Interrupted, chat.Messages[len(chat.Messages)-1].Content, "application stopped")
			if err := repository.Save(chat); err != nil {
				return nil, err
			}
		}
	}
	return &ChatService{runner: runner, feed: newFeed(), repository: repository, replies: make(map[string]context.CancelFunc)}, nil
}

func (s *ChatService) Providers() []string {
	ids := make([]string, 0, len(s.runner.providers))
	for id := range s.runner.providers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (s *ChatService) Create(provider, content string) (string, error) {
	if s.runner.providers[provider] == nil {
		return "", fmt.Errorf("%w: unknown provider %q", entity.ErrInvalid, provider)
	}
	if err := validateMessage(content); err != nil {
		return "", err
	}
	chat, err := newChat(provider, content)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return chat.ID, s.launch(chat)
}

func newChat(provider, content string) (entity.Chat, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return entity.Chat{}, err
	}
	now := time.Now().UTC()
	return entity.Chat{
		ID: hex.EncodeToString(id[:]), Provider: provider, Title: entity.ChatTitle(content),
		Created: now, Updated: now,
		Messages: []entity.Message{{Role: entity.User, Content: content, State: entity.Succeeded, Created: now}},
	}, nil
}

func (s *ChatService) RecordExchange(id, provider, content, reply string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var chat entity.Chat
	var err error
	if id == "" {
		chat, err = newChat(provider, content)
	} else {
		chat, err = s.repository.Get(id)
	}
	if err != nil {
		return "", err
	}
	if chat.Provider != provider {
		return "", entity.ErrInvalid
	}
	if chat.Pending() {
		return "", entity.ErrChatBusy
	}
	now := time.Now().UTC()
	if id != "" {
		chat.Messages = append(chat.Messages, entity.Message{Role: entity.User, Content: content, State: entity.Succeeded, Created: now})
	}
	chat.Messages = append(chat.Messages, entity.Message{Role: entity.Assistant, Content: reply, State: entity.Succeeded, Created: now})
	chat.Updated = now
	if err := s.repository.Save(chat); err != nil {
		return "", err
	}
	s.feed.changed(chatKey(chat.ID))
	return chat.ID, nil
}

func (s *ChatService) Send(id, content string) error {
	if err := validateMessage(content); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replies[id] != nil {
		return entity.ErrChatBusy
	}
	chat, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if s.runner.providers[chat.Provider] == nil {
		return fmt.Errorf("%w: provider %q is not configured", entity.ErrInvalid, chat.Provider)
	}
	now := time.Now().UTC()
	chat.Updated = now
	chat.Messages = append(chat.Messages, entity.Message{Role: entity.User, Content: content, State: entity.Succeeded, Created: now})
	return s.launch(chat)
}

// launch adds the pending reply, saves the chat and generates the reply in
// the background. The caller holds s.mu.
func (s *ChatService) launch(chat entity.Chat) error {
	if s.closed {
		return errors.New("chat service is shutting down")
	}
	if s.storageErr != nil {
		return s.storageErr
	}
	prompt, err := chat.Prompt()
	if err != nil {
		return err
	}
	chat.Messages = append(chat.Messages, entity.Message{Role: entity.Assistant, State: entity.Running, Created: chat.Updated})
	if err := s.repository.Save(chat); err != nil {
		return err
	}
	s.feed.changed(chatKey(chat.ID))
	ctx, cancel := context.WithCancel(context.Background())
	s.replies[chat.ID] = cancel
	s.wg.Add(1)
	go s.reply(ctx, chat, prompt)
	return nil
}

func (s *ChatService) reply(ctx context.Context, chat entity.Chat, prompt string) {
	defer s.wg.Done()
	key := chatKey(chat.ID)
	replyCtx, cancel := context.WithTimeout(ctx, chatReplyTimeout)
	s.feed.start(key, 0, "")
	var partial strings.Builder
	lastSave := time.Now()
	output, err := s.runner.StreamStep(replyCtx, chat.Provider, prompt, func(text string) {
		partial.WriteString(text)
		s.feed.append(key, 0, text)
		if time.Since(lastSave) >= partialSaveInterval {
			lastSave = time.Now()
			s.savePartial(&chat, partial.String())
		}
	})
	if err == nil {
		err = replyCtx.Err()
	}
	cancel()
	defer s.feed.stop(key, 0) // Runs after the final save below.

	s.mu.Lock()
	defer s.mu.Unlock()
	// Read the cancel state before releasing the context, which cancels it.
	canceled := ctx.Err() != nil
	s.replies[chat.ID]()
	delete(s.replies, chat.ID)
	switch {
	case canceled && s.closed:
		chat.FinishReply(entity.Interrupted, partial.String(), "application stopped")
	case canceled:
		chat.FinishReply(entity.Canceled, partial.String(), "canceled")
	case err != nil:
		detail := err.Error()
		var summarized interface{ Summary() string }
		if errors.As(err, &summarized) {
			detail = summarized.Summary()
		}
		chat.FinishReply(entity.Failed, partial.String(), detail)
	default:
		chat.FinishReply(entity.Succeeded, strings.TrimSpace(output), "")
	}
	chat.Updated = time.Now().UTC()
	if err := s.repository.Save(chat); err != nil {
		s.storageErr = fmt.Errorf("save chat: %w", err)
		return
	}
	s.feed.changed(key)
}

// savePartial stores the pending reply's text so far, so a crash keeps it.
// Watchers already have the text from the feed. Errors are left to the final
// save, which reports them.
func (s *ChatService) savePartial(chat *entity.Chat, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !chat.Pending() {
		return
	}
	chat.Messages[len(chat.Messages)-1].Content = text
	_ = s.repository.Save(*chat)
}

func (s *ChatService) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel := s.replies[id]
	if cancel == nil {
		return entity.ErrState
	}
	cancel()
	return nil
}

func (s *ChatService) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, cancel := range s.replies {
		cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.storageErr
}

func (s *ChatService) Get(id string) (entity.Chat, error) {
	chat, _, err := s.snapshot(id)
	return chat, err
}

func (s *ChatService) List() ([]entity.Chat, error) { return s.repository.List() }

func (s *ChatService) Watch(ctx context.Context, id string) (<-chan entity.Update[entity.Chat], error) {
	return watch(ctx, s.feed, chatKey(id), func() (entity.Chat, uint64, error) { return s.snapshot(id) })
}

// snapshot loads a chat with the live text of its pending reply laid over the
// last saved partial reply. See RunService.snapshot for the read order.
func (s *ChatService) snapshot(id string) (entity.Chat, uint64, error) {
	parts, seq := s.feed.current(chatKey(id))
	text, live := parts[0]
	chat, err := s.repository.Get(id)
	if err != nil {
		return entity.Chat{}, 0, err
	}
	if live && chat.Pending() {
		chat.Messages[len(chat.Messages)-1].Content = text
	}
	return chat, seq, nil
}

func chatKey(id string) string { return "chat:" + id }

func validateMessage(content string) error {
	if strings.TrimSpace(content) == "" || len(content) > entity.MaxPromptBytes {
		return fmt.Errorf("%w: message must be non-empty and at most 1 MiB", entity.ErrInvalid)
	}
	return nil
}
