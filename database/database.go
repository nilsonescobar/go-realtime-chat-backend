package database

import (
	"database/sql"
	"fmt"
	"realtime-chat/models"
	"time"

	_ "github.com/lib/pq"
)

type Database struct {
	db *sql.DB
}

func NewDatabase(connectionString string) (*Database, error) {
	db, err := sql.Open("postgres", connectionString)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return &Database{db: db}, nil
}

func (d *Database) InitTables() error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS read_receipts (
			id BIGSERIAL PRIMARY KEY,
			message_id BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
			read_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			UNIQUE(message_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_read_receipts_message ON read_receipts(message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_read_receipts_user_conv ON read_receipts(user_id, conversation_id)`,
		`CREATE TABLE IF NOT EXISTS user_public_keys (
			id BIGSERIAL PRIMARY KEY,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			public_key TEXT NOT NULL,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			UNIQUE(user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS message_reactions (
			id BIGSERIAL PRIMARY KEY,
			message_id BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
			emoji VARCHAR(10) NOT NULL,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			UNIQUE(message_id, user_id, emoji)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reactions_message ON message_reactions(message_id)`,
		`CREATE TABLE IF NOT EXISTS deleted_conversations (
			id BIGSERIAL PRIMARY KEY,
			conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			deleted_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			UNIQUE(conversation_id, user_id)
		)`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS is_encrypted BOOLEAN DEFAULT FALSE`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS encrypted_content TEXT`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS init_vector TEXT`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS ephemeral_public_key TEXT`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS is_deleted BOOLEAN DEFAULT FALSE`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMP WITH TIME ZONE`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS deleted_by BIGINT REFERENCES users(id)`,
		`ALTER TABLE messages ADD COLUMN IF NOT EXISTS deleted_for_all BOOLEAN DEFAULT FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conv_created ON messages(conversation_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conv_id ON messages(conversation_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_deleted ON messages(is_deleted, deleted_for_all)`,
	}

	for _, query := range queries {
		if _, err := d.db.Exec(query); err != nil {
			return err
		}
	}
	return nil
}

func (d *Database) GetOrCreatePrivateConversation(user1ID, user2ID int64) (*models.Conversation, error) {
	var conversationID int64

	err := d.db.QueryRow(`
		SELECT c.id 
		FROM conversations c
		JOIN conversation_participants p1 ON c.id = p1.conversation_id
		JOIN conversation_participants p2 ON c.id = p2.conversation_id
		WHERE c.type = 'PRIVATE' 
		AND p1.user_id = $1 
		AND p2.user_id = $2
		LIMIT 1`, user1ID, user2ID).Scan(&conversationID)

	if err == nil {
		return &models.Conversation{ID: conversationID, Type: "PRIVATE", IsNew: false}, nil
	}

	tx, err := d.db.Begin()
	if err != nil {
		return nil, err
	}

	err = tx.QueryRow(`INSERT INTO conversations (type) VALUES ('PRIVATE') RETURNING id`).Scan(&conversationID)
	if err != nil {
		tx.Rollback()
		return nil, err
	}

	if user1ID == user2ID {
		_, err = tx.Exec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2)`, conversationID, user1ID)
	} else {
		_, err = tx.Exec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2), ($1, $3)`, conversationID, user1ID, user2ID)
	}

	if err != nil {
		tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.Conversation{ID: conversationID, Type: "PRIVATE", IsNew: true}, nil
}

func (d *Database) GetUserConversations(userID int64) ([]map[string]interface{}, error) {
	results := make([]map[string]interface{}, 0)

	query := `
		SELECT DISTINCT ON (c.id) 
			c.id, 
			c.type, 
			COALESCE(p.first_name || ' ' || p.last_name, u.username, u.email, 'Usuario Desconocido') as name,
			COALESCE(p.profile_picture, '') as profile_picture, 
			COALESCE(m.content, '') as content, 
			m.created_at,
			(
				SELECT COUNT(*) 
				FROM messages msg
				WHERE msg.conversation_id = c.id 
				AND msg.user_id != $1
				AND NOT EXISTS (
					SELECT 1 FROM read_receipts rr 
					WHERE rr.message_id = msg.id AND rr.user_id = $1
				)
			) as unread_count
		FROM conversations c
		JOIN conversation_participants cp ON c.id = cp.conversation_id
		LEFT JOIN conversation_participants cp2 ON c.id = cp2.conversation_id AND cp2.user_id != $1
		LEFT JOIN users u ON cp2.user_id = u.id
		LEFT JOIN profiles p ON u.id = p.user_id
		LEFT JOIN messages m ON m.conversation_id = c.id 
		WHERE cp.user_id = $1
		AND NOT EXISTS (
			SELECT 1 FROM deleted_conversations dc 
			WHERE dc.conversation_id = c.id AND dc.user_id = $1
		)
		ORDER BY c.id, m.created_at DESC NULLS LAST
	`

	rows, err := d.db.Query(query, userID)
	if err != nil {
		return results, err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var cType, name, pic, content string
		var createdAt sql.NullTime
		var unreadCount int

		if err := rows.Scan(&id, &cType, &name, &pic, &content, &createdAt, &unreadCount); err != nil {
			continue
		}

		chat := map[string]interface{}{
			"id":           id,
			"type":         cType,
			"name":         name,
			"avatar":       pic,
			"last_message": content,
			"timestamp":    nil,
			"unread_count": unreadCount,
		}

		if createdAt.Valid {
			chat["timestamp"] = createdAt.Time
		}

		results = append(results, chat)
	}
	return results, nil
}

func (d *Database) GetUser(userID int64) (*models.User, error) {
	var user models.User
	query := `
		SELECT u.id, u.email, COALESCE(p.first_name || ' ' || COALESCE(p.last_name, ''), u.email) as username
		FROM users u
		LEFT JOIN profiles p ON u.id = p.user_id
		WHERE u.id = $1
	`
	err := d.db.QueryRow(query, userID).Scan(&user.ID, &user.Email, &user.Username)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (d *Database) SaveMessage(msg *models.Message) error {
	err := d.db.QueryRow(`
		INSERT INTO messages (conversation_id, user_id, content, reply_to_id, attachment_url, attachment_type, status, is_encrypted) 
		VALUES ($1, $2, $3, $4, $5, $6, 'SENT', $7) 
		RETURNING id, created_at`,
		msg.ConversationID, msg.UserID, msg.Content, msg.ReplyToID, msg.AttachmentURL, msg.AttachmentType, msg.IsEncrypted).Scan(&msg.ID, &msg.CreatedAt)
	return err
}

func (d *Database) SaveEncryptedMessage(msg *models.EncryptedMessagePayload) error {
	err := d.db.QueryRow(`
		INSERT INTO messages (conversation_id, user_id, content, encrypted_content, init_vector, ephemeral_public_key, reply_to_id, attachment_url, attachment_type, status, is_encrypted) 
		VALUES ($1, $2, '', $3, $4, $5, $6, $7, $8, 'SENT', true) 
		RETURNING id, created_at`,
		msg.ConversationID, msg.UserID, msg.EncryptedContent, msg.IV, msg.EphemeralPubKey, msg.ReplyToID, msg.AttachmentURL, msg.AttachmentType).Scan(&msg.ID, &msg.CreatedAt)
	return err
}

func (d *Database) DeleteMessage(messageID, userID int64, forEveryone bool) error {
	now := time.Now()

	if forEveryone {
		var ownerID int64
		err := d.db.QueryRow(`SELECT user_id FROM messages WHERE id = $1`, messageID).Scan(&ownerID)
		if err != nil {
			return err
		}

		if ownerID != userID {
			return fmt.Errorf("only message owner can delete for everyone")
		}

		_, err = d.db.Exec(`
			UPDATE messages 
			SET is_deleted = true, deleted_at = $1, deleted_by = $2, deleted_for_all = true, content = '[Mensaje eliminado]'
			WHERE id = $3`,
			now, userID, messageID)
		return err
	}

	_, err := d.db.Exec(`
		UPDATE messages 
		SET is_deleted = true, deleted_at = $1, deleted_by = $2
		WHERE id = $3`,
		now, userID, messageID)
	return err
}

func (d *Database) DeleteConversation(conversationID, userID int64) error {
	_, err := d.db.Exec(`
		INSERT INTO deleted_conversations (conversation_id, user_id, deleted_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (conversation_id, user_id) DO UPDATE SET deleted_at = NOW()`,
		conversationID, userID)
	return err
}

func (d *Database) AddReaction(messageID, userID, conversationID int64, emoji string) (*models.MessageReaction, error) {
	var reaction models.MessageReaction

	err := d.db.QueryRow(`
		INSERT INTO message_reactions (message_id, user_id, conversation_id, emoji)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (message_id, user_id, emoji) DO NOTHING
		RETURNING id, message_id, user_id, conversation_id, emoji, created_at`,
		messageID, userID, conversationID, emoji).Scan(
		&reaction.ID, &reaction.MessageID, &reaction.UserID,
		&reaction.ConversationID, &reaction.Emoji, &reaction.CreatedAt)

	if err != nil {
		return nil, err
	}

	user, _ := d.GetUser(userID)
	if user != nil {
		reaction.Username = user.Username
	}

	return &reaction, nil
}

func (d *Database) RemoveReaction(messageID, userID int64, emoji string) error {
	_, err := d.db.Exec(`
		DELETE FROM message_reactions 
		WHERE message_id = $1 AND user_id = $2 AND emoji = $3`,
		messageID, userID, emoji)
	return err
}

func (d *Database) GetMessageReactions(messageID int64) ([]models.MessageReaction, error) {
	query := `
		SELECT r.id, r.message_id, r.user_id, r.conversation_id, r.emoji, r.created_at,
			COALESCE(p.first_name || ' ' || COALESCE(p.last_name, ''), u.email) as username
		FROM message_reactions r
		JOIN users u ON r.user_id = u.id
		LEFT JOIN profiles p ON u.id = p.user_id
		WHERE r.message_id = $1
		ORDER BY r.created_at ASC
	`

	rows, err := d.db.Query(query, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	reactions := make([]models.MessageReaction, 0)
	for rows.Next() {
		var r models.MessageReaction
		err := rows.Scan(&r.ID, &r.MessageID, &r.UserID, &r.ConversationID, &r.Emoji, &r.CreatedAt, &r.Username)
		if err != nil {
			continue
		}
		reactions = append(reactions, r)
	}

	return reactions, nil
}

func (d *Database) IsUserInConversation(userID int64, conversationID int64) (bool, error) {
	var exists bool
	err := d.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM conversation_participants WHERE user_id=$1 AND conversation_id=$2)`, userID, conversationID).Scan(&exists)
	return exists, err
}

func (d *Database) GetUserConversationIDs(userID int64) ([]int64, error) {
	rows, err := d.db.Query(`SELECT conversation_id FROM conversation_participants WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (d *Database) GetMessageHistory(conversationID, userID int64, limit int, beforeID, afterID *int64) (*models.MessageHistoryResponse, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	query := `
		SELECT 
			m.id, m.conversation_id, m.user_id, m.content, 
			m.reply_to_id, m.attachment_url, m.attachment_type, 
			m.status, m.created_at, m.is_encrypted, m.is_deleted, m.deleted_for_all,
			COALESCE(m.encrypted_content, '') as encrypted_content,
			COALESCE(m.init_vector, '') as init_vector,
			COALESCE(m.ephemeral_public_key, '') as ephemeral_public_key,
			COALESCE(p.first_name || ' ' || COALESCE(p.last_name, ''), u.email) as username
		FROM messages m
		JOIN users u ON m.user_id = u.id
		LEFT JOIN profiles p ON u.id = p.user_id
		WHERE m.conversation_id = $1
		AND (
			m.deleted_for_all = false 
			OR (m.is_deleted = true AND m.deleted_by = $2)
		)
	`

	args := []interface{}{conversationID, userID}
	argCount := 2

	if beforeID != nil {
		argCount++
		query += fmt.Sprintf(" AND m.id < $%d", argCount)
		args = append(args, *beforeID)
	}

	if afterID != nil {
		argCount++
		query += fmt.Sprintf(" AND m.id > $%d", argCount)
		args = append(args, *afterID)
	}

	query += " ORDER BY m.created_at DESC"
	argCount++
	query += fmt.Sprintf(" LIMIT $%d", argCount)
	args = append(args, limit+1)

	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	messages := make([]models.MessageWithReceipts, 0)
	for rows.Next() {
		var msg models.MessageWithReceipts
		var username string
		var encContent, iv, ephKey string

		err := rows.Scan(
			&msg.ID, &msg.ConversationID, &msg.UserID, &msg.Content,
			&msg.ReplyToID, &msg.AttachmentURL, &msg.AttachmentType,
			&msg.Status, &msg.CreatedAt, &msg.IsEncrypted, &msg.IsDeleted, &msg.DeletedForAll,
			&encContent, &iv, &ephKey, &username,
		)
		if err != nil {
			continue
		}
		msg.Username = username
		messages = append(messages, msg)
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}

	if len(messages) > 0 {
		messageIDs := make([]int64, len(messages))
		for i, msg := range messages {
			messageIDs[i] = msg.ID
		}
		receipts, _ := d.GetReadReceiptsForMessages(messageIDs)
		reactions, _ := d.GetReactionsForMessages(messageIDs)

		receiptsMap := make(map[int64][]models.ReadReceipt)
		for _, receipt := range receipts {
			receiptsMap[receipt.MessageID] = append(receiptsMap[receipt.MessageID], receipt)
		}

		reactionsMap := make(map[int64][]models.MessageReaction)
		for _, reaction := range reactions {
			reactionsMap[reaction.MessageID] = append(reactionsMap[reaction.MessageID], reaction)
		}

		for i := range messages {
			messages[i].ReadBy = receiptsMap[messages[i].ID]
			messages[i].ReadCount = len(messages[i].ReadBy)
			messages[i].Reactions = reactionsMap[messages[i].ID]
		}
	}

	response := &models.MessageHistoryResponse{
		Messages: messages,
		HasMore:  hasMore,
	}

	if len(messages) > 0 {
		response.OldestID = messages[len(messages)-1].ID
		response.NewestID = messages[0].ID
	}

	var totalCount int
	d.db.QueryRow("SELECT COUNT(*) FROM messages WHERE conversation_id = $1", conversationID).Scan(&totalCount)
	response.TotalCount = totalCount

	return response, nil
}

func (d *Database) GetReactionsForMessages(messageIDs []int64) ([]models.MessageReaction, error) {
	if len(messageIDs) == 0 {
		return []models.MessageReaction{}, nil
	}

	query := `
		SELECT r.id, r.message_id, r.user_id, r.conversation_id, r.emoji, r.created_at,
			COALESCE(p.first_name || ' ' || COALESCE(p.last_name, ''), u.email) as username
		FROM message_reactions r
		JOIN users u ON r.user_id = u.id
		LEFT JOIN profiles p ON u.id = p.user_id
		WHERE r.message_id = ANY($1)
		ORDER BY r.created_at ASC
	`

	rows, err := d.db.Query(query, messageIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	reactions := make([]models.MessageReaction, 0)
	for rows.Next() {
		var r models.MessageReaction
		err := rows.Scan(&r.ID, &r.MessageID, &r.UserID, &r.ConversationID, &r.Emoji, &r.CreatedAt, &r.Username)
		if err != nil {
			continue
		}
		reactions = append(reactions, r)
	}

	return reactions, nil
}

func (d *Database) MarkMessagesAsRead(userID int64, conversationID int64, messageIDs []int64) ([]models.ReadReceipt, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}

	receipts := make([]models.ReadReceipt, 0)
	now := time.Now()

	tx, err := d.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO read_receipts (message_id, user_id, conversation_id, read_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (message_id, user_id) DO UPDATE SET read_at = EXCLUDED.read_at
		RETURNING id, message_id, user_id, conversation_id, read_at
	`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	for _, msgID := range messageIDs {
		var receipt models.ReadReceipt
		err := stmt.QueryRow(msgID, userID, conversationID, now).Scan(
			&receipt.ID, &receipt.MessageID, &receipt.UserID, &receipt.ConversationID, &receipt.ReadAt,
		)
		if err != nil {
			continue
		}
		receipts = append(receipts, receipt)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return receipts, nil
}

func (d *Database) GetReadReceiptsForMessages(messageIDs []int64) ([]models.ReadReceipt, error) {
	if len(messageIDs) == 0 {
		return []models.ReadReceipt{}, nil
	}

	query := `
		SELECT id, message_id, user_id, conversation_id, read_at
		FROM read_receipts
		WHERE message_id = ANY($1)
		ORDER BY read_at ASC
	`

	rows, err := d.db.Query(query, messageIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	receipts := make([]models.ReadReceipt, 0)
	for rows.Next() {
		var receipt models.ReadReceipt
		err := rows.Scan(&receipt.ID, &receipt.MessageID, &receipt.UserID, &receipt.ConversationID, &receipt.ReadAt)
		if err != nil {
			continue
		}
		receipts = append(receipts, receipt)
	}

	return receipts, nil
}

func (d *Database) SaveUserPublicKey(userID int64, publicKey string) error {
	_, err := d.db.Exec(`
		INSERT INTO user_public_keys (user_id, public_key, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET public_key = $2, updated_at = NOW()
	`, userID, publicKey)
	return err
}

func (d *Database) GetUserPublicKey(userID int64) (string, error) {
	var publicKey string
	err := d.db.QueryRow(`SELECT public_key FROM user_public_keys WHERE user_id = $1`, userID).Scan(&publicKey)
	return publicKey, err
}

func (d *Database) Close() error {
	return d.db.Close()
}
