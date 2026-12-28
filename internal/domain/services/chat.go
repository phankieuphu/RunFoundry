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

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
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
	// titler writes chat titles after the first reply; nil keeps the first
	// message's start.
	titler TitleFunc
	// titles holds AI titles of chats with a reply in progress, so the
	// replying copy of the chat saves with its new title; links likewise
	// holds run links set while a reply is in progress.
	titles map[string]string
	links  map[string]string
	// titleCtx ends title requests when the service closes.
	titleCtx    context.Context
	stopTitling context.CancelFunc
}

// ChatOption configures a ChatService.
type ChatOption func(*ChatService)

// WithChatTitler names chats with short AI-written titles after their first
// reply.
func WithChatTitler(titler TitleFunc) ChatOption {
	return func(s *ChatService) { s.titler = titler }
}

// NewChatService marks replies left pending by a previous process as interrupted.
func NewChatService(runner *Runner, repository ports.ChatRepository, options ...ChatOption) (ports.ChatService, error) {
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
	service := &ChatService{runner: runner, feed: newFeed(), repository: repository,
		replies: make(map[string]context.CancelFunc), titles: make(map[string]string), links: make(map[string]string)}
	service.titleCtx, service.stopTitling = context.WithCancel(context.Background())
	for _, option := range options {
		option(service)
	}
	return service, nil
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
	return s.CreateWith(provider, content, nil)
}

// CreateWith implements ports.ChatService.
func (s *ChatService) CreateWith(provider, content string, store func(chat entity.Chat) error) (string, error) {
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
	return chat.ID, s.launchWith(chat, store)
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
	return s.launchWith(chat, nil)
}

// launchWith is launch where store, when set, saves the chat.
func (s *ChatService) launchWith(chat entity.Chat, store func(entity.Chat) error) error {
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
	save := s.repository.Save
	if store != nil {
		save = store
	}
	if err := save(s.withEdits(chat)); err != nil {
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
		if s.titler != nil && len(chat.Messages) == 2 {
			s.wg.Add(1)
			go s.nameChat(chat.ID, chat.Messages[0].Content, chat.Messages[1].Content)
		}
	}
	chat.Updated = time.Now().UTC()
	chat = s.withEdits(chat)
	delete(s.titles, chat.ID)
	delete(s.links, chat.ID)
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
	_ = s.repository.Save(s.withEdits(*chat))
}

// nameChat asks the titler for a title from the first exchange and stores
// it. A failure keeps the first message's start as the title.
func (s *ChatService) nameChat(id, question, answer string) {
	defer s.wg.Done()
	if len(answer) > 1000 {
		answer = answer[:1000]
	}
	title, err := s.titler(s.titleCtx, "User: "+question+"\n\nAssistant: "+answer)
	if err != nil {
		return
	}
	_ = s.SetTitle(id, title)
}

// SetTitle renames a chat. A chat with a reply in progress keeps the title
// when the reply is saved.
func (s *ChatService) SetTitle(id, title string) error {
	title = entity.ChatTitle(title)
	if title == "" {
		return fmt.Errorf("%w: title must not be empty", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("chat service is shutting down")
	}
	chat, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if s.replies[id] != nil {
		s.titles[id] = title
	}
	chat.Title = title
	if err := s.repository.Save(chat); err != nil {
		return err
	}
	s.feed.changed(chatKey(id))
	return nil
}

// withEdits gives chat the title and run link set while it replies. The
// caller holds s.mu.
func (s *ChatService) withEdits(chat entity.Chat) entity.Chat {
	if title, ok := s.titles[chat.ID]; ok {
		chat.Title = title
	}
	if runID, ok := s.links[chat.ID]; ok {
		chat.RunID = runID
	}
	return chat
}

// LinkRun implements ports.ChatService. A chat with a reply in progress
// keeps the link when the reply is saved.
func (s *ChatService) LinkRun(id, runID string) error {
	runID = strings.TrimSpace(runID)
	if len(runID) > 128 || strings.ContainsAny(runID, "/\\ \t\n") {
		return fmt.Errorf("%w: invalid run ID", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("chat service is shutting down")
	}
	chat, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if s.replies[id] != nil {
		s.links[id] = runID
	}
	chat.RunID = runID
	if err := s.repository.Save(s.withEdits(chat)); err != nil {
		return err
	}
	s.feed.changed(chatKey(id))
	return nil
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
	s.stopTitling()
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
