# gemini-web2api

<p align="center">
  <img src="https://raw.githubusercontent.com/Sophomoresty/gemini-web2api/main/logo.png" width="200" alt="gemini-web2api logo">
</p>

[English](README.md) | [中文文档](README.zh-CN.md)

[![CI](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml/badge.svg)](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml)

High-performance Go proxy converting Google Gemini's web interface into OpenAI-compatible and Anthropic Messages APIs. Zero cost, cross-platform, single static binary.

This is a complete Go rewrite of the original [Python gemini-web2api](https://github.com/Sophomoresty/gemini-web2api). It features massive concurrency throughput, minimal memory footprint, and enhanced capabilities such as **TLS Impersonation** for WAF bypass.

## Key Features

- **Optional API Keys**: No auth when `api_keys` is empty, OpenAI-style Bearer auth when configured.
- **OpenAI Compatible**: Drop-in replacement for `/v1/chat/completions`, `/v1/models`, and `/v1/responses` (Codex CLI).
- **Anthropic Compatible**: `/v1/messages` and `/v1/messages/count_tokens` with SSE streaming for Claude Code 🔥.
- **Browser Cookie Import**: Cookie-Editor style `cookie.json` is detected automatically when `cookie_file` is unset.
- **Multi-Account Pool & Easy Management**: Manage multiple Gemini accounts with per-account proxies, automatic failover/cooldown, a built-in `/admin` Web UI, REST Admin API, and `accounts` CLI subcommands.
- **Stateful Sessions**: Optional continuation of Gemini Web threads with context compression and rollover for long runs.
- **Multimodal (Vision)**: Fully supports sending images (`image_url` / base64) to Gemini using Scotty Resumable Upload protocol natively with built-in image compression.
- **TLS Impersonation**: Built-in support to bypass Cloudflare/WAF by mimicking Chrome/Edge TLS fingerprints using `tls-client`.
- **Tool Calling**: Full function calling support (OpenAI format).
- **Multiple Models**: Gemini Helium, Neon, Carbon and Argon, plus legacy Flash, Thinking, Pro, Auto, and Lite models. Models available on your account roster are auto-registered at startup.
- **Thinking Depth**: Adjustable reasoning via `@think=N` suffix (0=deepest, 4=shallowest).
- **Web Search**: Built-in internet access (Gemini's native search).
- **High Performance**: Pure Go static binary with high concurrent SSE streaming throughput and minimal memory footprint.
- **Cross-Platform**: Zero runtime dependencies, single static binary.
- **Codex CLI**: Responses API (`/v1/responses`) for OpenAI Codex integration.
- **Gemini CLI**: Google native API (`/v1beta/models`) for Gemini CLI compatibility.

## Quick Start

### 1. Download Pre-built Binary (Recommended)

Download the pre-compiled binary for your OS (Linux, macOS, Windows) from the [Releases](https://github.com/ikhsan3adi/gemini-web2api/releases) page:

**Linux / macOS:**

```bash
chmod +x gemini-web2api
./gemini-web2api --port 8081
```

**Windows (PowerShell / Command Prompt):**

```powershell
.\gemini-web2api.exe --port 8081
```

### 2. Install via Go Toolchain

If you have Go 1.26+ installed on your system:

```bash
go install github.com/ikhsan3adi/gemini-web2api@latest
```

This compiles and places the binary directly into your `$GOPATH/bin` (or `%USERPROFILE%\go\bin`). Run it from anywhere:

```bash
gemini-web2api --port 8081
```

### 3. Build from Source

Prerequisites: Go 1.26+

```bash
git clone https://github.com/ikhsan3adi/gemini-web2api.git
cd gemini-web2api
```

After building, run the executable:

**Linux / macOS:**

```bash
go build -o gemini-web2api .
./gemini-web2api --port 8081
```

**Windows (PowerShell / Command Prompt):**

```powershell
go build -o gemini-web2api.exe .
.\gemini-web2api.exe --port 8081
```

Server starts at `http://localhost:8081/v1`.

### 4. Run via Docker

Before running via Docker, copy the example config file:

```bash
cp config.example.json config.json
```

For cookie authentication, export your browser cookies to `cookie.json` (see [How to get cookies](#how-to-get-cookies)) and add `-v ./cookie.json:/app/cookie.json:ro` to the commands below. Docker Compose mounts it automatically.

#### Option A: Run pre-built GHCR Image (No git clone needed)

```bash
docker run -d --name gemini-web2api -p 8081:8081 ghcr.io/ikhsan3adi/gemini-web2api:latest
```

#### Option B: Build and run locally

```bash
docker build -t gemini-web2api .
docker run -d --name gemini-web2api -p 8081:8081 -v ./config.json:/app/config.json gemini-web2api
```

#### Option C: Docker Compose

```bash
docker compose up -d
```

> **Note**: If you get empty responses (`content: null`) with Docker's default bridge network, switch to host networking: `docker run --network host ...` or add `network_mode: host` in your compose file. This is caused by Gemini's upstream rejecting requests from certain Docker NAT IP ranges.

### 5. Run in the Background (Binary)

The binary can detach itself, so no terminal, systemd unit, or `nohup` is required:

```bash
./gemini-web2api --port 8081 --background   # or -d
```

It waits until the child has bound its port before reporting success, so a bad config or an occupied port fails with a non-zero exit instead of leaving a dead daemon behind. Logs go to `~/.config/gemini-web2api/gemini-web2api.log` by default.

```bash
./gemini-web2api --status    # Running (pid ...) / Not running
./gemini-web2api --stop      # SIGTERM, graceful shutdown
```

Override the paths with `--pid-file` and `--log-file`, or move both defaults elsewhere with `GEMINI_WEB2API_STATE_DIR`. The pid file is locked while the server runs, so a stale file left by a crash is reported as `Not running` and cleaned up rather than trusted. Starting twice is refused while the lock is held. Background mode is not available on Windows; use a service manager or scheduled task there.

## Client Configuration

### Cherry Studio / ChatBox / any OpenAI client

| Field    | Value                                                               |
| -------- | ------------------------------------------------------------------- |
| Base URL | `http://localhost:8081/v1`                                          |
| API Key  | any `api_keys` value from `config.json`; anything if not configured |
| Model    | `gemini-4-hydrogen`                                                 |

### curl

#### bash / macOS / Linux

```bash
curl http://localhost:8081/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-your-key" \
  -d '{"model":"gemini-4-hydrogen","messages":[{"role":"user","content":"Hello!"}]}'
```

#### PowerShell (Windows)

```powershell
curl.exe --% http://127.0.0.1:8081/v1/chat/completions -H "Content-Type: application/json" -H "Authorization: Bearer sk-your-key" -d "{\"model\":\"gemini-4-hydrogen\",\"messages\":[{\"role\":\"user\",\"content\":\"Hello!\"}]}"
```

> Note: On Windows PowerShell, use `curl.exe` and `--%` so PowerShell does not reinterpret JSON quoting or curl options.

### OpenAI Python SDK

```python
from openai import OpenAI
client = OpenAI(base_url="http://localhost:8081/v1", api_key="sk-your-key")
resp = client.chat.completions.create(
    model="gemini-4-hydrogen",
    messages=[{"role": "user", "content": "Explain quantum computing"}]
)
print(resp.choices[0].message.content)
```

### Claude Code (Anthropic Messages API)

```bash
export ANTHROPIC_BASE_URL=http://localhost:8081
export ANTHROPIC_API_KEY=sk-your-key
export ANTHROPIC_MODEL=gemini-4-hydrogen
claude
```

Supports Anthropic Messages endpoints:

- `POST /v1/messages`: non-streaming JSON and streaming SSE (`message_start`, `content_block_*`, `message_delta`, `message_stop`)
- `POST /v1/messages/count_tokens`: returns character-based token estimates (`len(prompt) / 4`)

With cookies and `session_enabled: true`, multi-turn Claude Code requests continue the same Gemini Web thread. See [Stateful Sessions](#4-stateful-sessions).

> **Note**: When `stream: true` is sent with tool definitions enabled (`tool_choice != "none"`), the server buffers the upstream response to parse `tool_call` blocks before emitting Anthropic SSE events rather than streaming raw tokens live.

### Gemini CLI

```bash
export GEMINI_API_KEY=none
export GOOGLE_GEMINI_BASE_URL=http://localhost:8081
gemini
```

Supports Google native API endpoints:

- `GET /v1beta/models`: list models
- `POST /v1beta/models/{model}:generateContent`: non-streaming
- `POST /v1beta/models/{model}:streamGenerateContent`: streaming (SSE)

## Available Models

Ordered from the strongest/newest frontier models down to lightweight and legacy aliases.

| Model                                  | Tier        | Description                                    | Output          |
| -------------------------------------- | ----------- | ---------------------------------------------- | --------------- |
| `gemini-4-carbon`                      | Ultra       | Long-horizon agentic reasoning (frontier)      | **~20k+ chars** |
| `carbon`, `gemini-carbon`              | Ultra       | Aliases for gemini-4-carbon                    | **~20k+ chars** |
| `gemini-4-neon`                        | Pro / Ultra | Frontier reasoning and complex coding          | **~20k+ chars** |
| `neon`, `gemini-neon`                  | Pro / Ultra | Aliases for gemini-4-neon                      | **~20k+ chars** |
| `gemini-4-argon`                       | Pro         | Efficient frontier reasoning for complex tasks | **~20k+ chars** |
| `argon`, `gemini-4`                    | Pro         | Aliases for gemini-4-argon                     | **~20k+ chars** |
| `gemini-helium`                        | Free        | Everyday help and agentic workflows            | ~12k chars      |
| `helium`                               | Free        | Alias for gemini-helium                        | ~12k chars      |
| `gemini-4-hydrogen`, `hydrogen`        | Free        | Legacy names for gemini-helium                 | ~12k chars      |
| `gemini-3.8-flash`, `gemini-3.7-flash` | Free        | Legacy everyday slots (now serve Helium)       | ~12k chars      |
| `gemini-3.6-flash`                     | Free        | Default fallback model (served by Helium)      | ~12k chars      |
| `gemini-3.5-flash`                     | Free        | Alias for gemini-3.6-flash                     | ~12k chars      |
| `gemini-3.1-pro`                       | Pro         | Legacy Pro slot (now serves Neon on Pro)       | ~12k chars      |
| `gemini-3.5-flash-thinking`            | Free        | Extended thinking, longest output              | **~20k chars**  |
| `gemini-3.5-flash-thinking-lite`       | Free        | Adaptive thinking depth                        | ~15k chars      |
| `gemini-auto`                          | Free        | Auto model selection                           | varies          |
| `gemini-flash-lite`                    | Free        | Fastest answers, lightweight                   | ~10k chars      |

Models discovered from your account roster at startup (for example new Gemini variants not listed above) are registered automatically and appear in `/v1/models`; see [Dynamic Model Registration](#dynamic-model-registration).

Gemini 4 models are routed through the web app's tier slots: Helium (formerly Hydrogen) maps to the everyday/fast slot, Neon to the Pro slot, and Carbon to the top-tier slot. On accounts without the required subscription the upstream may route a request to the next model available on that slot (for example the Carbon ticket resolves to Auto on non-Ultra accounts). Signed-in Neon and Carbon requests carry the anti-hang payload slot (`inner[49]`) so they no longer stall until the request timeout. The value defaults to `40`, which personal accounts need (with `0` upstream silently answers with 3.5 Flash-Lite), and retries once with `no_hang_slot_fallback` (`0`, for Workspace accounts) when upstream rejects it with `BardErrorInfo 1061`. If a named model is still answered by Flash-Lite, the request fails and moves to the next account. Because upstream only honors the slot on temporary-chat requests, Neon, Carbon, and `gemini-3.1-pro` requests are always sent as temporary chats and are not saved to Gemini history.

### Thinking Depth

Append `@think=N` to any model name to control reasoning logic (corresponds to the web UI Thinking level submenu):

```text
gemini-4-argon@think=0              # High (deepest reasoning, default for thinking models)
gemini-4-argon@think=2              # Medium
gemini-4-argon@think=4              # Low (default for standard models)
```

`reasoning_effort` in `/v1/chat/completions` and `reasoning.effort` in `/v1/responses` set the same level: `low` and below is Low, `medium` is Medium, `high` and above is High. An `@think` suffix wins over both.

### Model Inspection Headers

Every API response (both JSON and streaming SSE) includes HTTP response headers indicating actual model routing:
- `X-Resolved-Model`: The backend model identifier actually routed to (e.g. `gemini-4-neon`).
- `X-Model-Fallback: true`: Included whenever an unmapped model was requested and fell back to the default model.

## Advanced Features (Go Exclusive)

### 1. Dynamic Model Discovery & Upstream Routing Headers

When authenticated with account cookies, the proxy dynamically queries Gemini's `otAQ7b` RPC during startup to discover available models and account tier capacity. It attaches the required upstream routing headers (`x-goog-ext-525001261-jspb`) matching web application behavior, allowing the Gemini 4 family and legacy tier slots to route properly.

#### Dynamic Model Registration

Discovered models are also registered automatically as API model names derived from their upstream label: a roster entry displayed as `4 Hydrogen` becomes `gemini-4-hydrogen` (also callable as `4-hydrogen`), while newer descriptive rosters fall back to the category label, so `Helium` becomes `gemini-helium`. Once a roster is known, `/v1/models` and `/v1beta/models` list only the models it offers, each once; every name in the table above still works in requests. Discovered names are usable in requests without code changes, so newly rolled-out variants work as soon as they appear in your account roster.

- Static entries (the table above) always take precedence over discovered entries with the same name.
- If the upstream routing ticket for a static model rotates, the roster entry with the same display label is used for the routing header automatically.
- Discovery requires cookies; anonymous setups only see the static model list.
- `@think=N` works on discovered models, but only the standard thinking depths map onto the upstream header; higher tiers such as `xhigh` are not synthesized.
- Requesting a model that is neither static nor present in the roster falls back to the default model with `X-Model-Fallback: true`.

### 2. Vision / Multimodal Uploads

Unlike the Python version which ignores images, this Go port actively intercepts `image_url` payloads (both base64 encoded and external HTTP URLs).
It initiates a background Scotty Resumable Upload session, converts the base64 image into Google internal WIZ blobs, and passes the WIZ image references directly to Gemini.
Just send OpenAI standard multimodal payloads and it will work!

### 3. TLS Impersonation (Bypass WAF)

If you run this tool in datacenters (like AWS/DigitalOcean) where Google blocks the IP with a 403 Forbidden, you can impersonate a real browser's TLS signature:

```bash
./gemini-web2api --impersonate chrome_120
```

Or in `config.json`: `"impersonate": "chrome_120"`. Supported profiles include `chrome_112` to `chrome_130`, `edge`, and `safari`.

### 4. Stateful Sessions

With cookies and `session_enabled: true`, the proxy keeps Gemini Web thread state (`cid`/`rid`/`rcid`) across turns and sends only new messages. Oversized conversations are compressed once usage passes `compress_threshold_ratio * max_context_tokens`, and the session rolls over to a fresh thread with a summary near `session_rollover_ratio * max_context_tokens` or after an upstream context error.

- Send `X-Session-Id` (or `X-Conversation-Id`) to pin a conversation. The header is limited to 128 characters.
- Responses expose `X-Gemini-Session-Id`, `X-Gemini-Session-Rollover`, and `X-Gemini-Context-Compressed`.
- Automatic matching needs a caller credential (`Authorization`, `x-api-key`, `x-goog-api-key`, or `?key=`), and the key is scoped to that credential so separate callers never share a thread. Requests without a credential stay stateless.
- Tune behavior with `max_context_tokens`, `keep_recent_messages`, `session_rollover_ratio`, `compress_threshold_ratio`, `session_ttl_sec`, and `max_sessions`.

### 5. Multi-Account Pool & Easy Account Management

Run a pool of multiple Gemini accounts with per-account `auth_user` and `proxy` settings, automatic failover with exponential cooldown on upstream errors (`429`, `302`, `401/403`, `5xx`) and rejections (`BardErrorInfo`), and session affinity (stateful conversations stay pinned to their account and roll over cleanly if that account is disabled or cooled down).

Existing single-account `cookie.json` and anonymous setups continue to work unchanged.

#### Web Admin UI (`/admin`)

Enable the embedded single-binary Admin UI to add, drag-and-drop import, test, enable/disable, or rotate cookies without restarting the server:

```bash
# Localhost-only (127.0.0.1 / ::1)
./gemini-web2api --admin

# Remote access protected by a token (also accepts GEMINI_WEB2API_ADMIN_TOKEN)
./gemini-web2api --admin-token "your-secret-admin-token"
```

Open `http://localhost:8081/admin`. Stored accounts are saved atomically to `accounts.json` (`0600` permissions) and raw cookie values are never returned by read endpoints.

Loopback-only mode reads `r.RemoteAddr`, so it cannot see the real client when a reverse proxy forwards to the same host: every request then looks local and the admin API answers without a token. Set `admin_token` (or `GEMINI_WEB2API_ADMIN_TOKEN`) whenever a proxy sits in front of the service.

#### CLI Subcommands

```bash
# Add an account from a Cookie-Editor export or raw Cookie header
./gemini-web2api accounts add --label main-pro --cookie-file ./cookie.json --auth-user 0

# Import a folder of *.json cookie files at once (labels derived from filenames)
./gemini-web2api accounts import ./cookies/

# List, test, toggle, or remove accounts
./gemini-web2api accounts list
./gemini-web2api accounts test
./gemini-web2api accounts disable main-pro
./gemini-web2api accounts enable main-pro
./gemini-web2api accounts remove main-pro
```

#### Admin REST API

When admin is enabled, these endpoints accept `Authorization: Bearer <admin_token>` or `X-Admin-Token: <admin_token>` (or loopback requests when `admin_token` is empty):

- `GET /admin/api/pool`, `PUT /admin/api/pool` (`strategy`: `round_robin`, `least_used`, `failover`, `most_headroom`). `most_headroom` reads each account's five-hour and weekly limits from its usage page and picks the one with the most left.
- `GET /admin/api/accounts`, `POST /admin/api/accounts`
- `PUT|PATCH /admin/api/accounts/{id}`, `DELETE /admin/api/accounts/{id}`
- `POST /admin/api/accounts/{id}/test`, `POST /admin/api/accounts/{id}/reset`
- `POST /admin/api/cookies/sync` — upsert an account by `label` (`{"label":"...","cookie":"...","auth_user":"0"}`) for automated browser cookie refresh scripts.

## Optional: Cookie for Pro / Ultra Models

Anonymous access covers the free-tier slots (`gemini-helium` and legacy Flash/Lite), which currently resolve to Gemini Helium. `gemini-4-argon` requires **Google AI Pro**, `gemini-4-neon` requires **Pro / Ultra**, and `gemini-4-carbon` requires **Ultra**. Without an entitled cookie, requests still succeed but each tier slot resolves to the best model available on the account.

```bash
./gemini-web2api --cookie-file gemini-auth.json
```

When `cookie_file` is unset, the server looks for `./cookie.json` first, then `~/.config/gemini-web2api/cookie.json`.

### How to get cookies

1. Open Chrome, go to [gemini.google.com](https://gemini.google.com) and sign in (an **AI Pro / Ultra** subscription is only required for Pro/Ultra-tier models)
2. Open DevTools (F12) → Application → Cookies → `https://gemini.google.com`
3. Copy these cookie values: `SID`, `HSID`, `SSID`, `APISID`, `SAPISID`, `__Secure-1PSID`
4. Create `cookie.txt` in this format:

```text
SID=your_sid; HSID=your_hsid; SSID=your_ssid; APISID=your_apisid; SAPISID=your_sapisid; __Secure-1PSID=your_1psid
```

5. Or export the cookies as a JSON array with a browser extension such as Cookie-Editor and save the file as `cookie.json`. The server keeps Google-domain entries only. A template is available in `cookie.example.json`.

The single-object JSON format still works if you prefer to set `SAPISID` explicitly:

```json
{ "cookie": "SID=xxx; HSID=xxx; ...", "sapisid": "your_sapisid_value" }
```

**Alternative (browser extension)**: Use any "Export Cookies" extension to export cookies for `gemini.google.com` in Netscape format, then convert to the single-line format above.

### Authenticated account path and XSRF token

With cookies configured, the server fetches the current `bl` and the `SNlM0e` XSRF token from the signed-in `/app` page, and refreshes them once after an upstream HTTP 400 or 405. Explicit values in `config.json` are used as the starting point.

If the signed-in Gemini page URL contains an account index, such as:

```text
https://gemini.google.com/u/1/app/...
```

set `auth_user` to that index. To pin the token yourself, copy `SNlM0e` from the rendered page source and set it as `xsrf_token`; the server sends it as the `at` form field.

Example:

```json
{
  "cookie_file": "./cookie.json",
  "auth_user": "1",
  "xsrf_token": "AOOh0P...",
  "gemini_bl": "boq_assistant-bard-web-server_YYYYMMDD.xx_p0"
}
```

`cookie_file` is optional when `cookie.json` is auto-detected; `xsrf_token` and `gemini_bl` are optional because they are discovered from the page. If authenticated requests keep returning HTTP 400 with an `xsrf` error, refresh Gemini Web, update `xsrf_token` manually, and make sure `auth_user` matches the `/u/<index>/` part of the browser URL.

Model availability follows your account tier. A free account cookie authenticates normally, but the Pro/Ultra slots resolve to free-tier models (for example the everyday slot serves Gemini Helium).

## Configuration

Create `config.json` in the same directory:

```json
{
  "port": 8081,
  "host": "0.0.0.0",
  "retry_attempts": 3,
  "retry_delay_sec": 2,
  "request_timeout_sec": 180,
  "gemini_bl": "boq_gemini-web-uiserver_20261120.09_p0",
  "auth_user": null,
  "xsrf_token": null,
  "api_keys": ["sk-your-key"],
  "cookie_file": null,
  "proxy": null,
  "impersonate": null,
  "log_requests": true,
  "temporary_chats": false,
  "no_hang_slot": 40,
  "no_hang_slot_fallback": 0,
  "session_enabled": true,
  "max_context_tokens": 1000000,
  "session_rollover_ratio": 0.85,
  "compress_threshold_ratio": 0.60,
  "keep_recent_messages": 6,
  "session_ttl_sec": 3600,
  "max_sessions": 1024
}
```

When `api_keys` is empty `[]`, authentication is disabled. When keys are set, `/v1/*` endpoints require `Authorization: Bearer <key>` (or `x-api-key`).

When `session_enabled` is `true` and cookies are loaded, the proxy continues Gemini Web threads (`cid`/`rid`/`rcid`), compresses older/large turns past `compress_threshold_ratio`, and rolls over to a fresh session with a compressed summary past `session_rollover_ratio` (or reactively on upstream context errors). Browser-exported cookie arrays (`cookie.json`, see `cookie.example.json`) are supported and auto-detected when present.

## Proxy

If you cannot access `gemini.google.com` directly, configure a proxy:

**Method 1: CLI argument**

```bash
# Linux / macOS
./gemini-web2api --proxy http://127.0.0.1:7890

# Windows (PowerShell)
.\gemini-web2api.exe --proxy http://127.0.0.1:7890
```

**Method 2: config.json**

```json
{ "proxy": "http://127.0.0.1:7890" }
```

**Method 3: Environment variable**

```bash
# Linux / macOS (bash)
export HTTPS_PROXY=http://127.0.0.1:7890
./gemini-web2api

# Windows (PowerShell)
$env:HTTPS_PROXY="http://127.0.0.1:7890"
.\gemini-web2api.exe

# Windows (Command Prompt)
set HTTPS_PROXY=http://127.0.0.1:7890
gemini-web2api.exe
```

## Limitations

- **Tier-dependent routing**: The Gemini web app exposes models through tier slots rather than a direct model switch. Without an entitled cookie, Pro/Ultra model names resolve to the best model available on the same slot.
- **Session continuity & token estimates**: With cookies and `session_enabled: true`, multi-turn context uses Gemini Web threads (`cid`/`rid`/`rcid`) with automatic context compression and rollover; anonymous setups remain single-turn. Token counts in `usage` and `/v1/messages/count_tokens` are character-based estimates (`len / 4`).
- **Rate limits**: Google may throttle high-frequency requests. The server retries automatically but sustained heavy use may be blocked.

## License

MIT License.
