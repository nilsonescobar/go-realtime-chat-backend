package hub

import (
	"context"
	"fmt"
	"log"
	"realtime-chat/models"
	"sync"

	"github.com/redis/go-redis/v9"
)

type Hub struct {
	clients    map[string]*models.Client
	rooms      map[int64]map[string]bool
	Register   chan *models.Client
	Unregister chan *models.Client
	broadcast  chan *BroadcastMessage
	mu         sync.RWMutex
	redis      *redis.Client
	ctx        context.Context
}

type BroadcastMessage struct {
	ConversationID int64
	Message        []byte
}

func NewHub(redisClient *redis.Client) *Hub {
	return &Hub{
		clients:    make(map[string]*models.Client),
		rooms:      make(map[int64]map[string]bool),
		Register:   make(chan *models.Client),
		Unregister: make(chan *models.Client),
		broadcast:  make(chan *BroadcastMessage, 256),
		redis:      redisClient,
		ctx:        context.Background(),
	}
}

func (h *Hub) Run() {
	go h.subscribeToRedis()

	for {
		select {
		case client := <-h.Register:
			h.registerClient(client)
		case client := <-h.Unregister:
			h.unregisterClient(client)
		case message := <-h.broadcast:
			h.broadcastToRoom(message)
		}
	}
}

func (h *Hub) registerClient(client *models.Client) {
	h.mu.Lock()
	h.clients[client.ID] = client
	h.mu.Unlock()
	log.Printf("Client registered: %s (UserID: %d)", client.ID, client.UserID)
}

func (h *Hub) unregisterClient(client *models.Client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.clients[client.ID]; ok {
		for roomID := range client.ConversationIDs {
			if clients, ok := h.rooms[roomID]; ok {
				delete(clients, client.ID)
				if len(clients) == 0 {
					delete(h.rooms, roomID)
				}
			}
		}
		delete(h.clients, client.ID)
		close(client.Send)
		log.Printf("Client unregistered: %s (UserID: %d)", client.ID, client.UserID)
	}
}

func (h *Hub) JoinConversation(clientID string, conversationID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()

	client, ok := h.clients[clientID]
	if !ok {
		return
	}

	if h.rooms[conversationID] == nil {
		h.rooms[conversationID] = make(map[string]bool)
	}

	h.rooms[conversationID][clientID] = true
	client.ConversationIDs[conversationID] = true
	log.Printf("Client %s joined conversation %d", clientID, conversationID)
}

func (h *Hub) LeaveConversation(clientID string, conversationID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()

	client, ok := h.clients[clientID]
	if !ok {
		return
	}

	if clients, ok := h.rooms[conversationID]; ok {
		delete(clients, clientID)
		if len(clients) == 0 {
			delete(h.rooms, conversationID)
		}
	}

	delete(client.ConversationIDs, conversationID)
	log.Printf("Client %s left conversation %d", clientID, conversationID)
}

func (h *Hub) BroadcastMessage(conversationID int64, message []byte) {
	h.broadcast <- &BroadcastMessage{
		ConversationID: conversationID,
		Message:        message,
	}
}

func (h *Hub) broadcastToRoom(msg *BroadcastMessage) {
	channel := fmt.Sprintf("chat:room:%d", msg.ConversationID)
	h.redis.Publish(h.ctx, channel, msg.Message)
}

func (h *Hub) BroadcastToOthers(conversationID int64, excludeClientID string, message []byte) {
	h.mu.RLock()
	clientIDs := make([]string, 0)
	if clients, ok := h.rooms[conversationID]; ok {
		for clientID := range clients {
			if clientID != excludeClientID {
				clientIDs = append(clientIDs, clientID)
			}
		}
	}
	h.mu.RUnlock()

	for _, clientID := range clientIDs {
		h.mu.RLock()
		client, ok := h.clients[clientID]
		h.mu.RUnlock()

		if ok {
			select {
			case client.Send <- message:
			default:
				log.Printf("Skipped message to client %s (channel full)", clientID)
			}
		}
	}
}

func (h *Hub) subscribeToRedis() {
	pubsub := h.redis.PSubscribe(h.ctx, "chat:room:*")
	defer pubsub.Close()

	log.Println("Subscribed to Redis pub/sub: chat:room:*")

	ch := pubsub.Channel()
	for msg := range ch {
		var conversationID int64
		fmt.Sscanf(msg.Channel, "chat:room:%d", &conversationID)

		h.mu.RLock()
		clientIDs := make([]string, 0)
		if roomClients, ok := h.rooms[conversationID]; ok {
			for clientID := range roomClients {
				clientIDs = append(clientIDs, clientID)
			}
		}
		h.mu.RUnlock()

		for _, clientID := range clientIDs {
			h.mu.RLock()
			client, ok := h.clients[clientID]
			h.mu.RUnlock()

			if ok {
				select {
				case client.Send <- []byte(msg.Payload):
				default:
					log.Printf("Client %s channel full, message dropped", clientID)
				}
			}
		}
	}
}

func (h *Hub) GetRedis() *redis.Client {
	return h.redis
}

func (h *Hub) GetClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *Hub) GetRoomCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms)
}

func (h *Hub) GetClientsInRoom(conversationID int64) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	clientIDs := make([]string, 0)
	if clients, ok := h.rooms[conversationID]; ok {
		for clientID := range clients {
			clientIDs = append(clientIDs, clientID)
		}
	}
	return clientIDs
}

func (h *Hub) HealthCheck() map[string]interface{} {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return map[string]interface{}{
		"clients": len(h.clients),
		"rooms":   len(h.rooms),
		"status":  "healthy",
		"redis":   h.redis.Ping(h.ctx).Err() == nil,
	}
}
