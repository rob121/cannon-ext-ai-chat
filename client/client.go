// Package client calls the AI Chat extension over its Cannon Unix socket.
// Callers never receive provider API keys.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rob121/cannon-ext-ai-chat/api"
	"gorm.io/gorm"
)

// Complete sends a chat request to the active AI Chat extension.
func Complete(ctx context.Context, db *gorm.DB, req api.CompleteRequest) (api.CompleteResponse, error) {
	socketPath, err := SocketPath(db)
	if err != nil {
		return api.CompleteResponse{}, err
	}
	return CompleteAt(ctx, socketPath, req)
}

// SocketPath returns the Unix socket for the active AI Chat extension.
func SocketPath(db *gorm.DB) (string, error) {
	if db == nil {
		return "", fmt.Errorf("database is required")
	}
	var row struct {
		Socket string
	}
	err := db.Table("extensions").Select("socket").Where("name = ? AND status = ?", api.ExtensionName, "active").Take(&row).Error
	if err == gorm.ErrRecordNotFound {
		return "", fmt.Errorf("AI Chat extension is not active")
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(row.Socket) == "" {
		return "", fmt.Errorf("AI Chat extension has no socket")
	}
	return row.Socket, nil
}

// CompleteAt posts a chat request to an extension socket.
func CompleteAt(ctx context.Context, socketPath string, req api.CompleteRequest) (api.CompleteResponse, error) {
	if strings.TrimSpace(socketPath) == "" {
		return api.CompleteResponse{}, fmt.Errorf("socket path is required")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return api.CompleteResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://cannon"+api.ChatPath, bytes.NewReader(body))
	if err != nil {
		return api.CompleteResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	client := &http.Client{
		Timeout: 120 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", socketPath)
			},
		},
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return api.CompleteResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return api.CompleteResponse{}, err
	}
	if resp.StatusCode >= 300 {
		return api.CompleteResponse{}, fmt.Errorf("AI Chat returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out api.CompleteResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return api.CompleteResponse{}, err
	}
	return out, nil
}
