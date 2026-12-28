package repository

import (
	"database/sql"
	"encoding/json"
	"errors"

	"runfoundry/internal/adapters/database/models"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type ChatRepository struct {
	db *sql.DB
}

func NewChatRepository(db *sql.DB) ports.ChatRepository {
	return &ChatRepository{db: db}
}

// Save implements ports.ChatRepository.
func (r *ChatRepository) Save(chat entity.Chat) error {
	data, err := chatData(chat)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(`INSERT INTO chats (id, provider, title, created, updated, data) VALUES ($1, $2, $3, $4, $5, $6)
        ON CONFLICT(id) DO UPDATE SET title=excluded.title, updated=excluded.updated, data=excluded.data`,
		chat.ID, chat.Provider, chat.Title, chat.Created, chat.Updated, data)
	return err
}

// chatData is the stored form of a chat's messages and link.
func chatData(chat entity.Chat) ([]byte, error) {
	messages := make([]models.Message, len(chat.Messages))
	for i, message := range chat.Messages {
		messages[i] = models.Message{
			Role: string(message.Role), Content: message.Content, State: string(message.State),
			Error: message.Error, Created: message.Created,
		}
	}
	return json.Marshal(models.Chat{Messages: messages, RunID: chat.RunID})
}

// Get implements ports.ChatRepository.
func (r *ChatRepository) Get(id string) (entity.Chat, error) {
	var chat entity.Chat
	var data []byte
	err := r.db.QueryRow("SELECT id, provider, title, created, updated, data FROM chats WHERE id = $1", id).
		Scan(&chat.ID, &chat.Provider, &chat.Title, &chat.Created, &chat.Updated, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Chat{}, entity.ErrChatNotFound
	}
	if err != nil {
		return entity.Chat{}, err
	}
	var model models.Chat
	if err := json.Unmarshal(data, &model); err != nil {
		return entity.Chat{}, err
	}
	chat.RunID = model.RunID
	for _, message := range model.Messages {
		chat.Messages = append(chat.Messages, entity.Message{
			Role: entity.Role(message.Role), Content: message.Content, State: entity.State(message.State),
			Error: message.Error, Created: message.Created,
		})
	}
	return chat, nil
}

// List implements ports.ChatRepository.
func (r *ChatRepository) List() ([]entity.Chat, error) {
	rows, err := r.db.Query("SELECT id, provider, title, created, updated FROM chats ORDER BY updated DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chats []entity.Chat
	for rows.Next() {
		var chat entity.Chat
		if err := rows.Scan(&chat.ID, &chat.Provider, &chat.Title, &chat.Created, &chat.Updated); err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}
