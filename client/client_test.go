package client

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rob121/cannon-ext-ai-chat/api"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCompleteAtUnixSocket(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "chat.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc(api.ChatPath, func(w http.ResponseWriter, r *http.Request) {
		var req api.CompleteRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Messages[0].Content != "Hello" {
			t.Errorf("content %q", req.Messages[0].Content)
		}
		_ = json.NewEncoder(w).Encode(api.CompleteResponse{Text: "ok", Provider: "openai", Model: "gpt"})
	})
	go http.Serve(listener, mux)

	got, err := CompleteAt(context.Background(), socketPath, api.CompleteRequest{
		Messages: []api.Message{{Role: "user", Content: "Hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "ok" || got.Provider != "openai" {
		t.Fatalf("%+v", got)
	}
}

func TestSocketPathRequiresActiveRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ext.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE extensions (name TEXT, socket TEXT, status TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := SocketPath(db); err == nil {
		t.Fatal("expected missing extension error")
	}
	if err := db.Exec(`INSERT INTO extensions (name, socket, status) VALUES (?, ?, ?)`, api.ExtensionName, "/tmp/ai.sock", "inactive").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := SocketPath(db); err == nil {
		t.Fatal("expected inactive extension error")
	}
}
