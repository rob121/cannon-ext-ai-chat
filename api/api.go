// Package api is the chat contract shared by the extension and other Cannon extensions.
package api

const (
	// ExtensionName is the Cannon extension id that owns AI credentials.
	ExtensionName = "cannon-ext-ai-chat"
	// ChatPath is the Unix-socket route other extensions call. It is not a public site URL.
	ChatPath = "/ai/v1/chat"
)

// Message is one turn in a chat completion.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompleteRequest asks the active AI backend to continue a conversation.
// Credentials are not accepted here. The AI Chat extension supplies them.
type CompleteRequest struct {
	Messages  []Message `json:"messages"`
	MaxTokens int       `json:"max_tokens,omitempty"`
}

// CompleteResponse is a provider-neutral completion.
type CompleteResponse struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}
