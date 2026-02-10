package models

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

type Conversation struct {
	ID        int64     `json:"id"`
	Type      string    `json:"type"`
	GroupName string    `json:"group_name,omitempty"`
	CreatedBy *int64    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	IsNew     bool      `json:"is_new,omitempty"`
}

type Message struct {
	ID             int64      `json:"id"`
	ConversationID int64      `json:"conversation_id"`
	UserID         int64      `json:"user_id"`
	Username       string     `json:"username,omitempty"`
	Content        string     `json:"content"`
	ReplyToID      *int64     `json:"reply_to_id,omitempty"`
	AttachmentURL  string     `json:"attachment_url,omitempty"`
	AttachmentType string     `json:"attachment_type,omitempty"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	IsEncrypted    bool       `json:"is_encrypted,omitempty"`
	IsDeleted      bool       `json:"is_deleted,omitempty"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
	DeletedBy      *int64     `json:"deleted_by,omitempty"`
	DeletedForAll  bool       `json:"deleted_for_all,omitempty"`
}

type EncryptedMessagePayload struct {
	ID               int64     `json:"id"`
	ConversationID   int64     `json:"conversation_id"`
	UserID           int64     `json:"user_id"`
	Username         string    `json:"username,omitempty"`
	EncryptedContent string    `json:"encrypted_content"`
	IV               string    `json:"iv"`
	EphemeralPubKey  string    `json:"ephemeral_pub_key"`
	ReplyToID        *int64    `json:"reply_to_id,omitempty"`
	AttachmentURL    string    `json:"attachment_url,omitempty"`
	AttachmentType   string    `json:"attachment_type,omitempty"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
}

type MessageReaction struct {
	ID             int64     `json:"id"`
	MessageID      int64     `json:"message_id"`
	UserID         int64     `json:"user_id"`
	Username       string    `json:"username,omitempty"`
	ConversationID int64     `json:"conversation_id"`
	Emoji          string    `json:"emoji"`
	CreatedAt      time.Time `json:"created_at"`
}

type MessageWithReactions struct {
	Message
	Reactions []MessageReaction `json:"reactions,omitempty"`
}

type CreateChatRequest struct {
	TargetUserID int64 `json:"target_user_id"`
}

type WSMessage struct {
	Type    string      `json:"type"`
	Payload interface{} `json:"payload"`
}

type Client struct {
	ID              string
	UserID          int64
	ConversationIDs map[int64]bool
	Send            chan []byte
	Conn            *websocket.Conn
}

type Claims struct {
	UserID   int64  `json:"userId"`
	UserType string `json:"userType,omitempty"`
	jwt.RegisteredClaims
}

type TypingIndicator struct {
	UserID         int64     `json:"user_id"`
	Username       string    `json:"username"`
	ConversationID int64     `json:"conversation_id"`
	IsTyping       bool      `json:"is_typing"`
	Timestamp      time.Time `json:"timestamp"`
}

type ReadReceipt struct {
	ID             int64     `json:"id"`
	MessageID      int64     `json:"message_id"`
	UserID         int64     `json:"user_id"`
	ConversationID int64     `json:"conversation_id"`
	ReadAt         time.Time `json:"read_at"`
}

type MessageWithReceipts struct {
	Message
	ReadBy    []ReadReceipt     `json:"read_by,omitempty"`
	ReadCount int               `json:"read_count"`
	Reactions []MessageReaction `json:"reactions,omitempty"`
}

type MessageHistoryResponse struct {
	Messages   []MessageWithReceipts `json:"messages"`
	HasMore    bool                  `json:"has_more"`
	OldestID   int64                 `json:"oldest_id,omitempty"`
	NewestID   int64                 `json:"newest_id,omitempty"`
	TotalCount int                   `json:"total_count"`
}

type UserPublicKey struct {
	UserID    int64  `json:"user_id"`
	PublicKey string `json:"public_key"`
}

type DeleteMessagePayload struct {
	MessageID      int64 `json:"message_id"`
	ConversationID int64 `json:"conversation_id"`
	ForEveryone    bool  `json:"for_everyone"`
}

type DeleteConversationPayload struct {
	ConversationID int64 `json:"conversation_id"`
}

type AddReactionPayload struct {
	MessageID      int64  `json:"message_id"`
	ConversationID int64  `json:"conversation_id"`
	Emoji          string `json:"emoji"`
}

type RemoveReactionPayload struct {
	MessageID      int64  `json:"message_id"`
	ConversationID int64  `json:"conversation_id"`
	Emoji          string `json:"emoji"`
}
