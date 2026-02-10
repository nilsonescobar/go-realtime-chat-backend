package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"realtime-chat/config"
	"realtime-chat/database"
	"realtime-chat/handlers"
	"realtime-chat/hub"

	"github.com/gorilla/mux"
	"github.com/redis/go-redis/v9"
	"github.com/rs/cors"
)

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		token := r.Header.Get("Authorization")
		hasAuth := false
		authSource := "Ninguno"

		if token != "" {
			hasAuth = true
			authSource = "Header"
		} else {
			tokenQuery := r.URL.Query().Get("token")
			if tokenQuery != "" {
				hasAuth = true
				authSource = "URL Query"
			}
		}

		log.Printf("REQUEST: %s %s", r.Method, r.URL.Path)

		if hasAuth {
			log.Printf("Auth: %s", authSource)
		} else {
			log.Println("WARNING: No token")
		}

		next.ServeHTTP(w, r)

		log.Printf("DONE: %s %s (%v)", r.Method, r.URL.Path, time.Since(start))
	})
}

func main() {
	cfg := config.LoadConfig()

	log.Printf("Connecting to DB: %s", cfg.DatabaseURL)
	log.Printf("Connecting to Redis: %s", cfg.RedisAddr)

	db, err := database.NewDatabase(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("DB Error: %v", err)
	}
	defer db.Close()

	if err := db.InitTables(); err != nil {
		log.Printf("Warning initializing tables: %v", err)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
	})
	if err := redisClient.Ping(context.Background()).Err(); err != nil {
		log.Fatalf("Redis Error: %v", err)
	}

	h := hub.NewHub(redisClient)
	go h.Run()

	handler := handlers.NewHandler(h, db, cfg)
	r := mux.NewRouter()

	r.Use(loggingMiddleware)

	r.HandleFunc("/ws", handler.HandleWebSocket)

	api := r.PathPrefix("/api").Subrouter()
	api.Use(handler.AuthMiddleware)
	api.HandleFunc("/conversations", handler.CreateConversation).Methods("POST")
	api.HandleFunc("/conversations", handler.GetConversations).Methods("GET")
	api.HandleFunc("/conversations/delete", handler.DeleteConversation).Methods("POST")
	api.HandleFunc("/keys/publish", handler.PublishPublicKey).Methods("POST")
	api.HandleFunc("/keys/public", handler.GetPublicKey).Methods("GET")

	c := cors.New(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type"},
		AllowCredentials: true,
	})

	log.Printf("Chat Service running on port %s", cfg.ServerPort)
	http.ListenAndServe(":"+cfg.ServerPort, c.Handler(r))
}
