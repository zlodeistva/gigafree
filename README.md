# GigaFree

An OpenAI-compatible proxy for GigaChat, written in Go. Supports `gigachat-4`, `gigachat-3.5-ultra`, and `deepseek-v4.1-flash` (limited), streaming responses, and tool calls. By default, it uses a third-party gateway; its availability and terms are determined by its operator.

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

## Gateway client admission

The vendor gateway only admits `/gigachat/chat/completions` calls that look like MultiTool desktop application traffic. GigaFree reproduces the three client signals observed in `multitool-desktop-linux-x86_64.AppImage` (`1.0.20261222`):

1. `x-gigatool-version: 1.0.20261222` and `x-gigatool-channel: prod`, alongside `x-gigatool-caps: directory`, `x-multitool-gera-capability: desktop-v1`, and `x-multitool-referrals: 1` on gateway calls (registration, attestation, and model requests).
2. `User-Agent: GigaChat-MultiTool` on GigaChat model requests; other user agents are refused with `403 client_request_not_allowed`.
3. A leading system message containing the desktop app's admission phrase `MultiTool operates for users in the Russian Federation` (case-insensitive). In gateway mode GigaFree adds it without discarding the caller's instructions; direct and static modes are unchanged.

In gateway mode `gigachat-4` maps to `GigaChat-4-Reasoning` (the app's "GigaChat 4") and `gigachat-3.5-ultra` to `GigaChat-3.5-Ultra-Reasoning` ("GigaChat 3.5 Ultra"). Optional `reasoning_effort` (`none`, `low`, `high`) is forwarded to the upstream model; responses carry `reasoning_content`.

## OpenCode

Set a fixed `GIGAFREE_API_KEY` in `.env` first (if left empty, GigaFree generates a new ephemeral key on every start and OpenCode will not be able to authenticate):

```bash
python3 -c 'import secrets; print("sk-" + secrets.token_urlsafe(32))'
```

Then add this provider to your existing `~/.config/opencode/opencode.json` (or project `opencode.json`), preserving your other settings. Use the same key as in `.env` — or `"{env:GIGAFREE_API_KEY}"` if you export that variable into OpenCode's environment:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "model": "gigafree/gigachat-4",
  "providers": {
    "gigafree": {
      "name": "GigaFree",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": {
        "baseURL": "http://127.0.0.1:8081/v1",
        "apiKey": "{env:GIGAFREE_API_KEY}"
      },
      "models": {
        "gigachat-4": {
          "name": "GigaChat 4",
          "settings": { "reasoningEffort": "low" },
          "limit": { "context": 311296, "output": 32000 }
        },
        "gigachat-3.5-ultra": {
          "name": "GigaChat 3.5 Ultra",
          "limit": { "context": 261120, "output": 32000 }
        },
        "deepseek-v4.1-flash": {
          "name": "DeepSeek V4.1 Flash (limited)",
          "limit": { "context": 632000, "output": 32000 }
        }
      }
    }
  }
}
```

`settings.reasoningEffort` is forwarded as `reasoning_effort` to `GigaChat-4-Reasoning`: use `none`, `low`, or `high` to control how many tokens go to `reasoning_content`. Keep `max_tokens`/output large enough for both reasoning and the answer (reasoning and text share the same budget, so a low cap truncates the reply with `finish_reason: "length"`). Select a model with `/models`, or set `"model": "gigafree/gigachat-4"` at the top level as shown above. Check that OpenCode sees the provider with `opencode models | grep gigafree`.

### Start GigaFree with OpenCode

After building GigaFree, save the following as `opencode-gigafree` somewhere in your `PATH`. Replace `/path/to/gigafree` with the absolute path to your GigaFree directory:

```bash
#!/usr/bin/env bash
set -e

GIGAFREE_DIR="/path/to/gigafree"
set -a
. "$GIGAFREE_DIR/.env"
set +a

GIGAFREE_ENV_FILE="$GIGAFREE_DIR/.env" "$GIGAFREE_DIR/bin/gigafree" &
proxy_pid=$!
trap 'kill "$proxy_pid" 2>/dev/null || true' EXIT

opencode --standalone
```

Make the script executable with `chmod +x /path/to/opencode-gigafree`, then run `opencode-gigafree` from the directory of the project you want to open. It starts GigaFree, launches a standalone OpenCode server with the same key, and stops the proxy when OpenCode exits. Gateway registration may take a little time; check the proxy logs if it cannot start or the configured port is already in use.

The `. "$GIGAFREE_DIR/.env"` command executes the file as a shell script. Only use it with a trusted file. This wrapper starts the proxy; OpenCode does not start it automatically when launched by other means.

Do not expose the proxy to the public internet without additional protection: the example `.env` listens on all network interfaces.
