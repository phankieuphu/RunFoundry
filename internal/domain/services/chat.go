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
			chat.FinishReply(entity.Interrupted, "", "application stopped")
			if err := repository.Save(chat); err != nil {
				return nil, err
			}
		}
	}
	return &ChatService{runner: runner, repository: repository, replies: make(map[string]context.CancelFunc)}, nil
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
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	chat := entity.Chat{
		ID: hex.EncodeToString(id[:]), Provider: provider, Title: entity.ChatTitle(content),
		Created: now, Updated: now,
		Messages: []entity.Message{{Role: entity.User, Content: content, State: entity.Succeeded, Created: now}},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return chat.ID, s.launch(chat)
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
	ctx, cancel := context.WithCancel(context.Background())
	s.replies[chat.ID] = cancel
	s.wg.Add(1)
	go s.reply(ctx, chat, prompt)
	return nil
}

func (s *ChatService) reply(ctx context.Context, chat entity.Chat, prompt string) {
	defer s.wg.Done()
	replyCtx, cancel := context.WithTimeout(ctx, chatReplyTimeout)
	output, err := s.runner.RunStep(replyCtx, chat.Provider, prompt)
	if err == nil {
		err = replyCtx.Err()
	}
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	// Read the cancel state before releasing the context, which cancels it.
	canceled := ctx.Err() != nil
	s.replies[chat.ID]()
	delete(s.replies, chat.ID)
	switch {
	case canceled && s.closed:
		chat.FinishReply(entity.Interrupted, "", "application stopped")
	case canceled:
		chat.FinishReply(entity.Canceled, "", "canceled")
	case err != nil:
		detail := err.Error()
		var summarized interface{ Summary() string }
		if errors.As(err, &summarized) {
			detail = summarized.Summary()
		}
		chat.FinishReply(entity.Failed, "", detail)
	default:
		chat.FinishReply(entity.Succeeded, strings.TrimSpace(output), "")
	}
	chat.Updated = time.Now().UTC()
	if err := s.repository.Save(chat); err != nil {
		s.storageErr = fmt.Errorf("save chat: %w", err)
	}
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

func (s *ChatService) Get(id string) (entity.Chat, error) { return s.repository.Get(id) }
func (s *ChatService) List() ([]entity.Chat, error)       { return s.repository.List() }

func validateMessage(content string) error {
	if strings.TrimSpace(content) == "" || len(content) > entity.MaxPromptBytes {
		return fmt.Errorf("%w: message must be non-empty and at most 1 MiB", entity.ErrInvalid)
	}
	return nil
}
