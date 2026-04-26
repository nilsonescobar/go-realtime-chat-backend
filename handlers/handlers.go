package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"realtime-chat/config"
	"realtime-chat/database"
	"realtime-chat/hub"
	"realtime-chat/models"
	"realtime-chat/utils"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type Handler struct {
	hub *hub.Hub
	db  *database.Database
	cfg *config.Config
}

type key int

const userIDKey key = 0

func NewHandler(h *hub.Hub, db *database.Database, cfg *config.Config) *Handler {
	return &Handler{hub: h, db: db, cfg: cfg}
}

func (h *Handler) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenStr := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := utils.ValidateJWT(tokenStr, h.cfg.JWTSecret)
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, claims.UserID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *Handler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(userIDKey).(int64)
	var req models.CreateChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	conv, err := h.db.GetOrCreatePrivateConversation(userID, req.TargetUserID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(conv)
}

func (h *Handler) GetConversations(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(userIDKey).(int64)

	chats, err := h.db.GetUserConversations(userID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(chats)
}

func (h *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(userIDKey).(int64)

	var req models.DeleteConversationPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	allowed, _ := h.db.IsUserInConversation(userID, req.ConversationID)
	if !allowed {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	if err := h.db.DeleteConversation(req.ConversationID, userID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "deleted"})
}

func (h *Handler) PublishPublicKey(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(userIDKey).(int64)

	var req models.UserPublicKey
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	if err := h.db.SaveUserPublicKey(userID, req.PublicKey); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

func (h *Handler) GetPublicKey(w http.ResponseWriter, r *http.Request) {
	targetUserIDStr := r.URL.Query().Get("user_id")
	targetUserID, err := strconv.ParseInt(targetUserIDStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid user_id", http.StatusBadRequest)
		return
	}

	publicKey, err := h.db.GetUserPublicKey(targetUserID)
	if err != nil {
		http.Error(w, "Public key not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models.UserPublicKey{
		UserID:    targetUserID,
		PublicKey: publicKey,
	})
}

func (h *Handler) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	tokenString := r.URL.Query().Get("token")
	if tokenString == "" {
		http.Error(w, "Token required", http.StatusUnauthorized)
		return
	}
	claims, err := utils.ValidateJWT(tokenString, h.cfg.JWTSecret)
	if err != nil {
		http.Error(w, "Invalid Token", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := &models.Client{
		ID:              uuid.New().String(),
		UserID:          claims.UserID,
		ConversationIDs: make(map[int64]bool),
		Send:            make(chan []byte, 256),
		Conn:            conn,
	}

	h.hub.Register <- client

	conversationIDs, err := h.db.GetUserConversationIDs(claims.UserID)
	if err == nil {
		for _, roomID := range conversationIDs {
			h.hub.JoinConversation(client.ID, roomID)
		}
	}

	go h.writePump(client)
	go h.readPump(client)
}

func (h *Handler) readPump(client *models.Client) {
	defer func() {
		h.hub.Unregister <- client
		client.Conn.Close()
	}()

	client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	client.Conn.SetPongHandler(func(string) error {
		client.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, message, err := client.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WebSocket error: %v", err)
			}
			break
		}

		var wsMsg models.WSMessage
		if err := json.Unmarshal(message, &wsMsg); err != nil {
			h.sendError(client, "Invalid message format")
			continue
		}

		h.handleMessage(client, &wsMsg)
	}
}

func (h *Handler) writePump(client *models.Client) {
	ticker := time.NewTicker(50 * time.Second)
	defer func() {
		ticker.Stop()
		client.Conn.Close()
	}()

	for {
		select {
		case message, ok := <-client.Send:
			client.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				client.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			if err := client.Conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}

		case <-ticker.C:
			client.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := client.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (h *Handler) handleMessage(client *models.Client, wsMsg *models.WSMessage) {
	switch wsMsg.Type {
	case "join_conversation":
		h.handleJoinConversation(client, wsMsg)
	case "message":
		h.handleChatMessage(client, wsMsg)
	case "encrypted_message":
		h.handleEncryptedMessage(client, wsMsg)
	case "typing":
		h.handleTypingIndicator(client, wsMsg)
	case "read_receipt":
		h.handleReadReceipt(client, wsMsg)
	case "load_history":
		h.handleMessageHistory(client, wsMsg)
	case "delete_message":
		h.handleDeleteMessage(client, wsMsg)
	case "add_reaction":
		h.handleAddReaction(client, wsMsg)
	case "remove_reaction":
		h.handleRemoveReaction(client, wsMsg)
	default:
		h.sendError(client, "Unknown message type: "+wsMsg.Type)
	}
}

func (h *Handler) handleJoinConversation(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid join payload")
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		h.sendError(client, "Invalid conversation_id")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied to conversation")
		return
	}

	h.hub.JoinConversation(client.ID, convID)

	response := models.WSMessage{
		Type: "joined",
		Payload: map[string]interface{}{
			"conversation_id": convID,
			"user_id":         client.UserID,
			"timestamp":       time.Now(),
		},
	}
	data, _ := json.Marshal(response)
	client.Send <- data

	log.Printf("User %d joined conversation %d", client.UserID, convID)
}

func (h *Handler) handleChatMessage(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid message payload")
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		h.sendError(client, "Invalid conversation_id")
		return
	}

	content, _ := payload["content"].(string)
	if content == "" {
		h.sendError(client, "Message content is empty")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	msg := &models.Message{
		ConversationID: convID,
		UserID:         client.UserID,
		Content:        content,
		Status:         "SENT",
		IsEncrypted:    false,
	}

	if val, ok := payload["reply_to_id"]; ok {
		if id := h.extractInt64(val); id != nil {
			msg.ReplyToID = id
		}
	}

	if val, ok := payload["attachment_url"].(string); ok {
		msg.AttachmentURL = val
	}
	if val, ok := payload["attachment_type"].(string); ok {
		msg.AttachmentType = val
	}

	if err := h.db.SaveMessage(msg); err != nil {
		h.sendError(client, "Failed to save message")
		log.Printf("Error saving message: %v", err)
		return
	}

	user, err := h.db.GetUser(client.UserID)
	if err != nil {
		msg.Username = "Usuario"
	} else {
		msg.Username = user.Username
	}

	data, _ := json.Marshal(models.WSMessage{Type: "message", Payload: msg})
	h.hub.BroadcastMessage(convID, data)

	log.Printf("Message %d sent in conversation %d", msg.ID, convID)
}

func (h *Handler) handleEncryptedMessage(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid encrypted message payload")
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		h.sendError(client, "Invalid conversation_id")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	encryptedContent, _ := payload["encrypted_content"].(string)
	iv, _ := payload["iv"].(string)
	ephemeralPubKey, _ := payload["ephemeral_pub_key"].(string)

	if encryptedContent == "" || iv == "" || ephemeralPubKey == "" {
		h.sendError(client, "Missing encryption fields")
		return
	}

	msg := &models.EncryptedMessagePayload{
		ConversationID:   convID,
		UserID:           client.UserID,
		EncryptedContent: encryptedContent,
		IV:               iv,
		EphemeralPubKey:  ephemeralPubKey,
		Status:           "SENT",
	}

	if val, ok := payload["reply_to_id"]; ok {
		if id := h.extractInt64(val); id != nil {
			msg.ReplyToID = id
		}
	}

	if val, ok := payload["attachment_url"].(string); ok {
		msg.AttachmentURL = val
	}
	if val, ok := payload["attachment_type"].(string); ok {
		msg.AttachmentType = val
	}

	if err := h.db.SaveEncryptedMessage(msg); err != nil {
		h.sendError(client, "Failed to save encrypted message")
		log.Printf("Error saving encrypted message: %v", err)
		return
	}

	user, err := h.db.GetUser(client.UserID)
	if err != nil {
		msg.Username = "Usuario"
	} else {
		msg.Username = user.Username
	}

	data, _ := json.Marshal(models.WSMessage{Type: "encrypted_message", Payload: msg})
	h.hub.BroadcastMessage(convID, data)

	log.Printf("Encrypted message %d sent in conversation %d", msg.ID, convID)
}

func (h *Handler) handleTypingIndicator(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		return
	}

	isTyping, _ := payload["is_typing"].(bool)

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		return
	}

	user, err := h.db.GetUser(client.UserID)
	username := "Usuario"
	if err == nil {
		username = user.Username
	}

	typingIndicator := models.TypingIndicator{
		UserID:         client.UserID,
		Username:       username,
		ConversationID: convID,
		IsTyping:       isTyping,
		Timestamp:      time.Now(),
	}

	key := fmt.Sprintf("typing:%d:%d", convID, client.UserID)
	ctx := context.Background()

	if isTyping {
		data, _ := json.Marshal(typingIndicator)
		h.hub.GetRedis().Set(ctx, key, data, 5*time.Second)
	} else {
		h.hub.GetRedis().Del(ctx, key)
	}

	response := models.WSMessage{
		Type:    "typing",
		Payload: typingIndicator,
	}
	data, _ := json.Marshal(response)
	h.hub.BroadcastToOthers(convID, client.ID, data)
}

func (h *Handler) handleReadReceipt(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		return
	}

	messageIDsRaw, ok := payload["message_ids"].([]interface{})
	if !ok {
		return
	}

	messageIDs := make([]int64, 0)
	for _, idRaw := range messageIDsRaw {
		if id := h.extractInt64(idRaw); id != nil {
			messageIDs = append(messageIDs, *id)
		}
	}

	if len(messageIDs) == 0 {
		return
	}

	receipts, err := h.db.MarkMessagesAsRead(client.UserID, convID, messageIDs)
	if err != nil {
		log.Printf("Error marking messages as read: %v", err)
		return
	}

	for _, receipt := range receipts {
		response := models.WSMessage{
			Type:    "read_receipt",
			Payload: receipt,
		}
		data, _ := json.Marshal(response)
		h.hub.BroadcastMessage(convID, data)
	}

	log.Printf("User %d marked %d messages as read", client.UserID, len(receipts))
}

