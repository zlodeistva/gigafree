# GigaFree

An OpenAI-compatible proxy for GigaChat, written in Go. Supports `gigachat-4` and `gigachat-3.5-ultra`, streaming responses, and tool calls. By default, it uses a third-party gateway; its availability and terms are determined by its operator.

> [!WARNING]
> **Third-party API disclaimer:** GigaFree is not affiliated with or responsible for `gigatool.app` or its operators. The gateway is an independent third-party service; its availability, security, privacy practices, and terms are outside this project's control. Requests and their contents are sent to the configured gateway. Use it at your own discretion and do not send sensitive information unless you trust the service.
>
> For additional isolation, consider running GigaFree in a virtual machine. A virtual machine does not prevent the gateway from receiving your requests or guarantee security.

## Getting started

Requires Go 1.19 or later.

```bash
cp .env.example .env
```

Generate a random key and put it in `.env` as `GIGAFREE_API_KEY`:

```bash
python3 -c 'import secrets; print("sk-" + secrets.token_urlsafe(32))'
```

Do not publish `.env` or use someone else's example key. If no key is configured, a new temporary key is generated on each start.

```bash
go build -o bin/gigafree ./cmd/gigafree
./bin/gigafree
```

The example API address is `http://127.0.0.1:8081/v1`. The `.env` file is loaded from the working directory; existing environment variables take precedence. Run `go test ./...` to test the project.

## OpenCode

Add this provider to your existing `~/.config/opencode/opencode.json` (or project `opencode.json`), preserving your other settings:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "gigafree": {
      "name": "GigaFree",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": {
        "baseURL": "http://127.0.0.1:8081/v1",
        "apiKey": "{env:GIGAFREE_API_KEY}"
      },
      "models": {
        "gigachat-4": { "name": "GigaChat 4" },
        "gigachat-3.5-ultra": { "name": "GigaChat 3.5 Ultra" }
      }
    }
  }
}
```

Set `GIGAFREE_API_KEY` in the OpenCode server's environment to the same value as in `.env`. GigaFree's `.env` does not automatically configure OpenCode's environment. Select a model using `/models`, or add `"model": "gigafree/gigachat-4"` at the top level of the OpenCode configuration to make it the default.

