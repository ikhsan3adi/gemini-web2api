# gemini-web2api

[English](README.md) | [中文文档](README.zh-CN.md)

[![CI](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml/badge.svg)](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml)

Go proxy that turns the Gemini web interface into OpenAI-compatible, Anthropic Messages and Google native APIs. Single static binary, no database.

This is a Go rewrite of the original [Python gemini-web2api](https://github.com/Sophomoresty/gemini-web2api). It adds a multi-account pool, optional TLS impersonation, and a built-in admin UI.

## Key Features

- OpenAI-compatible `/v1/chat/completions`, `/v1/models` and `/v1/responses` (Codex CLI).
- Anthropic-compatible `/v1/messages` and `/v1/messages/count_tokens` with SSE streaming (Claude Code).
- Google-native `/v1beta/models` with `generateContent` and `streamGenerateContent` (Gemini CLI).
- Multi-account pool with per-account cookies, proxies and `auth_user`, failover with cooldown, a `/admin` web UI, a REST admin API and `accounts` CLI subcommands.
- Stateful sessions that continue Gemini web threads, with context compression and rollover, on the OpenAI and Anthropic APIs.
- Images, audio and files as base64 data URLs or remote URLs.
- Optional TLS impersonation of Chrome, Firefox or Safari.
- Function calling, [emulated through the prompt](#tool-calling-is-emulated).
- Gemini Helium, Neon, Carbon and Argon, plus older model names. Models on your account roster are registered at startup.
- Thinking depth through an `@think=N` suffix (0 is deepest, 4 is shallowest) or `reasoning_effort`.
- Optional API keys: an empty `api_keys` list means no authentication.

## Endpoints

| Method | Path                                           | Notes                                |
| ------ | ---------------------------------------------- | ------------------------------------ |
| GET    | `/`                                            | Health check, version and model list |
| GET    | `/v1/models`                                   | OpenAI model list                    |
| POST   | `/v1/chat/completions`                         | OpenAI chat, JSON or SSE             |
| POST   | `/v1/responses`                                | OpenAI Responses API (Codex CLI)     |
| POST   | `/v1/messages`                                 | Anthropic Messages                   |
| POST   | `/v1/messages/count_tokens`                    | Character-based token estimate       |
| GET    | `/v1beta/models`                               | Google model list                    |
| POST   | `/v1beta/models/{model}:generateContent`       | Google non-streaming                 |
| POST   | `/v1beta/models/{model}:streamGenerateContent` | Google SSE                           |

`GET /` answers `{"status":"ok","version":"...","models":[...]}` and needs no API key. Every path under `/v1`, including `/v1beta`, requires a key when `api_keys` is set.

## Quick Start

### 1. Download a release binary

Releases ship for Linux, macOS and Windows on `amd64` and `arm64`, as `.tar.gz` archives (`.zip` on Windows). Extract the archive, then run the binary:

```bash
tar -xzf gemini-web2api_<version>_linux_amd64.tar.gz
chmod +x gemini-web2api
./gemini-web2api --port 8081
```

**Windows (PowerShell):**

```powershell
Expand-Archive gemini-web2api_<version>_windows_amd64.zip -DestinationPath .
.\gemini-web2api.exe --port 8081
```

#### Updates

`gemini-web2api -update` installs the latest release over the binary and exits. With `"auto_update": true` the running server does the same every 6 hours and restarts once no request is running. The archive is checked against the release's `checksums.txt`, and the new binary has to start before it replaces the old one, which stays beside it as `.old`. On Windows, a new version that does not come up is rolled back.

Pre-releases are never installed, and a build without a version (`dev`) does not update itself. In Docker, pull a new image instead.

### 2. Install with the Go toolchain

Requires Go 1.26 or newer:

```bash
go install github.com/ikhsan3adi/gemini-web2api@latest
gemini-web2api --port 8081
```

The binary lands in `$GOPATH/bin` (`%USERPROFILE%\go\bin` on Windows).

### 3. Build from source

```bash
git clone https://github.com/ikhsan3adi/gemini-web2api.git
cd gemini-web2api
CGO_ENABLED=0 go build -o gemini-web2api .
./gemini-web2api --port 8081
```

### 4. Docker

```bash
cp config.example.json config.json
# change api_keys in config.json first: the example value is public
docker run -d --name gemini-web2api -p 8081:8081 \
  -v ./config.json:/app/config.json \
  -v gemini-data:/app/data \
  ghcr.io/ikhsan3adi/gemini-web2api:latest
```

The image is `FROM scratch`, so `config.json` and `cookie.json` must be mounted at `/app`. Mount a directory and point `accounts_file` at it (for example `/app/data/accounts.json`) if you want accounts to survive `docker rm`. The published image is built for one platform only, see [Docker image is single-platform](#7-docker-image-is-single-platform).

`docker-compose.yml` in the repository builds the image locally and mounts `config.json` and `cookie.json`.

### 5. Run in the background

The binary detaches itself, so no terminal, systemd unit or `nohup` is needed:

```bash
./gemini-web2api --port 8081 --background   # or -d
./gemini-web2api --status
./gemini-web2api --stop
```

It waits for the child to bind its port before reporting success, so a busy port exits non-zero instead of leaving a dead daemon. A config file that fails to parse does not: the server starts with defaults and only logs a warning (see [problem 1](#1-a-typo-in-configjson-starts-the-server-without-an-api-key)). Logs go to `~/.config/gemini-web2api/gemini-web2api.log` and the pid file to `~/.config/gemini-web2api/gemini-web2api.pid`; both move with `GEMINI_WEB2API_STATE_DIR` or `--log-file` / `--pid-file`. A stale pid file left by a crash reports `Not running` and is cleaned up. Background mode is not available on Windows.

## Client Configuration

The examples use the model `gemini-helium` and the key `sk-your-key`. Replace the key with one of your `api_keys`.

| Client                                     | API                    | Tested version |
| ------------------------------------------ | ---------------------- | -------------- |
| Claude Code                                | `/v1/messages`         | 2.1.354        |
| Codex CLI                                  | `/v1/responses`        | 0.180.0        |
| Gemini CLI                                 | `/v1beta`              | 0.74.1         |
| OpenCode                                   | `/v1/chat/completions` | 2.6.7          |
| Cline, Kilo Code, Aider, Zed, Hermes Agent | `/v1/chat/completions` | not tested     |
| Antigravity CLI                            | `/v1beta`              | not tested     |

A tested version passed one task on 27 December 2026, without cookies, on `gemini-helium`: the agent read a file with its own tool and reported what was in it. Longer sessions and signed-in accounts were not tested. Every agent depends on [emulated tool calling](#tool-calling-is-emulated).

### Any OpenAI client (Cherry Studio, ChatBox, and others)

| Field    | Value                                                      |
| -------- | ---------------------------------------------------------- |
| Base URL | `http://localhost:8081/v1`                                 |
| API key  | any value from `api_keys`; anything when the list is empty |
| Model    | `gemini-helium`, or any name from `/v1/models`             |

### curl

```bash
curl http://localhost:8081/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-your-key" \
  -d '{"model":"gemini-helium","messages":[{"role":"user","content":"Hello!"}]}'
```

```powershell
curl.exe --% http://127.0.0.1:8081/v1/chat/completions -H "Content-Type: application/json" -H "Authorization: Bearer sk-your-key" -d "{\"model\":\"gemini-helium\",\"messages\":[{\"role\":\"user\",\"content\":\"Hello!\"}]}"
```

On Windows PowerShell use `curl.exe` with `--%`, otherwise PowerShell rewrites the JSON quoting.

### OpenAI Python SDK

```python
from openai import OpenAI
client = OpenAI(base_url="http://localhost:8081/v1", api_key="sk-your-key")
resp = client.chat.completions.create(
    model="gemini-helium",
    messages=[{"role": "user", "content": "Explain quantum computing"}]
)
print(resp.choices[0].message.content)
```

### Claude Code (Anthropic Messages API)

```bash
export ANTHROPIC_BASE_URL=http://localhost:8081
export ANTHROPIC_API_KEY=sk-your-key
export ANTHROPIC_MODEL=gemini-helium
export ANTHROPIC_DEFAULT_HAIKU_MODEL=gemini-helium   # background tasks
claude
```

Claude Code says it does not recognize `gemini-helium`. Requests still work.

`POST /v1/messages` serves both non-streaming JSON and SSE (`message_start`, `content_block_*`, `message_delta`, `message_stop`). `POST /v1/messages/count_tokens` estimates tokens as `len(prompt) / 4`.

With cookies and `session_enabled` (on by default), multi-turn Claude Code requests continue the same Gemini thread. See [Stateful Sessions](#4-stateful-sessions).

When `stream: true` is sent with tools enabled (`tool_choice != "none"`), the server buffers the upstream answer to parse tool calls, then emits the Anthropic events. Only tool-free streams are forwarded live.

### Codex CLI (Responses API)

Codex CLI talks to `/v1/responses`. Add a provider to `~/.codex/config.toml`:

```toml
model = "gemini-helium"
model_provider = "gemini-web2api"

[model_providers.gemini-web2api]
name = "gemini-web2api"
base_url = "http://localhost:8081/v1"
env_key = "GEMINI_WEB2API_KEY"
wire_api = "responses"
```

```bash
export GEMINI_WEB2API_KEY=sk-your-key
codex
```

`env_key` names the environment variable Codex reads for the API key, so its name is yours to choose. Set `base_url` to the host where the proxy runs when Codex is not on the same machine.

Codex warns that it has no metadata for `gemini-helium`. Its shell tool works. Web search, sub-agents and custom (freeform) tools do not, because the proxy handles function tools only.

### Gemini CLI (Google native API)

Since 18 June 2026, Gemini CLI no longer serves free, Google AI Pro or Ultra sign-ins. API key mode still works, and this proxy uses that mode. Select it in `~/.gemini/settings.json` (add the entry if the file already exists):

```json
{ "security": { "auth": { "selectedType": "gemini-api-key" } } }
```

```bash
export GEMINI_API_KEY=sk-your-key   # any value if api_keys is empty
export GOOGLE_GEMINI_BASE_URL=http://localhost:8081
gemini -m gemini-helium
```

Without that setting, a headless run stops with `Invalid auth method selected.` A headless run in a directory you have not trusted also needs `--skip-trust`.

### Antigravity CLI

Antigravity CLI is Google's successor to Gemini CLI. Following [its documentation](https://antigravity.google/docs/install/), add `"modelProvider": "gemini"` to `~/.gemini/antigravity-cli/settings.json`, then:

```bash
export GEMINI_API_KEY=sk-your-key
export GOOGLE_GEMINI_BASE_URL=http://localhost:8081
agy
```

Gemini CLI and Antigravity CLI use `/v1beta`, which has two gaps. It reads tool arguments from `parameters` only, while Gemini CLI sends `parametersJsonSchema`, so the model sees each tool's name and description without its argument schema. `countTokens` is not implemented and returns `404`.

### OpenCode

Add the provider to `~/.config/opencode/opencode.jsonc`. This is the OpenCode 2.x format; 1.x uses different keys.

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "gemini-web2api": {
      "name": "gemini-web2api",
      "env": ["GEMINI_WEB2API_KEY"],
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": "http://localhost:8081/v1" },
      "models": { "gemini-helium": { "name": "Gemini Helium" } }
    }
  }
}
```

```bash
export GEMINI_WEB2API_KEY=sk-your-key
opencode run -m gemini-web2api/gemini-helium "Summarize README.md"
```

### Other agents (not tested)

These settings follow each project's documentation.

Cline: set API Provider to `OpenAI Compatible`, Base URL to `http://localhost:8081/v1`, then fill in API Key and the model ID `gemini-helium`.

Kilo Code: open Settings, then Providers, then Custom provider. Set Provider API to `OpenAI Compatible` and Base URL to `http://localhost:8081/v1`, then add the API key and model.

Aider:

```bash
export OPENAI_API_BASE=http://localhost:8081/v1
export OPENAI_API_KEY=sk-your-key
aider --model openai/gemini-helium
```

Zed reads the key from `GEMINI_WEB2API_API_KEY`, or you can enter it in the provider settings. In `settings.json`:

```json
{
  "language_models": {
    "openai_compatible": {
      "gemini-web2api": {
        "api_url": "http://localhost:8081/v1",
        "available_models": [
          { "name": "gemini-helium", "display_name": "Gemini Helium", "max_tokens": 128000 }
        ]
      }
    }
  }
}
```

Hermes Agent: run `hermes model`, choose the custom endpoint option, then enter the base URL, key and model.

Cursor has no setup here. Community reports say Cursor sends custom endpoint requests from its own servers, so a `localhost` base URL does not work.

### Ignored request fields

Only a small part of each request schema is read. Everything else is parsed and dropped, because the proxy builds a web prompt instead of calling a model API:

- OpenAI chat: `model`, `messages`, `stream`, `tools`, `tool_choice`, `reasoning_effort`.
- OpenAI Responses: `model`, `input`, `instructions`, `tools`, `tool_choice`, `stream`, `reasoning.effort`.
- Anthropic: `model`, `messages`, `system`, `max_tokens` (accepted, not used), `stream`, `tools`, `tool_choice`.
- Google: `contents`, `tools`, `toolConfig`, `systemInstruction`.

Ignored fields include `temperature`, `top_p`, `top_k`, `stop`, `seed`, `n`, `presence_penalty`, `frequency_penalty`, `max_tokens`, `max_completion_tokens`, `response_format`, `logprobs`, `parallel_tool_calls` and `generationConfig`. Asking for JSON mode or a token limit has no effect. Put formatting instructions in the prompt instead.

### Tool calling is emulated

Gemini's web endpoint has no tool protocol. The proxy appends a tool description and a `tool_call` block format to the prompt, then parses fenced blocks, plain JSON objects or arrays out of the answer. Consequences:

- The model can answer in prose instead of calling a tool, and the proxy may retry with a corrective prompt (extra upstream calls). In tests with a short prompt and one tool, `gemini-helium` without cookies often replied that it has no such tool. The agents' longer prompts did get tool calls.
- Gemini may answer with its own abilities, such as a weather lookup, instead of calling your tool.
- `tool_choice: "none"` turns tool parsing off. `"required"` and a named tool are only requested in the prompt, so the model can ignore them.
- Tool arguments are whatever the model emitted; malformed JSON is dropped rather than fixed.

## Available Models

| Model             | Also accepted             | Tier        | Description                          |
| ----------------- | ------------------------- | ----------- | ------------------------------------ |
| `gemini-4-carbon` | `carbon`, `gemini-carbon` | Ultra       | Long-horizon agentic reasoning       |
| `gemini-4-neon`   | `neon`, `gemini-neon`     | Pro / Ultra | Deeper analysis and coding           |
| `gemini-4-argon`  | `argon`, `gemini-4`       | Pro         | Frontier reasoning for complex tasks |
| `gemini-helium`   | `helium`                  | Free        | Everyday help and agentic workflows  |

Older names still resolve. `gemini-3.8-flash`, `gemini-3.7-flash`, `gemini-3.6-flash`, `gemini-3.5-flash`, `gemini-4-hydrogen` and `hydrogen` route to Helium.

`gemini-3.1-pro`, `gemini-3.1-pro-enhanced`, `gemini-3.5-flash-thinking`, `gemini-3.5-flash-thinking-lite`, `gemini-auto` and `gemini-flash-lite` are also listed. The proxy sends them without the header the web app uses to pick a model, so Gemini may answer with a different one.

`default_model` ships as `gemini-3.6-flash`. Models discovered from your account roster are registered automatically and appear in `/v1/models`; see [Dynamic Model Registration](#dynamic-model-registration).

Gemini 4 names map onto the web app's tier slots: Helium is the everyday slot, Neon the Pro slot, Carbon the top slot. On an account without the matching subscription, Gemini serves another model on that slot (Carbon can come back as Auto). Signed-in requests to these slots send `no_hang_slot` (default `40`) so they do not stall until the request timeout. Gemini only honors that value on temporary chats, so **every signed-in request to Helium (the default model), Neon, Argon, Carbon or 3.1 Pro is sent as a temporary chat and is not saved to Gemini history.** Set `temporary_chats: true` to send all requests that way.

The value `40` fits personal accounts. Workspace accounts reject it with `BardErrorInfo 1061` and the request is retried once with `no_hang_slot_fallback` (`0`). If a named model is answered by Flash-Lite, the request fails and moves to the next account.

### Thinking Depth

Append `@think=N` to any model name (this is the web UI Thinking submenu):

```text
gemini-4-argon@think=0              # High (deepest)
gemini-4-argon@think=2              # Medium
gemini-4-argon@think=4              # Low
```

`reasoning_effort` in `/v1/chat/completions` and `reasoning.effort` in `/v1/responses` set the same level: `low` and below is Low, `medium` is Medium, `high` and above is High. An `@think` suffix wins over both.

### Model Inspection Headers

Generation responses, JSON and SSE, carry:

- `X-Resolved-Model`: the model name the proxy resolved your request to. It does not confirm which model Gemini used.
- `X-Model-Fallback: true`: set when the requested name is unknown and the default model was used instead.

## Advanced Features

### 1. Dynamic Model Discovery & Upstream Routing Headers

With cookies, the proxy asks Gemini at startup for the account's model list and tier capacity, and sends the same routing header as the web app, so the Gemini 4 names reach the right model.

#### Dynamic Model Registration

Roster entries become API model names: `4 Hydrogen` becomes `gemini-4-hydrogen` (also callable as `4-hydrogen`), and newer descriptive rosters fall back to the category label, so `Helium` becomes `gemini-helium`. Once a roster is known, `/v1/models` and `/v1beta/models` list only the models it offers, each once; every name in the table above still works.

- Static entries take precedence over discovered entries with the same name.
- When Google changes a built-in model's routing ID, the roster entry with the same display name supplies the new one.
- Discovery needs cookies. Anonymous setups see the static list only.
- `@think=N` works on discovered models, but only the standard depths map onto the upstream header.
- A model that is neither static nor in the roster falls back to `default_model` with `X-Model-Fallback: true`.

### 2. Attachments and Vision

`image_url`, `input_image`, `input_audio`, `file` and similar parts are accepted, as base64 data URLs or remote `http`/`https` URLs, and uploaded to Gemini. A part that cannot be used fails the whole request instead of being silently dropped, so the model never answers about a file it did not receive.

### 3. TLS Impersonation

If Google answers `403` to your datacenter IP, you can present a browser TLS fingerprint:

```bash
./gemini-web2api --impersonate chrome_120
```

or `"impersonate": "chrome_120"` in `config.json`. Accepted names:

| Profile      | Profile       | Profile           |
| ------------ | ------------- | ----------------- |
| `chrome_120` | `firefox_120` | `safari_16_0`     |
| `chrome_124` | `firefox_123` | `safari_ios_17_0` |
| `chrome_131` | `firefox_147` |                   |
| `chrome_133` |               |                   |
| `chrome_144` |               |                   |
| `chrome_146` |               |                   |

Any other value silently falls back to `chrome_146`. Impersonation works together with a proxy set through `--proxy`, `proxy` or an account's `proxy`. It does not read `HTTPS_PROXY`.

### 4. Stateful Sessions

With cookies and `session_enabled` (on by default), the proxy keeps the Gemini thread state (`cid`/`rid`/`rcid`) across turns and sends only new messages. Oversized conversations are compressed once they pass `compress_threshold_ratio * max_context_tokens`, and the session rolls over to a fresh thread with a summary near `session_rollover_ratio * max_context_tokens` or after an upstream context error. State lives in memory and is lost on restart.

- Send `X-Session-Id` (or `X-Conversation-Id`) to pin a conversation. The value is limited to 128 characters.
- Responses expose `X-Gemini-Session-Id`, `X-Gemini-Session-Rollover` and `X-Gemini-Context-Compressed`.
- Automatic matching needs a caller credential (`Authorization`, `x-api-key`, `x-goog-api-key` or `?key=`), and sessions are scoped to that credential. Without one, only requests that send `X-Session-Id` are stateful.
- Tuning keys: `max_context_tokens`, `keep_recent_messages`, `session_rollover_ratio`, `compress_threshold_ratio`, `session_ttl_sec`, `max_sessions`.
- Sessions do not apply to `/v1beta`, which is always stateless.

### 5. Multi-Account Pool & Account Management

Run several Gemini accounts with their own `auth_user` and `proxy`, fail over on errors, and keep a conversation pinned to its account. A single `cookie.json` or an anonymous setup keeps working.

Cooldown depends on the error:

- `429`, `301`, `302`: exponential backoff from `account_cooldown_sec`, doubling per consecutive failure, capped at 10x the base (minimum 600 seconds).
- `401`, `403`: fixed 300 seconds (or the base, if larger).
- `5xx` and transport errors: linear, at most 5 steps.
- `BardErrorInfo` rejections and model downgrades: linear, capped like the exponential case.

#### Web Admin UI (`/admin`)

```bash
# Loopback only (127.0.0.1 / ::1)
./gemini-web2api --admin

# Token protected, required for remote access (also reads GEMINI_WEB2API_ADMIN_TOKEN)
./gemini-web2api --admin-token "your-secret-admin-token"
```

Open `http://localhost:8081/admin` to add, import, test, enable, disable or rotate accounts without a restart. Accounts are written atomically to `accounts.json` with `0600` permissions, and read endpoints never return raw cookies.

Loopback detection reads `r.RemoteAddr`. A reverse proxy on the same host connects from loopback, so every request it forwards counts as local. Set `admin_token` whenever a proxy sits in front of the service.

#### CLI subcommands

```bash
./gemini-web2api accounts add --label main-pro --cookie-file ./cookie.json --auth-user 0
./gemini-web2api accounts import ./cookies/
./gemini-web2api accounts list
./gemini-web2api accounts test
./gemini-web2api accounts disable main-pro
./gemini-web2api accounts enable main-pro
./gemini-web2api accounts remove main-pro
```

`accounts add` accepts `--cookie`, `--cookie-file` or `--stdin`. By default the cookie is copied into `accounts.json`; add `--keep-file-ref` to store the path instead. `accounts import` takes one file or a directory of `*.json` files and derives labels from file names. Each subcommand accepts `--config` and `--accounts-file`.

#### Admin REST API

These endpoints accept `Authorization: Bearer <admin_token>` or `X-Admin-Token: <admin_token>`, or loopback requests when `admin_token` is empty:

- `GET /admin/api/pool`, `PUT /admin/api/pool` (`strategy`: `round_robin`, `least_used`, `failover`, `most_headroom`). `most_headroom` reads each account's five-hour and weekly limits from its usage page and picks the one with the most left.
- `GET /admin/api/accounts`, `POST /admin/api/accounts`
- `PUT|PATCH /admin/api/accounts/{id}`, `DELETE /admin/api/accounts/{id}`
- `POST /admin/api/accounts/{id}/test`, `POST /admin/api/accounts/{id}/reset`
- `POST /admin/api/cookies/sync`, which upserts by label: `{"label":"...","cookie":"...","auth_user":"0"}`.

Accounts that come from `config.json` or `cookie_file` are read-only here and in the UI.

## Cookies for Pro / Ultra Models

Anonymous access covers the free slots (`gemini-helium` and the legacy Flash/Lite names), which resolve to Gemini Helium. `gemini-4-argon` needs **Google AI Pro**, `gemini-4-neon` needs **Pro or Ultra**, and `gemini-4-carbon` needs **Ultra**. Without an entitled cookie the request still succeeds, but each slot resolves to the best model that account can reach.

```bash
./gemini-web2api --cookie-file gemini-auth.json
```

`cookie.json` is auto-detected only as `./cookie.json` and then `~/.config/gemini-web2api/cookie.json`, and only when no account store exists and no `accounts` entries are configured. `cookie.txt` is never auto-detected: pass it with `--cookie-file`.

### How to get cookies

1. Open [gemini.google.com](https://gemini.google.com) in Chrome and sign in. A Pro or Ultra subscription is only needed for the paid tiers.
2. Open DevTools (F12), then Application, then Cookies for `https://gemini.google.com`.
3. Copy `SID`, `HSID`, `SSID`, `APISID`, `SAPISID` and `__Secure-1PSID`.
4. Write them as one line, for example to `cookie.txt`:

```text
SID=your_sid; HSID=your_hsid; SSID=your_ssid; APISID=your_apisid; SAPISID=your_sapisid; __Secure-1PSID=your_1psid
```

5. Or export a JSON array with an extension such as Cookie-Editor and save it as `cookie.json`. Only Google-domain entries are kept. A template is in `cookie.example.json`.

The single-object JSON form still works when you want to set `SAPISID` explicitly:

```json
{ "cookie": "SID=xxx; HSID=xxx; ...", "sapisid": "your_sapisid_value" }
```

### Authenticated account path and XSRF token

With cookies, the server fetches the current `bl` and the `SNlM0e` XSRF token from the signed-in `/app` page and refreshes them once after an upstream `400` or `405`. Values in `config.json` are the starting point.

If the signed-in page URL carries an account index, as in `https://gemini.google.com/u/1/app/...`, set `auth_user` to that index. To pin the token yourself, copy `SNlM0e` from the rendered page source into `xsrf_token`; it is sent as the `at` form field.

```json
{
  "cookie_file": "./cookie.json",
  "auth_user": "1",
  "xsrf_token": "AOOh0P...",
  "gemini_bl": "boq_assistant-bard-web-server_YYYYMMDD.xx_p0"
}
```

Both `xsrf_token` and `gemini_bl` are optional because they are discovered from the page. If authenticated requests keep failing with an XSRF error, reload Gemini Web, update `xsrf_token`, and confirm that `auth_user` matches the `/u/<index>/` part of the URL.

Model availability follows the account tier. A free cookie authenticates normally, but the paid slots resolve to free-tier models.

## Configuration

### Where each file is read from

| File              | Search order                                                                                                                                                                                     |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `config.json`     | `--config`, `GEMINI_WEB2API_CONFIG`, `./config.json`, `~/.config/gemini-web2api/config.json`                                                                                                     |
| `cookie.json`     | `--cookie-file`, `cookie_file`, `./cookie.json`, `~/.config/gemini-web2api/cookie.json` (only when no account store and no `accounts` entries)                                                   |
| `accounts.json`   | `--accounts-file`, `accounts_file`, `./accounts.json`, `~/.config/gemini-web2api/accounts.json`; created next to `config.json` (or in the state directory) when admin is enabled and none exists |
| pid and log files | `--pid-file` / `--log-file`, otherwise `GEMINI_WEB2API_STATE_DIR` (`~/.config/gemini-web2api`)                                                                                                   |

A command-line flag beats the config file, and the config file beats built-in defaults. `GEMINI_WEB2API_ADMIN_TOKEN` and `HTTPS_PROXY` apply only when the config file and flags leave `admin_token` or `proxy` empty.

A config file that fails to parse is only a warning: the server starts with defaults, which means no API keys and host `0.0.0.0`. See [problem 1](#1-a-typo-in-configjson-starts-the-server-without-an-api-key).

### Config keys

| Key                        | Default            | Meaning                                                   |
| -------------------------- | ------------------ | --------------------------------------------------------- |
| `port`                     | `8081`             | Listen port                                               |
| `host`                     | `0.0.0.0`          | Listen address                                            |
| `retry_attempts`           | `3`                | Upstream attempts per request                             |
| `retry_delay_sec`          | `2`                | Delay between attempts                                    |
| `request_timeout_sec`      | `180`              | Upstream request timeout                                  |
| `gemini_bl`                | build-time value   | Starting `bl` token, refreshed automatically              |
| `auth_user`                | `null`             | Google account index (`/u/<n>/`)                          |
| `xsrf_token`               | `null`             | Starting `SNlM0e` token                                   |
| `default_model`            | `gemini-3.6-flash` | Model used when the request names none, or an unknown one |
| `api_keys`                 | `[]`               | Accepted keys; empty disables auth on `/v1`               |
| `cookie_file`              | `null`             | Path to a cookie file                                     |
| `accounts_file`            | `null`             | Path to the account store                                 |
| `accounts`                 | `null`             | Inline account list (see below)                           |
| `account_strategy`         | `round_robin`      | `round_robin`, `least_used`, `failover`, `most_headroom`  |
| `account_cooldown_sec`     | `60`               | Base cooldown after a failure                             |
| `admin_enabled`            | `false`            | Serve `/admin`                                            |
| `admin_token`              | `""`               | Token for `/admin`; also enables the UI                   |
| `proxy`                    | `null`             | Upstream proxy URL                                        |
| `impersonate`              | `null`             | TLS profile name                                          |
| `log_requests`             | `true`             | Log each request                                          |
| `temporary_chats`          | `false`            | Send every request as a temporary chat                    |
| `no_hang_slot`             | `40`               | Anti-hang payload value for paid slots                    |
| `no_hang_slot_fallback`    | `0`                | Retry value for accounts that reject `40`                 |
| `session_enabled`          | `true`             | Enable stateful sessions                                  |
| `max_context_tokens`       | `1000000`          | Token budget used by compression and rollover             |
| `session_rollover_ratio`   | `0.85`             | Rollover threshold as a fraction of the budget            |
| `compress_threshold_ratio` | `0.60`             | Compression threshold; clamped below the rollover ratio   |
| `keep_recent_messages`     | `6`                | Recent messages kept verbatim when compressing            |
| `session_ttl_sec`          | `3600`             | Idle lifetime of a session                                |
| `max_sessions`             | `1024`             | Session count cap                                         |
| `auto_update`              | `false`            | Install new releases and restart by itself                |
| `update_repo`              | this repository    | GitHub repository releases are taken from                 |

`config.example.json` is a full example. Inline accounts look like this:

```json
{
  "accounts": [
    { "label": "main", "cookie_file": "./main.json", "auth_user": "0" },
    { "label": "pro", "cookie": "SID=...; HSID=...", "proxy": "http://10.0.0.2:3128" }
  ]
}
```

An account takes `cookie` or `cookie_file`, plus optional `label`, `id`, `auth_user`, `proxy`, `enabled` and `note`.

### Flags

| Flag                 | Meaning                                 |
| -------------------- | --------------------------------------- |
| `--port`             | Listen port                             |
| `--config`           | Config file path                        |
| `--cookie-file`      | Cookie file path                        |
| `--accounts-file`    | Account store path                      |
| `--account-strategy` | Selection strategy                      |
| `--admin`            | Enable `/admin` for loopback requests   |
| `--admin-token`      | Token for `/admin`; also enables the UI |
| `--proxy`            | Upstream proxy URL                      |
| `--impersonate`      | TLS profile name                        |
| `--background`, `-d` | Detach after the port is bound          |
| `--stop`             | Stop the detached process               |
| `--status`           | Report whether it is running            |
| `--pid-file`         | Pid file path                           |
| `--log-file`         | Log file path for background mode       |
| `--version`          | Print the version and exit              |

`--foreground` is internal and used by `--background`.

### Environment variables

| Variable                                | Effect                                                             |
| --------------------------------------- | ------------------------------------------------------------------ |
| `GEMINI_WEB2API_CONFIG`                 | Config file path                                                   |
| `GEMINI_WEB2API_ADMIN_TOKEN`            | Admin token; also enables `/admin`                                 |
| `GEMINI_WEB2API_STATE_DIR`              | Directory for the pid file, log file and default store paths       |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` | Upstream proxy, used only when `proxy` and `impersonate` are unset |

## Proxy

Three ways, in order of precedence:

```bash
./gemini-web2api --proxy http://127.0.0.1:7890
```

```json
{ "proxy": "http://127.0.0.1:7890" }
```

```bash
export HTTPS_PROXY=http://127.0.0.1:7890
./gemini-web2api
```

`http`, `https`, `socks5` and `socks5h` are accepted. Per-account proxies override the global one. With `impersonate` set, use `--proxy` or `proxy`, because `HTTPS_PROXY` is ignored.

## Known Problems and Workarounds

### 1. A typo in config.json starts the server without an API key

Two mistakes turn auth off. A `config.json` that fails to parse (a trailing comma, a wrong value type) logs `Warning: failed to load config from ...`, and the server starts with defaults: no `api_keys`, host `0.0.0.0`. A misspelled key, such as `api_key` for `api_keys`, is ignored with no warning at all. Either way, anyone who can reach the port can use your accounts.

Workaround: after changing the config, call `/v1/models` without a key. With auth on, the answer is `401`:

```bash
curl -i http://localhost:8081/v1/models
```

### 2. config.example.json ships a public API key

`config.example.json` contains `"api_keys": ["sk-gemini"]`, which is a published value. Change it before the server is reachable from anywhere else.

### 3. Attachment URLs can reach internal addresses

Remote `image_url`, `file` and audio URLs are fetched by the proxy. Only the URL scheme is checked (`http`/`https`); the host is not resolved or filtered, so a caller can point the proxy at a service on your network and read the response through the error message or the model's answer.

Workaround: do not expose the proxy to untrusted callers. Put it behind a key you control and a firewall, and keep the host on loopback when only local clients use it.

### 4. Adding one account silently stops cookie.json being used

The `cookie_file` fallback is only created when the pool is empty. As soon as `accounts.json` or `accounts` lists one account, `cookie.json` is ignored, with no warning.

Workaround: add that cookie as an account too (`accounts add --label default --cookie-file ./cookie.json`, or the same values as an `accounts` entry).

### 5. A running server does not see CLI account edits, and can overwrite them

The pool loads `accounts.json` at startup. `accounts` subcommands rewrite the file from a second process while the server runs. The server does not reload it, and its next write (any change made in `/admin`) saves its own in-memory list, dropping what the CLI added or removed.

Workaround: stop the server before `accounts` subcommands, or make account changes in `/admin` instead. Restart after any CLI change.

### 6. The strategy saved in accounts.json wins over the flag and config

If the store already has a valid `strategy`, it replaces `account_strategy` and `--account-strategy` at startup.

Workaround: change the strategy in `/admin` (or `PUT /admin/api/pool`), which updates the store and the running pool together.

### 7. Docker image is single-platform

The published GHCR image is built for one platform only, so `docker pull` on another architecture yields the wrong image or an exec format error (reported for `arm64` in issue #11).

Workaround: build it yourself for your platform:

```bash
docker buildx build --platform linux/arm64 -t gemini-web2api .
```

### 8. Docker: /admin needs a token, and accounts vanish on recreate

With `-p 8081:8081`, requests arrive from the Docker gateway address, not loopback, so `/admin` answers `admin requires admin_token for non-loopback access`. And `accounts.json` defaults to `/app` inside the container, which belongs to the container, so `docker rm` takes the accounts with it.

Workaround: start with `--admin-token` (or `GEMINI_WEB2API_ADMIN_TOKEN`), and mount a directory, then set `accounts_file` to a path in it:

```bash
docker run -d --name gemini-web2api -p 8081:8081 \
  -v ./config.json:/app/config.json \
  -v gemini-data:/app/data \
  -e GEMINI_WEB2API_ADMIN_TOKEN=your-secret-admin-token \
  ghcr.io/ikhsan3adi/gemini-web2api:latest
```

with `"accounts_file": "/app/data/accounts.json"` in `config.json`.

## Limitations

- The web app exposes models through tier slots, not a direct model switch. Without an entitled cookie, paid model names resolve to the best model on that slot.
- Sessions need cookies, and their state is lost on restart.
- `usage` and `count_tokens` are estimates (`len / 4`), not tokenizer counts.
- Google may throttle high-frequency requests. The server retries, but sustained heavy use can be blocked.

## License

MIT License.
