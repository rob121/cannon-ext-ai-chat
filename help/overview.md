# AI Chat

Admin-only gateway for site AI. There is no public page.

## Backends

Configure credentials under the extension configuration screen, then choose the active backend:

- **OpenAI** — `https://api.openai.com`
- **Anthropic** — Claude messages API
- **Google Gemini**
- **OpenAI-compatible** — Groq, OpenRouter, Mistral, Together, or any host that accepts `POST /v1/chat/completions`

Only the active backend is called. API keys stay in this extension.

## Other extensions

Call `POST /ai/v1/chat` on this extension's Unix socket. Import `github.com/rob121/cannon-ext-ai-chat/client`. Do not copy API keys into the caller.

## Site chat

The admin chat can draft articles, leadership bios, HTML blocks, and menu items. Site guidance in the extension configuration is appended to that chat prompt, so theme conventions stay with the site. Proposed changes stay pending until an administrator applies them. Articles are saved as drafts unless the proposal says published. Bios require the Bios extension tables. Blocks are HTML in a template space. Menu items link an existing route.