func (h *Handler) handleMessageHistory(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid history payload")
		return
	}

	convID := h.extractConversationID(payload)
	if convID == 0 {
		h.sendError(client, "Invalid conversation_id")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	limit := 50
	if val, ok := payload["limit"].(float64); ok {
		limit = int(val)
	}

	var beforeID, afterID *int64
	if val, ok := payload["before_id"]; ok {
		beforeID = h.extractInt64(val)
	}
	if val, ok := payload["after_id"]; ok {
		afterID = h.extractInt64(val)
	}

	history, err := h.db.GetMessageHistory(convID, client.UserID, limit, beforeID, afterID)
	if err != nil {
		h.sendError(client, "Failed to load messages")
		log.Printf("Error loading message history: %v", err)
		return
	}

	response := models.WSMessage{
		Type:    "message_history",
		Payload: history,
	}
	data, _ := json.Marshal(response)

	select {
	case client.Send <- data:
		log.Printf("Loaded %d messages for conversation %d", len(history.Messages), convID)
	default:
		log.Printf("Failed to send message history to client %s", client.ID)
	}
}

func (h *Handler) handleDeleteMessage(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid delete payload")
		return
	}

	var msgID int64
	if val, ok := payload["message_id"].(float64); ok {
		msgID = int64(val)
	}

	convID := h.extractConversationID(payload)
	forEveryone, _ := payload["for_everyone"].(bool)

	if msgID == 0 || convID == 0 {
		h.sendError(client, "Invalid message_id or conversation_id")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	if err := h.db.DeleteMessage(msgID, client.UserID, forEveryone); err != nil {
		h.sendError(client, err.Error())
		log.Printf("Error deleting message: %v", err)
		return
	}

	response := models.WSMessage{
		Type: "message_deleted",
		Payload: map[string]interface{}{
			"message_id":      msgID,
			"conversation_id": convID,
			"deleted_by":      client.UserID,
			"for_everyone":    forEveryone,
		},
	}
	data, _ := json.Marshal(response)
	h.hub.BroadcastMessage(convID, data)

	log.Printf("Message %d deleted by user %d (for_everyone: %v)", msgID, client.UserID, forEveryone)
}

