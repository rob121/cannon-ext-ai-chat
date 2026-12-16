# AI Chat

Admin-only [Cannon](https://github.com/rob121/cannon) extension. It stores credentials for OpenAI, Anthropic, Gemini, and OpenAI-compatible hosts, and it gives administrators a chat that can draft articles and bios.

There is no public page. API keys stay in this extension. Other extensions call the socket route and never see them.

## Backends

Choose the active backend in Cannon under Configuration → Extensions → AI Chat. The gateway is [Lura](https://github.com/luraproject/lura) used in process: one proxy stack per host and path, with provider-specific request and response mapping around it.

| Backend | Default origin | Request |
| --- | --- | --- |
| OpenAI | `https://api.openai.com` | `POST /v1/chat/completions` |
| Anthropic | `https://api.anthropic.com` | `POST /v1/messages` |
| Gemini | `https://generativelanguage.googleapis.com` | `POST /v1beta/models/{model}:generateContent` |
| OpenAI-compatible | your origin | `POST {path}/v1/chat/completions` |

The compatible base URL can include a path prefix, for example `https://api.groq.com/openai`.

## Other extensions

```go
resp, err := client.Complete(ctx, db, api.CompleteRequest{
    Messages: []api.Message{{Role: "user", Content: "Summarize this page."}},
})
```

`client.Complete` looks up the active `cannon-ext-ai-chat` row and dials its Unix socket at `POST /ai/v1/chat`. That route is not published on the site.

## Site chat

The admin screen is at `/admin/extension-apps/cannon-ext-ai-chat`. It is rendered in the admin page and talks to the extension over the admin WebSocket at `/ws`. Site-specific notes, such as HTML wrappers, belong in the Site guidance field on the configuration screen and are appended to the chat prompt. The model menu is stored per provider. A model the provider no longer returns is kept and marked inactive. The model may propose `create_article`, `create_bio`, `create_block`, and `create_menu_item` actions inside an `actions` fence. Those stay pending until an administrator applies them. Articles default to draft. Bios require the Bios extension tables.

Permission: `cannon-ext-ai-chat.manage`.
