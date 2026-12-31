<!-- markdown-translator:2f28b06f0f7854664a295c8986b99901a9634e2ec5c4024d563a40a1cf486c74 -->
# gemini-web2api

[English](README.md) | [中文文档](README.zh-CN.md)

[![CI](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml/badge.svg)](https://github.com/ikhsan3adi/gemini-web2api/actions/workflows/ci.yml)

把 Gemini 网页版封装成 OpenAI 兼容、Anthropic Messages 和 Google 原生 API 的 Go 代理。单一静态二进制，无需数据库。

本仓库是原 [Python 版 gemini-web2api](https://github.com/Sophomoresty/gemini-web2api) 的 Go 重写，增加了多账号池、可选 TLS 指纹模拟和内置管理界面。

## 主要特性

- OpenAI 兼容的 `/v1/chat/completions`、`/v1/models` 和 `/v1/responses`（Codex CLI）。
- Anthropic 兼容的 `/v1/messages` 与 `/v1/messages/count_tokens`，支持 SSE 流式（Claude Code）。
- Google 原生的 `/v1beta/models`，支持 `generateContent` 与 `streamGenerateContent`（Gemini CLI）。
- 多账号池：每个账号独立的 cookie、代理和 `auth_user`，故障转移与冷却，`/admin` 网页界面，REST 管理接口，以及 `accounts` 命令行子命令。
- 有状态会话，延续 Gemini 网页线程，带上下文压缩和会话轮换（OpenAI 与 Anthropic 接口）。
- 图片、音频和文件，支持 base64 data URL 或远程 URL。
- 可选的 Chrome、Firefox、Safari TLS 指纹模拟。
- 函数调用，通过提示词模拟（见「工具调用是模拟的」）。
- Gemini Helium、Neon、Carbon、Argon，以及旧的模型名称。账号名册上的模型会在启动时自动注册。
- 思考深度：`@think=N` 后缀（0 最深，4 最浅）或 `reasoning_effort`。
- API 密钥可选：`api_keys` 为空时不做认证。

## 接口

| 方法 | 路径                                           | 说明                      |
| ---- | ---------------------------------------------- | ------------------------- |
| GET  | `/`                                            | 健康检查、版本与模型列表  |
| GET  | `/v1/models`                                   | OpenAI 模型列表           |
| POST | `/v1/chat/completions`                         | OpenAI 对话，JSON 或 SSE  |
| POST | `/v1/responses`                                | OpenAI Responses（Codex） |
| POST | `/v1/messages`                                 | Anthropic Messages        |
| POST | `/v1/messages/count_tokens`                    | 基于字符数的 token 估算   |
| GET  | `/v1beta/models`                               | Google 模型列表           |
| POST | `/v1beta/models/{model}:generateContent`       | Google 非流式             |
| POST | `/v1beta/models/{model}:streamGenerateContent` | Google SSE                |

`GET /` 返回 `{"status":"ok","version":"...","models":[...]}`，不需要密钥。配置了 `api_keys` 后，所有 `/v1` 开头的路径（包括 `/v1beta`）都需要密钥。

## 快速开始

### 1. 下载发行版二进制

发行包提供 Linux、macOS 和 Windows 的 `amd64`、`arm64` 版本，格式为 `.tar.gz`（Windows 为 `.zip`）。解压后运行：

```bash
tar -xzf gemini-web2api_<version>_linux_amd64.tar.gz
chmod +x gemini-web2api
./gemini-web2api --port 8081
```

**Windows（PowerShell）：**

```powershell
Expand-Archive gemini-web2api_<version>_windows_amd64.zip -DestinationPath .
.\gemini-web2api.exe --port 8081
```

#### 更新

`gemini-web2api -update` 会用最新发布版本替换当前二进制并退出。设置 `"auto_update": true` 后，运行中的服务每 6 小时检查一次，并在没有请求时重启。压缩包会与发布的 `checksums.txt` 核对，新二进制能够运行才会替换旧文件，旧文件保留为 `.old`。在 Windows 上，新版本无法启动时会自动回滚。

不会安装预发布版本；没有版本号的构建（`dev`）不会自动更新。Docker 环境请拉取新镜像。

### 2. 使用 Go 安装

需要 Go 1.26 或更新版本：

```bash
go install github.com/ikhsan3adi/gemini-web2api@latest
gemini-web2api --port 8081
```

二进制会安装到 `$GOPATH/bin`（Windows 为 `%USERPROFILE%\go\bin`）。

### 3. 从源码构建

```bash
git clone https://github.com/ikhsan3adi/gemini-web2api.git
cd gemini-web2api
CGO_ENABLED=0 go build -o gemini-web2api .
./gemini-web2api --port 8081
```

### 4. Docker

```bash
cp config.example.json config.json
# 先修改 config.json 里的 api_keys：示例值是公开的
docker run -d --name gemini-web2api -p 8081:8081 \
  -v ./config.json:/app/config.json \
  -v gemini-data:/app/data \
  ghcr.io/ikhsan3adi/gemini-web2api:latest
```

镜像是 `FROM scratch`，因此必须把 `config.json` 和 `cookie.json` 挂载到 `/app`。若希望账号在 `docker rm` 后仍然保留，请挂载目录并把 `accounts_file` 指向其中（例如 `/app/data/accounts.json`）。已发布的镜像只有单一平台，详见「已知问题」第 7 条。

仓库内的 `docker-compose.yml` 会本地构建镜像，并挂载 `config.json` 与 `cookie.json`。

### 5. 后台运行

二进制可以自行转入后台，不需要终端、systemd 或 `nohup`：

```bash
./gemini-web2api --port 8081 --background   # 或 -d
./gemini-web2api --status
./gemini-web2api --stop
```

启动时它会等待子进程绑定端口后才报告成功，所以端口占用会以非零退出码失败，而不会留下一个死掉的守护进程。配置文件解析失败则不会退出：服务器用默认值启动，只记录一条警告（见「已知问题」第 1 条）。日志默认写入 `~/.config/gemini-web2api/gemini-web2api.log`，pid 文件写入 `~/.config/gemini-web2api/gemini-web2api.pid`；可用 `GEMINI_WEB2API_STATE_DIR` 或 `--log-file` / `--pid-file` 改变位置。崩溃留下的过期 pid 文件会被报告为 `Not running` 并清理。Windows 不支持后台模式。

## 客户端配置

示例使用模型 `gemini-helium` 和密钥 `sk-your-key`，请把密钥换成你的 `api_keys` 之一。

| 客户端                                     | 接口                   | 测试版本 |
| ------------------------------------------ | ---------------------- | -------- |
| Claude Code                                | `/v1/messages`         | 2.1.354  |
| Codex CLI                                  | `/v1/responses`        | 0.180.0  |
| Gemini CLI                                 | `/v1beta`              | 0.74.1   |
| OpenCode                                   | `/v1/chat/completions` | 2.6.7    |
| Cline、Kilo Code、Aider、Zed、Hermes Agent | `/v1/chat/completions` | 未测试   |
| Antigravity CLI                            | `/v1beta`              | 未测试   |

标有版本号的客户端在 2026 年 12 月 27 日通过了一项任务（不带 cookie，模型 `gemini-helium`）：智能体用自己的工具读取文件并报告内容。长会话和已登录账号未测试。所有智能体都依赖模拟的工具调用（见「工具调用是模拟的」）。

### 任意 OpenAI 客户端（Cherry Studio、ChatBox 等）

| 字段     | 值                                            |
| -------- | --------------------------------------------- |
| Base URL | `http://localhost:8081/v1`                    |
| API Key  | `api_keys` 中的任意值；列表为空时随便填       |
| 模型     | `gemini-helium`，或 `/v1/models` 中的任意名称 |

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

在 Windows PowerShell 上请使用 `curl.exe` 加 `--%`，否则 PowerShell 会改写 JSON 引号。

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

### Claude Code（Anthropic Messages API）

```bash
export ANTHROPIC_BASE_URL=http://localhost:8081
export ANTHROPIC_API_KEY=sk-your-key
export ANTHROPIC_MODEL=gemini-helium
export ANTHROPIC_DEFAULT_HAIKU_MODEL=gemini-helium   # 后台任务
claude
```

Claude Code 会提示不认识 `gemini-helium`，请求仍然可用。

`POST /v1/messages` 同时支持非流式 JSON 和 SSE（`message_start`、`content_block_*`、`message_delta`、`message_stop`）。`POST /v1/messages/count_tokens` 按 `len(prompt) / 4` 估算 token。

配合 cookie 与 `session_enabled`（默认开启），多轮 Claude Code 请求会延续同一个 Gemini 线程，详见「有状态会话」。

当 `stream: true` 且启用了工具（`tool_choice != "none"`）时，服务器会先缓冲上游回复以解析工具调用，再发出 Anthropic 事件。只有不带工具的流式请求会实时转发。

### Codex CLI（Responses API）

Codex CLI 使用 `/v1/responses`。在 `~/.codex/config.toml` 中添加：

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

`env_key` 指定 Codex 从哪个环境变量读取密钥，变量名可以自定。当 Codex 不在同一台机器上时，把 `base_url` 改成代理所在的主机。

Codex 会警告没有 `gemini-helium` 的模型元数据。它的 shell 工具可用。网页搜索、子代理和自定义（freeform）工具不可用，因为代理只处理函数工具。

### Gemini CLI（Google 原生 API）

自 2026 年 6 月 18 日起，Gemini CLI 不再支持免费账号、Google AI Pro 和 Ultra 登录。API 密钥模式仍然可用，本代理使用的就是该模式。在 `~/.gemini/settings.json` 中选择它（文件已存在时添加该项）：

```json
{ "security": { "auth": { "selectedType": "gemini-api-key" } } }
```

```bash
export GEMINI_API_KEY=sk-your-key   # api_keys 为空时随便填
export GOOGLE_GEMINI_BASE_URL=http://localhost:8081
gemini -m gemini-helium
```

没有这项设置时，无界面（headless）运行会以 `Invalid auth method selected.` 退出。在尚未信任的目录中无界面运行还需要 `--skip-trust`。

### Antigravity CLI

Antigravity CLI 是 Google 为 Gemini CLI 推出的继任者。按照[其文档](https://antigravity.google/docs/install/)，在 `~/.gemini/antigravity-cli/settings.json` 中添加 `"modelProvider": "gemini"`，然后：

```bash
export GEMINI_API_KEY=sk-your-key
export GOOGLE_GEMINI_BASE_URL=http://localhost:8081
agy
```

Gemini CLI 和 Antigravity CLI 使用 `/v1beta`，它有两个缺口。工具参数只从 `parameters` 读取，而 Gemini CLI 发送的是 `parametersJsonSchema`，因此模型只能看到工具名称和说明，看不到参数结构。`countTokens` 未实现，返回 `404`。

### OpenCode

在 `~/.config/opencode/opencode.jsonc` 中添加提供商。这是 OpenCode 2.x 的格式，1.x 使用不同的键名。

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

### 其他智能体（未测试）

以下设置依据各项目的文档。

Cline：API Provider 选 `OpenAI Compatible`，Base URL 填 `http://localhost:8081/v1`，再填 API Key 和模型 ID `gemini-helium`。

Kilo Code：打开 Settings，进入 Providers，选 Custom provider。Provider API 选 `OpenAI Compatible`，Base URL 填 `http://localhost:8081/v1`，再添加 API key 和模型。

Aider：

```bash
export OPENAI_API_BASE=http://localhost:8081/v1
export OPENAI_API_KEY=sk-your-key
aider --model openai/gemini-helium
```

Zed 从 `GEMINI_WEB2API_API_KEY` 读取密钥，也可以在提供商设置中输入。在 `settings.json` 中：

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

Hermes Agent：运行 `hermes model`，选择自定义端点选项，然后输入 Base URL、密钥和模型。

这里不提供 Cursor 的配置。社区反馈称 Cursor 从自己的服务器发送自定义端点请求，因此 `localhost` 地址无法使用。

### 被忽略的请求字段

每种请求格式只读取少数几个字段，其余字段解析后即丢弃，因为代理是拼装网页版提示词，而不是调用模型 API：

- OpenAI 对话：`model`、`messages`、`stream`、`tools`、`tool_choice`、`reasoning_effort`。
- OpenAI Responses：`model`、`input`、`instructions`、`tools`、`tool_choice`、`stream`、`reasoning.effort`。
- Anthropic：`model`、`messages`、`system`、`max_tokens`（接受但不使用）、`stream`、`tools`、`tool_choice`。
- Google：`contents`、`tools`、`toolConfig`、`systemInstruction`。

被忽略的字段包括 `temperature`、`top_p`、`top_k`、`stop`、`seed`、`n`、`presence_penalty`、`frequency_penalty`、`max_tokens`、`max_completion_tokens`、`response_format`、`logprobs`、`parallel_tool_calls` 以及 `generationConfig`。要求 JSON 模式或限制输出长度都不会生效，请把格式要求写进提示词。

### 工具调用是模拟的

Gemini 网页版接口没有工具协议。代理会把工具说明和 `tool_call` 代码块格式追加到提示词里，再从回复中解析出代码块、裸 JSON 对象或数组。由此带来几点限制：

- 模型可能直接给出文字而不调用工具，此时代理可能会追加纠正提示重试，产生额外的上游请求。测试中，提示很短且只有一个工具时，不带 cookie 的 `gemini-helium` 经常回答说没有这个工具；智能体的长提示则成功调用了工具。
- 遇到 Gemini 自己能做的事（例如查天气），它可能直接回答而不调用你的工具。
- `tool_choice: "none"` 会关闭工具解析。`"required"` 和指定工具名只写在提示词里，模型可能不遵守。
- 工具参数就是模型输出的内容，格式错误的 JSON 会被丢弃而不会被修复。

## 可用模型

| 模型              | 也可写作                  | 层级        | 说明                   |
| ----------------- | ------------------------- | ----------- | ---------------------- |
| `gemini-4-carbon` | `carbon`、`gemini-carbon` | Ultra       | 长程智能体推理         |
| `gemini-4-neon`   | `neon`、`gemini-neon`     | Pro / Ultra | 更深入的分析与编码     |
| `gemini-4-argon`  | `argon`、`gemini-4`       | Pro         | 面向复杂任务的前沿推理 |
| `gemini-helium`   | `helium`                  | 免费        | 日常协助与智能体工作流 |

旧名称仍然可用。`gemini-3.8-flash`、`gemini-3.7-flash`、`gemini-3.6-flash`、`gemini-3.5-flash`、`gemini-4-hydrogen`、`hydrogen` 都路由到 Helium。

列表中还有 `gemini-3.1-pro`、`gemini-3.1-pro-enhanced`、`gemini-3.5-flash-thinking`、`gemini-3.5-flash-thinking-lite`、`gemini-auto`、`gemini-flash-lite`。代理发送这些请求时不带网页版用来选择模型的路由头，因此 Gemini 可能用另一个模型回答。

`default_model` 默认为 `gemini-3.6-flash`。从账号名册发现的模型会自动注册并出现在 `/v1/models`，详见「动态模型注册」。

Gemini 4 的名称对应网页版的层级槽位：Helium 是日常槽，Neon 是 Pro 槽，Carbon 是最高槽。账号没有对应订阅时，Gemini 会用该槽位上的另一个模型（Carbon 可能返回 Auto）。已登录状态下对这些槽位的请求会发送 `no_hang_slot`（默认 `40`），避免一直等待到请求超时。Gemini 只对临时聊天生效该值，因此**已登录状态下发往 Helium（默认模型）、Neon、Argon、Carbon 或 3.1 Pro 的请求一律以临时聊天发送，不会保存到 Gemini 历史记录。** 设置 `temporary_chats: true` 可让所有请求都这样发送。

`40` 适合个人账号。Workspace 账号会以 `BardErrorInfo 1061` 拒绝，此时会用 `no_hang_slot_fallback`（`0`）重试一次。如果指定模型最终由 Flash-Lite 回答，请求会失败并切换到下一个账号。

### 思考深度

在模型名后追加 `@think=N`（对应网页版思考子菜单）：

```text
gemini-4-argon@think=0              # 高（最深）
gemini-4-argon@think=2              # 中
gemini-4-argon@think=4              # 低
```

`/v1/chat/completions` 的 `reasoning_effort` 与 `/v1/responses` 的 `reasoning.effort` 设置同一级别：`low` 及以下为低，`medium` 为中，`high` 及以上为高。`@think` 后缀优先于两者。

### 模型检查响应头

生成类响应（JSON 与 SSE）带有：

- `X-Resolved-Model`：代理把你的请求解析到的模型名。它不能证明 Gemini 实际使用了哪个模型。
- `X-Model-Fallback: true`：请求的名称未知、使用了默认模型时出现。

## 进阶功能

### 1. 动态模型发现与上游路由头

配置 cookie 后，代理在启动时向 Gemini 查询账号的模型列表和层级容量，并发送与网页版一致的路由头，让 Gemini 4 的名称路由到正确的模型。

#### 动态模型注册

名册条目会变成 API 模型名：`4 Hydrogen` 变成 `gemini-4-hydrogen`（也可写作 `4-hydrogen`），较新的描述性名册则退回类别标签，因此 `Helium` 变成 `gemini-helium`。已知名册后，`/v1/models` 与 `/v1beta/models` 只列出名册提供的模型，且每个只出现一次；上表中的名称仍然可用。

- 静态条目优先于同名的已发现条目。
- Google 更换内置模型的路由 ID 时，由同显示名的名册条目提供新 ID。
- 发现需要 cookie。匿名部署只能看到静态列表。
- `@think=N` 对已发现的模型同样有效，但只有标准深度会映射到上游头。
- 既非静态、也不在名册中的模型会回退到 `default_model`，并带上 `X-Model-Fallback: true`。

### 2. 附件与视觉

支持 `image_url`、`input_image`、`input_audio`、`file` 等部件，既可以是 base64 data URL，也可以是远程 `http`/`https` URL，代理会把它们上传给 Gemini。无法使用的部件会让整个请求失败，而不是被静默丢弃，这样模型不会针对没拿到的文件作答。

### 3. TLS 指纹模拟

如果 Google 对你的机房 IP 返回 `403`，可以模拟浏览器 TLS 指纹：

```bash
./gemini-web2api --impersonate chrome_120
```

或在 `config.json` 中写 `"impersonate": "chrome_120"`。可用的名称：

| 配置名       | 配置名        | 配置名            |
| ------------ | ------------- | ----------------- |
| `chrome_120` | `firefox_120` | `safari_16_0`     |
| `chrome_124` | `firefox_123` | `safari_ios_17_0` |
| `chrome_131` | `firefox_147` |                   |
| `chrome_133` |               |                   |
| `chrome_144` |               |                   |
| `chrome_146` |               |                   |

其他值会静默回退到 `chrome_146`。指纹模拟可以和 `--proxy`、`proxy` 或账号的 `proxy` 一起使用，但不读取 `HTTPS_PROXY`。

### 4. 有状态会话

配置 cookie 且 `session_enabled`（默认开启）时，代理会跨轮保存 Gemini 线程状态（`cid`/`rid`/`rcid`），只发送新消息。对话超出 `compress_threshold_ratio * max_context_tokens` 后会被压缩；接近 `session_rollover_ratio * max_context_tokens` 或遇到上游上下文错误时，会带着摘要切换到新线程。状态保存在内存中，重启即丢失。

- 发送 `X-Session-Id`（或 `X-Conversation-Id`）可以固定一个对话，长度上限 128 字符。
- 响应带 `X-Gemini-Session-Id`、`X-Gemini-Session-Rollover`、`X-Gemini-Context-Compressed`。
- 自动匹配需要调用方凭证（`Authorization`、`x-api-key`、`x-goog-api-key` 或 `?key=`），会话按凭证隔离。没有凭证时，只有带 `X-Session-Id` 的请求是有状态的。
- 可调项：`max_context_tokens`、`keep_recent_messages`、`session_rollover_ratio`、`compress_threshold_ratio`、`session_ttl_sec`、`max_sessions`。
- 会话对 `/v1beta` 不生效，该接口始终无状态。

### 5. 多账号池与账号管理

用各自的 `auth_user` 和 `proxy` 运行多个 Gemini 账号，出错时自动切换，会话固定在原账号上。单一的 `cookie.json` 或匿名部署照常工作。

冷却时间取决于错误类型：

- `429`、`301`、`302`：以 `account_cooldown_sec` 为基数，连续失败翻倍，上限为基数的 10 倍（至少 600 秒）。
- `401`、`403`：固定 300 秒（若基数更大则用基数）。
- `5xx` 与传输错误：线性增长，最多 5 步。
- `BardErrorInfo` 拒绝与模型降级：线性增长，上限同上。

#### 管理界面（`/admin`）

```bash
# 仅本机可访问（127.0.0.1 / ::1）
./gemini-web2api --admin

# 令牌保护，远程访问必须使用（也可用 GEMINI_WEB2API_ADMIN_TOKEN）
./gemini-web2api --admin-token "your-secret-admin-token"
```

打开 `http://localhost:8081/admin`，可以在不重启的情况下添加、导入、测试、启用、停用或轮换账号。账号以 `0600` 权限原子写入 `accounts.json`，读取接口不会返回原始 cookie。

本机判断基于 `r.RemoteAddr`。同一台主机上的反向代理从回环地址连接，因此它转发的每个请求都算本机请求。只要服务前面有代理，就应设置 `admin_token`。

#### 命令行子命令

```bash
./gemini-web2api accounts add --label main-pro --cookie-file ./cookie.json --auth-user 0
./gemini-web2api accounts import ./cookies/
./gemini-web2api accounts list
./gemini-web2api accounts test
./gemini-web2api accounts disable main-pro
./gemini-web2api accounts enable main-pro
./gemini-web2api accounts remove main-pro
```

`accounts add` 支持 `--cookie`、`--cookie-file` 或 `--stdin`。默认会把 cookie 复制进 `accounts.json`，加 `--keep-file-ref` 则只保存路径。`accounts import` 接受单个文件或一个 `*.json` 目录，标签取自文件名。各子命令都接受 `--config` 与 `--accounts-file`。

#### 管理 REST 接口

这些接口接受 `Authorization: Bearer <admin_token>` 或 `X-Admin-Token: <admin_token>`；`admin_token` 为空时接受本机请求：

- `GET /admin/api/pool`、`PUT /admin/api/pool`（`strategy`：`round_robin`、`least_used`、`failover`、`most_headroom`）。`most_headroom` 会从各账号用量页读取五小时与每周额度，选剩余最多的账号。
- `GET /admin/api/accounts`、`POST /admin/api/accounts`
- `PUT|PATCH /admin/api/accounts/{id}`、`DELETE /admin/api/accounts/{id}`
- `POST /admin/api/accounts/{id}/test`、`POST /admin/api/accounts/{id}/reset`
- `POST /admin/api/cookies/sync`，按标签更新或新增：`{"label":"...","cookie":"...","auth_user":"0"}`。

来自 `config.json` 或 `cookie_file` 的账号在这里和界面中都是只读的。

## Pro / Ultra 模型所需的 Cookie

匿名访问覆盖免费槽位（`gemini-helium` 与历史的 Flash/Lite 名称），它们目前解析为 Gemini Helium。`gemini-4-argon` 需要 **Google AI Pro**，`gemini-4-neon` 需要 **Pro 或 Ultra**，`gemini-4-carbon` 需要 **Ultra**。没有对应 cookie 时请求依然成功，但每个槽位会解析为该账号能用到的最佳模型。

```bash
./gemini-web2api --cookie-file gemini-auth.json
```

`cookie.json` 只在 `./cookie.json` 和 `~/.config/gemini-web2api/cookie.json` 两个位置自动探测，且仅当没有账号存储、也没有配置 `accounts` 条目时才会使用。`cookie.txt` 从不自动探测，必须用 `--cookie-file` 指定。

### 获取 cookie

1. 用 Chrome 打开 [gemini.google.com](https://gemini.google.com) 并登录。付费层级才需要 Pro 或 Ultra 订阅。
2. 打开开发者工具（F12），依次进入 Application、Cookies，选择 `https://gemini.google.com`。
3. 复制 `SID`、`HSID`、`SSID`、`APISID`、`SAPISID`、`__Secure-1PSID`。
4. 写成一行，例如保存为 `cookie.txt`：

```text
SID=your_sid; HSID=your_hsid; SSID=your_ssid; APISID=your_apisid; SAPISID=your_sapisid; __Secure-1PSID=your_1psid
```

5. 也可以用 Cookie-Editor 之类的扩展导出 JSON 数组并存为 `cookie.json`。服务器只保留 Google 域的条目，模板见 `cookie.example.json`。

需要显式指定 `SAPISID` 时，单对象 JSON 格式仍然可用：

```json
{ "cookie": "SID=xxx; HSID=xxx; ...", "sapisid": "your_sapisid_value" }
```

### 账号路径与 XSRF 令牌

配置 cookie 后，服务器会从已登录的 `/app` 页面获取当前的 `bl` 和 `SNlM0e` XSRF 令牌，并在上游返回 `400` 或 `405` 后刷新一次。`config.json` 中的值作为起点。

如果登录后的页面地址带有账号序号，例如 `https://gemini.google.com/u/1/app/...`，就把 `auth_user` 设为该序号。想自己固定令牌时，从页面源码复制 `SNlM0e` 填入 `xsrf_token`，它会作为 `at` 表单字段发送。

```json
{
  "cookie_file": "./cookie.json",
  "auth_user": "1",
  "xsrf_token": "AOOh0P...",
  "gemini_bl": "boq_assistant-bard-web-server_YYYYMMDD.xx_p0"
}
```

`xsrf_token` 与 `gemini_bl` 都是可选的，因为可以从页面发现。如果认证请求持续出现 XSRF 错误，请刷新 Gemini 网页、更新 `xsrf_token`，并确认 `auth_user` 与地址中的 `/u/<index>/` 一致。

模型可用性取决于账号层级。免费账号 cookie 可以正常认证，但付费槽位会解析为免费层级的模型。

## 配置

### 各类文件的查找位置

| 文件            | 查找顺序                                                                                                                                                             |
| --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `config.json`   | `--config`、`GEMINI_WEB2API_CONFIG`、`./config.json`、`~/.config/gemini-web2api/config.json`                                                                         |
| `cookie.json`   | `--cookie-file`、`cookie_file`、`./cookie.json`、`~/.config/gemini-web2api/cookie.json`（仅在没有账号存储和 `accounts` 条目时）                                      |
| `accounts.json` | `--accounts-file`、`accounts_file`、`./accounts.json`、`~/.config/gemini-web2api/accounts.json`；启用管理界面且文件不存在时创建在 `config.json` 旁边（或状态目录中） |
| pid 与日志文件  | `--pid-file` / `--log-file`，否则用 `GEMINI_WEB2API_STATE_DIR`（默认 `~/.config/gemini-web2api`）                                                                    |

命令行参数优先于配置文件，配置文件优先于内置默认值。`GEMINI_WEB2API_ADMIN_TOKEN` 和 `HTTPS_PROXY` 只在配置文件与参数都没有设置 `admin_token` 或 `proxy` 时生效。

配置文件解析失败只会产生一条警告，服务器会用默认值继续启动，也就是没有 API 密钥、监听 `0.0.0.0`。详见「已知问题」第 1 条。

### 配置项

| 键                         | 默认值             | 含义                                                     |
| -------------------------- | ------------------ | -------------------------------------------------------- |
| `port`                     | `8081`             | 监听端口                                                 |
| `host`                     | `0.0.0.0`          | 监听地址                                                 |
| `retry_attempts`           | `3`                | 单个请求的上游尝试次数                                   |
| `retry_delay_sec`          | `2`                | 重试间隔                                                 |
| `request_timeout_sec`      | `180`              | 上游请求超时                                             |
| `gemini_bl`                | 构建时写入         | 起始 `bl` 值，会自动刷新                                 |
| `auth_user`                | `null`             | Google 账号序号（`/u/<n>/`）                             |
| `xsrf_token`               | `null`             | 起始 `SNlM0e` 令牌                                       |
| `default_model`            | `gemini-3.6-flash` | 未指定模型或模型未知时使用                               |
| `api_keys`                 | `[]`               | 接受的密钥，为空则 `/v1` 不鉴权                          |
| `cookie_file`              | `null`             | cookie 文件路径                                          |
| `accounts_file`            | `null`             | 账号存储路径                                             |
| `accounts`                 | `null`             | 内联账号列表（见下）                                     |
| `account_strategy`         | `round_robin`      | `round_robin`、`least_used`、`failover`、`most_headroom` |
| `account_cooldown_sec`     | `60`               | 失败后的基础冷却时间                                     |
| `admin_enabled`            | `false`            | 提供 `/admin`                                            |
| `admin_token`              | `""`               | `/admin` 的令牌，设置后同时启用界面                      |
| `proxy`                    | `null`             | 上游代理地址                                             |
| `impersonate`              | `null`             | TLS 指纹配置名                                           |
| `log_requests`             | `true`             | 记录每个请求                                             |
| `temporary_chats`          | `false`            | 所有请求都以临时聊天发送                                 |
| `no_hang_slot`             | `40`               | 付费槽位的防挂起载荷值                                   |
| `no_hang_slot_fallback`    | `0`                | 拒绝 `40` 的账号使用的重试值                             |
| `session_enabled`          | `true`             | 启用有状态会话                                           |
| `max_context_tokens`       | `1000000`          | 压缩与轮换使用的 token 预算                              |
| `session_rollover_ratio`   | `0.85`             | 轮换阈值，占预算的比例                                   |
| `compress_threshold_ratio` | `0.60`             | 压缩阈值，会被压到轮换比例以下                           |
| `keep_recent_messages`     | `6`                | 压缩时原样保留的最近消息数                               |
| `session_ttl_sec`          | `3600`             | 会话空闲存活时间                                         |
| `max_sessions`             | `1024`             | 会话数量上限                                             |
| `auto_update`              | `false`            | 自动安装新版本并重启                                     |
| `update_repo`              | 本仓库             | 获取发布版本的 GitHub 仓库                               |

完整示例见 `config.example.json`。内联账号写法：

```json
{
  "accounts": [
    { "label": "main", "cookie_file": "./main.json", "auth_user": "0" },
    { "label": "pro", "cookie": "SID=...; HSID=...", "proxy": "http://10.0.0.2:3128" }
  ]
}
```

每个账号使用 `cookie` 或 `cookie_file`，另有可选的 `label`、`id`、`auth_user`、`proxy`、`enabled`、`note`。

### 命令行参数

| 参数                 | 含义                                |
| -------------------- | ----------------------------------- |
| `--port`             | 监听端口                            |
| `--config`           | 配置文件路径                        |
| `--cookie-file`      | cookie 文件路径                     |
| `--accounts-file`    | 账号存储路径                        |
| `--account-strategy` | 账号选择策略                        |
| `--admin`            | 为本机请求启用 `/admin`             |
| `--admin-token`      | `/admin` 的令牌，设置后同时启用界面 |
| `--proxy`            | 上游代理地址                        |
| `--impersonate`      | TLS 指纹配置名                      |
| `--background`、`-d` | 端口绑定后转入后台                  |
| `--stop`             | 停止后台进程                        |
| `--status`           | 查询是否在运行                      |
| `--pid-file`         | pid 文件路径                        |
| `--log-file`         | 后台模式的日志文件路径              |
| `--version`          | 打印版本并退出                      |

`--foreground` 是 `--background` 内部使用的参数。

### 环境变量

| 变量                                    | 作用                                                   |
| --------------------------------------- | ------------------------------------------------------ |
| `GEMINI_WEB2API_CONFIG`                 | 配置文件路径                                           |
| `GEMINI_WEB2API_ADMIN_TOKEN`            | 管理令牌，设置后同时启用 `/admin`                      |
| `GEMINI_WEB2API_STATE_DIR`              | pid、日志与默认存储路径所在目录                        |
| `HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY` | 上游代理，仅在 `proxy` 和 `impersonate` 都未设置时使用 |

## 代理

按优先级有三种方式：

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

支持 `http`、`https`、`socks5`、`socks5h`。账号级代理会覆盖全局代理。设置了 `impersonate` 时请用 `--proxy` 或 `proxy`，因为 `HTTPS_PROXY` 会被忽略。

## 已知问题与应对

### 1. config.json 拼错会以无 API 密钥状态启动

两种错误会让认证失效。`config.json` 解析失败（多一个逗号、值类型错误）会打印 `Warning: failed to load config from ...`，服务器用默认值启动：没有 `api_keys`，监听 `0.0.0.0`。键名拼错（例如把 `api_keys` 写成 `api_key`）则被忽略，不会有任何警告。无论哪种情况，任何能访问该端口的人都能使用你的账号。

应对：改完配置后，不带密钥请求 `/v1/models`。认证生效时返回 `401`：

```bash
curl -i http://localhost:8081/v1/models
```

### 2. config.example.json 自带一个公开密钥

`config.example.json` 中的 `"api_keys": ["sk-gemini"]` 是公开值，只要服务器不只被你自己访问，就先改掉它。

### 3. 附件 URL 可以访问内网地址

远程 `image_url`、`file` 与音频 URL 由代理去拉取。代码只校验了 URL 协议（`http`/`https`），没有解析或过滤主机，因此调用方可以让代理访问你内网的服务，并通过错误信息或模型回答读到内容。

应对：不要把代理开放给不受信任的调用方。放在你控制的密钥和防火墙之后，只在本地使用时保持监听回环地址。

### 4. 添加一个账号后 cookie.json 会被静默忽略

`cookie_file` 回退只在账号池为空时创建。只要 `accounts.json` 或 `accounts` 里有一个账号，`cookie.json` 就不再被使用，且没有任何提示。

应对：把这个 cookie 也加成一个账号（`accounts add --label default --cookie-file ./cookie.json`，或在 `accounts` 里配置同样的内容）。

### 5. 运行中的服务器看不到命令行改动，还会覆盖它

账号池在启动时读取 `accounts.json`，而 `accounts` 子命令是在另一个进程里重写这个文件。服务器不会重新加载；它下一次写入（在 `/admin` 里做任何改动）会保存自己内存中的列表，把命令行新增或删除的内容丢掉。

应对：执行 `accounts` 子命令前先停掉服务器，或者改用 `/admin` 管理账号。命令行改动后需要重启才生效。

### 6. accounts.json 里保存的策略优先于参数和配置

如果存储中已有合法 `strategy`，启动时它会覆盖 `account_strategy` 和 `--account-strategy`。

应对：在 `/admin` 里修改策略（或调用 `PUT /admin/api/pool`），它会同时更新存储和运行中的账号池。

### 7. Docker 镜像只有单一平台

已发布的 GHCR 镜像只为一个平台构建，在其他架构上 `docker pull` 会得到错误的镜像或 `exec format error`（issue #11 中报告的 `arm64` 情况）。

应对：按自己的平台自行构建：

```bash
docker buildx build --platform linux/arm64 -t gemini-web2api .
```

### 8. Docker 下 /admin 需要令牌，重建容器会丢失账号

使用 `-p 8081:8081` 时，请求来自 Docker 网关地址而不是回环地址，因此 `/admin` 会返回 `admin requires admin_token for non-loopback access`。同时 `accounts.json` 默认写进容器内的 `/app`，`docker rm` 会把它一起删掉。

应对：启动时带上 `--admin-token`（或 `GEMINI_WEB2API_ADMIN_TOKEN`），并挂载一个目录，把 `accounts_file` 指向其中：

```bash
docker run -d --name gemini-web2api -p 8081:8081 \
  -v ./config.json:/app/config.json \
  -v gemini-data:/app/data \
  -e GEMINI_WEB2API_ADMIN_TOKEN=your-secret-admin-token \
  ghcr.io/ikhsan3adi/gemini-web2api:latest
```

并在 `config.json` 中写入 `"accounts_file": "/app/data/accounts.json"`。

## 局限

- 网页版通过层级槽位而非直接的模型开关暴露模型。没有对应权限的 cookie 时，付费模型名会解析到该槽位上可用的最佳模型。
- 会话需要 cookie，重启后状态丢失。
- `usage` 与 `count_tokens` 是估算值（`len / 4`），不是分词器计数。
- Google 可能对高频请求限流。服务器会自动重试，但持续大量使用仍可能被拦截。

## 许可证

MIT License。