func (h *Handler) handleAddReaction(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid reaction payload")
		return
	}

	var msgID int64
	if val, ok := payload["message_id"].(float64); ok {
		msgID = int64(val)
	}

	convID := h.extractConversationID(payload)
	emoji, _ := payload["emoji"].(string)

	if msgID == 0 || convID == 0 || emoji == "" {
		h.sendError(client, "Invalid reaction data")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	reaction, err := h.db.AddReaction(msgID, client.UserID, convID, emoji)
	if err != nil {
		log.Printf("Error adding reaction: %v", err)
		return
	}

	response := models.WSMessage{
		Type:    "reaction_added",
		Payload: reaction,
	}
	data, _ := json.Marshal(response)
	h.hub.BroadcastMessage(convID, data)

	log.Printf("Reaction %s added to message %d by user %d", emoji, msgID, client.UserID)
}

func (h *Handler) handleRemoveReaction(client *models.Client, wsMsg *models.WSMessage) {
	payload, ok := wsMsg.Payload.(map[string]interface{})
	if !ok {
		h.sendError(client, "Invalid reaction payload")
		return
	}

	var msgID int64
	if val, ok := payload["message_id"].(float64); ok {
		msgID = int64(val)
	}

	convID := h.extractConversationID(payload)
	emoji, _ := payload["emoji"].(string)

	if msgID == 0 || convID == 0 || emoji == "" {
		h.sendError(client, "Invalid reaction data")
		return
	}

	allowed, _ := h.db.IsUserInConversation(client.UserID, convID)
	if !allowed {
		h.sendError(client, "Access denied")
		return
	}

	if err := h.db.RemoveReaction(msgID, client.UserID, emoji); err != nil {
		log.Printf("Error removing reaction: %v", err)
		return
	}

	response := models.WSMessage{
		Type: "reaction_removed",
		Payload: map[string]interface{}{
			"message_id":      msgID,
			"conversation_id": convID,
			"user_id":         client.UserID,
			"emoji":           emoji,
		},
	}
	data, _ := json.Marshal(response)
	h.hub.BroadcastMessage(convID, data)

	log.Printf("Reaction %s removed from message %d by user %d", emoji, msgID, client.UserID)
}

func (h *Handler) sendError(client *models.Client, message string) {
	errorMsg := models.WSMessage{
		Type: "error",
		Payload: map[string]string{
			"message":   message,
			"timestamp": time.Now().Format(time.RFC3339),
		},
	}
	data, _ := json.Marshal(errorMsg)

	select {
	case client.Send <- data:
	default:
		log.Printf("Failed to send error to client %s: %s", client.ID, message)
	}
}

func (h *Handler) extractConversationID(payload map[string]interface{}) int64 {
	if val, ok := payload["conversation_id"].(float64); ok {
		return int64(val)
	}
	if val, ok := payload["conversation_id"].(string); ok {
		if parsed, err := strconv.ParseInt(val, 10, 64); err == nil {
			return parsed
		}
	}
	return 0
}

func (h *Handler) extractInt64(val interface{}) *int64 {
	if idFloat, ok := val.(float64); ok {
		id := int64(idFloat)
		return &id
	}
	if idStr, ok := val.(string); ok {
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
			return &id
		}
	}
	return nil
}
