# GigaFree

An OpenAI-compatible HTTP API proxy for **GigaChat**, written in Go, with support for reasoning output (`reasoning_content`).

GigaFree follows the MultiTool application flow: it automatically registers an installation with the vendor gateway using DPoP ES256, without requiring a Sber client ID or secret.

The proxy supports:
- `gigachat-3.5-ultra`
- `gigachat-4`
- `deepseek-v4.1-flash` *(limited)*

Requests for other models receive an OpenAI-style `404 model_not_found` error.

---

```
OpenAI client ────────► GigaFree ────────► https://gw.gigatool.app/gigachat
(Cursor, Open-WebUI,     (Synthetic machine ID,      (Vendor gateway,
 OpenAI SDK,             DPoP ES256 registration,   Sber enterprise pool,
 LangChain, LiteLLM)     OpenAI <-> GigaChat,       reasoning_content support)
                         reasoning streaming)
```

---

## Features

1. **OpenAI-compatible format:**
   - Endpoints `/v1/chat/completions`, `/v1/models`, `/v1/models/{model}` (also `/chat/completions` and `/models`).
   - SSE streaming (`chat.completion.chunk`), including reasoning blocks (`delta.reasoning_content`).
   - Standard OpenAI error envelope (`{"error": {"message": ..., "type": ..., "code": ...}}`).
   - Responses retain the requested model (`model: "gigachat-4"` or `model: "gigachat-3.5-ultra"`).

2. **Synthetic machine ID and automatic rotation:**
   - GigaFree does **not read** real system hardware identifiers (`/etc/machine-id`, the Windows registry, `ioreg`).
   - It generates a cryptographically random synthetic identifier and stores it in the state directory.
   - When the request limit is reached or the gateway reports HTTP 429 / 402 / `budget exhausted`, the service generates a new machine ID, resets the session, registers a new token, and retries the request.
   - `GIGAFREE_MACHINE_ID` overrides the identifier; `GIGAFREE_REQUEST_LIMIT` sets the rotation threshold.

3. **Zero-BYOK:**
   - No Sber API credentials are required in gateway mode.
   - The client generates an ECDSA P-256 key pair, signs a DPoP proof, and obtains an install token from the vendor gateway.

4. **DeepSeek V4.1 Flash (limited):**
   - `deepseek-v4.1-flash` is supported alongside the GigaChat models.

---

## Quick start

### Build and run

```bash
# Build the binary
go build -o gigafree ./cmd/gigafree

# Run (automatically registers an installation with the gateway)
./gigafree
```

If no key is configured in the environment or `.env`, the service generates an ephemeral access token (not saved to disk and replaced on each start) and displays a banner:

```
  GigaFree is ready
  ------------------------------------------------------------
  Base URL : http://127.0.0.1:8080/v1
  API key  : sk-...
  ------------------------------------------------------------
```

---

## Usage examples

### 1. Request `gigachat-4` with reasoning output

```bash
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $OPENAI_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gigachat-4",
    "messages": [
      {"role": "user", "content": "How many letters are in the word cat?"}
    ]
  }'
```

Response:
```json
{
  "id": "chatcmpl-a1b2c3d4...",
  "object": "chat.completion",
  "created": 1700000000,
  "model": "gigachat-4",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "The word cat has three letters.",
        "reasoning_content": "Count the letters in cat..."
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 20,
    "completion_tokens": 85,
    "total_tokens": 105
  }
}
```

### 2. Streaming (Server-Sent Events)

```bash
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $OPENAI_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gigachat-3.5-ultra",
    "stream": true,
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

### 3. List models

```bash
curl http://127.0.0.1:8080/v1/models \
  -H "Authorization: Bearer $OPENAI_API_KEY"
```

Response:
```json
{
  "object": "list",
  "data": [
    {
      "id": "gigachat-3.5-ultra",
      "object": "model",
      "created": 1700000000,
      "owned_by": "gigafree"
    },
    {
      "id": "gigachat-4",
      "object": "model",
      "created": 1700000000,
      "owned_by": "gigafree"
    }
  ]
}
```

### 4. Get information about a model

```bash
curl http://127.0.0.1:8080/v1/models/gigachat-4 \
  -H "Authorization: Bearer $OPENAI_API_KEY"
```

---

## Supported models and aliases

| Model | Accepted aliases | Gateway upstream | Description |
| --- | --- | --- | --- |
| **`gigachat-4`** *(default)* | `gigachat4`, `gigachat-4-moa`, `gigachat-moa`, `gigachat-4-reasoning` | `GigaChat-4-Reasoning` | Reasoning model with extended context |
| **`gigachat-3.5-ultra`** | `gigachat-ultra`, `gigachat3.5-ultra`, `gigachat-3.5-ultra-reasoning` | `GigaChat-3.5-Ultra-Reasoning` | Reasoning model (`GigaChat 3.5 Ultra`) |
| **`deepseek-v4.1-flash`** *(limited)* | `deepseek/deepseek-v4.1-flash` | `deepseek-v4.1-flash` | Limited support |

*Requests for other models (such as `gpt-4` or `deepseek-v4-pro`) return `404 model_not_found`.*

---

## Environment configuration

| Variable | Default | Description |
| --- | --- | --- |
| `GIGAFREE_ADDR` | `:8080` | HTTP listen address |
| `GIGAFREE_API_KEY` | — | Proxy authorization key (generated automatically if unset) |
| `GIGAFREE_DEFAULT_MODEL` | `gigachat-4` | Default model when the request omits `model` |
| `GIGAFREE_MACHINE_ID` | — | Override the synthetic machine ID (32 hexadecimal characters) |
| `GIGAFREE_REQUEST_LIMIT` | `0` (auto) | Request limit before rotating the machine ID and obtaining a new token |
| `GIGAFREE_GATEWAY_STATE` | `~/.config/gigafree/gateway` | Directory for the ECDSA key, token, and synthetic machine ID (`off` disables persistence) |
| `GIGAFREE_GATEWAY_URL` | `https://gw.gigatool.app` | Primary vendor gateway URL |
| `GIGAFREE_GATEWAY_PEERS` | `gw2, gw3, gw4` | Fallback vendor gateways |
| `GIGAFREE_REQUEST_TIMEOUT`| `5m` | Model response timeout |
| `GIGAFREE_INLINE_IMAGES` | `true` | Convert `<img src="uuid"/>` tags to base64 data URLs |

*Variables prefixed with `GIGAPROXY_*` are also supported for backward compatibility.*
