# 💬 Real-Time Chat Service

WebSocket-based chat microservice built with Go, Redis pub/sub, and end-to-end encryption.

## 🚀 Features

- **Real-time messaging** via WebSockets
- **1-on-1 conversations**
- **Typing indicators** and read receipts
- **Message reactions** (👍❤️😂🎉)
- **Delete messages** (for me / for everyone)
- **E2E encryption** (ECDH + AES-256)
- **Horizontal scaling** with Redis pub/sub
- **Pagination** for message history

## 🏗️ Architecture

```
Backend Go (Chat Service)
    ├── WebSocket connections
    ├── Redis pub/sub (multi-instance)
    └── PostgreSQL (message persistence)
```

Designed to complement a Java backend handling authentication and user management.

## 📋 Prerequisites

- Go 1.23+
- Docker & Docker Compose
- PostgreSQL database
- Redis

## ⚙️ Installation

1. **Clone repository**
```bash
git clone https://github.com/nilsonescobar/go-realtime-chat-backend.git
cd go-realtime-chat-backend
```

2. **Configure environment**
```bash
cp .env.example .env
# Edit .env with your credentials
```

3. **Run migrations**
```sql
psql -h YOUR_HOST -U YOUR_USER -d YOUR_DB -f migrations.sql
```

4. **Start services**
```bash
docker-compose up --build
```

Server runs on `http://localhost:8000`

## 🔌 API Endpoints

### HTTP
- `POST /api/conversations` - Create conversation
- `GET /api/conversations` - List conversations
- `POST /api/conversations/delete` - Delete conversation
- `POST /api/keys/publish` - Publish public key (E2E)
- `GET /api/keys/public?user_id=X` - Get user's public key

### WebSocket
Connect to `ws://localhost:8000/ws?token=JWT_TOKEN`

**Events:**
- `join_conversation` - Join chat room
- `message` - Send message
- `encrypted_message` - Send encrypted message
- `typing` - Typing indicator
- `read_receipt` - Mark as read
- `load_history` - Load message history
- `delete_message` - Delete message
- `add_reaction` - React to message
- `remove_reaction` - Remove reaction

## 📦 Tech Stack

- **Go 1.23** - Backend language
- **Gorilla WebSocket** - WebSocket handling
- **Redis** - Pub/sub for scaling
- **PostgreSQL** - Message persistence
- **JWT** - Authentication (shared with main backend)
- **Docker** - Containerization

## 🔐 Security

- JWT token validation
- E2E encryption support (ECDH + AES-256)
- User authorization per conversation
- Rate limiting ready

## 📚 Documentation

See `/docs` folder for:
- [API Reference](docs/API.md)
- [WebSocket Events](docs/WEBSOCKET.md)
- [E2E Encryption](docs/ENCRYPTION.md)

## 🤝 Contributing

Pull requests welcome. For major changes, open an issue first.

## 📄 License

MIT

## 👤 Author

Nilson Escobar - [GitHub](https://github.com/YOUR_USERNAME)

---

**Status:** Ready ✅