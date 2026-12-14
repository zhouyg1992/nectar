# 引擎安装与登录验证

Nectar 不要求安装所有引擎。任选一个编程 Agent CLI，安装、登录，并确认它能在非交互模式下正常返回结果即可。

安装器会检测本机已安装的引擎；如果一个都没找到，会提示你先安装。

## 选择引擎

| 引擎 | Nectar 配置段 | 适用场景 |
|---|---|---|
| Codex CLI | `[codex]` | 默认选项，支持模型目录和上下文自动解析 |
| Claude Code | `[claude]` | 已使用 Claude Code 或需要 fallback model |
| Cursor Agent CLI | `[cursor]` | 已使用 Cursor 订阅或 Agent CLI |
| OpenCode | `[opencode]` | 使用 OpenCode 的 provider / model 体系 |
| Pi | `[pi]` | 使用 Pi 的 provider 和 thinking 配置 |
| Antigravity CLI | `[antigravity]` | 使用 Google Antigravity（`agy`）和 Gemini / Claude 模型 |

切换引擎时修改 `~/.nectar/config.toml`：

```toml
[bot]
engine = "codex"   # codex | opencode | cursor | claude | pi | antigravity
```

然后重启服务：

```bash
nectar service restart
```

## Codex CLI

安装 Codex CLI 并完成登录，确认下面的命令可以正常运行：

```bash
codex exec --json --skip-git-repo-check "reply with OK"
```

Nectar 默认通过 Codex app-server 执行任务，模型、推理强度、sandbox 和工作目录在 `[codex]` 中配置。

默认配置已支持插话（`/steer`、`/append`、`/ps`、`/btw`）：

```toml
[codex]
backend = "app-server"
```

app-server backend 通过 Codex 的 `turn/start`、`turn/steer` 和 `turn/interrupt` 接口工作。该协议目前仍标记为 experimental，建议锁定可用的 Codex 版本。显式设置 `backend = "exec"` 可回退到旧传输，但不支持插话。

如果服务环境找不到 `codex`，把 `[codex].path` 设置为绝对路径。

## Claude Code

安装并登录 Claude Code：

```bash
claude auth login
claude -p --permission-mode plan "Reply with exactly OK"
```

Nectar 默认通过 Claude Code streaming-input 执行任务，并用 `--resume` 续接会话。

默认配置已支持插话：

```toml
[claude]
backend = "stream-json"
```

该模式使用 `--input-format stream-json` 保持进程存活，`/steer` 会向同一进程追加用户消息。显式设置 `backend = "print"` 可回退到旧的一次性模式，但不支持插话。

`auto_approve = true` 会映射为 `--dangerously-skip-permissions`，适合无人值守的 bot 场景；关闭时使用 `permission_mode`。可通过 `[claude].effort`（`low | medium | high | xhigh | max`）或聊天中的 `/effort` 配置思考强度，并通过 `/model` 在 `sonnet`/`opus`/`haiku` 或指定模型 ID 间切换。

## Antigravity CLI

安装并登录 Antigravity CLI：

```bash
agy
# 首次启动按提示完成 Google 登录
agy -p "Reply with exactly OK" --output-format json
```

Nectar 通过 `agy -p --output-format stream-json` 执行任务，并用 `--conversation <id>` 续接会话。`auto_approve = true` 映射为 `--dangerously-skip-permissions`；`sandbox = true` 会启用终端沙箱。当前不支持 `/steer`：headless stream-json 的每个输入是一个完整 turn，没有运行中插话语义。

```toml
[antigravity]
path = "agy"
# model = "gemini-4-carbon-high"
effort = "high"
auto_approve = true
```

如果服务环境找不到 `agy`，把 `[antigravity].path` 设置为绝对路径。未显式配置 `model` 或 `context_window` 时，Nectar 会自动读取 `~/.gemini/antigravity-cli/settings.json` 中的默认模型和自定义模型 `maxTokens`，并按内置模型推导上下文窗口。Nectar 还会通过 `agy usage --json` 异步缓存账户额度，在卡片页脚、`/status` 中展示当前模型所属分组的 5 小时与周额度（含重置倒计时），并可通过 `/usage`（或 `/quota`）实时查看完整分组额度。未登录时 CLI 会报 `authentication required`，用运行 Nectar 的同一系统用户先执行一次 `agy` 登录。

## Cursor Agent CLI

安装 Cursor Agent：

```bash
curl https://cursor.com/install -fsS | bash
```

官方安装脚本会同时提供 `agent`（主命令）和 `cursor-agent`（兼容名）。Nectar 和安装器优先使用 `agent`，找不到时回退 `cursor-agent`，不需要手动创建软链接。

确保 `~/.local/bin` 在 `PATH` 中，然后验证：

```bash
agent login
agent -p --trust --mode ask "Reply with exactly OK"
```

Nectar 使用 `-p --output-format stream-json --stream-partial-output`，并用 `--resume` 续接会话。`auto_approve` 映射为 `-f`，`trust_workspace` 映射为 `--trust`；无头运行两者都需要。

## OpenCode

安装 OpenCode，配置好 provider / model，并确认下面的命令可以正常运行：

```bash
opencode run --format json "Reply with exactly OK"
```

Nectar 通过 OpenCode 共享 server 执行任务，并用 `--session` 续接会话。`model` 为空时会尝试从 `~/.config/opencode/opencode.json` 读取默认模型。

OpenCode 默认使用共享 server，插话通过 `delivery = "steer"` 实现。设置 `server_url` 时，run、usage 和 steer 会共用同一个 server，并忽略 `standalone`。只有 `standalone = true` 且没有 `server_url` 时才使用私有 server，此时插话不可用。

## Pi

安装并登录 Pi，确认下面的命令可以正常运行：

```bash
pi auth check --provider anthropic
pi --mode json "Reply with exactly OK"
```

Nectar 默认通过 Pi RPC 执行任务，并用 `--session` 续接会话。`provider`、`model` 和 `thinking` 会直接透传为 Pi 参数。

默认配置已支持插话：

```toml
[pi]
backend = "rpc"
```

RPC backend 使用 `pi --mode rpc`，`/steer` 会发送 Pi 原生的 `steer` 命令。显式设置 `backend = "json"` 可回退到旧模式，但不支持插话。

## 常见问题

- **`command not found`**：确认引擎 CLI 在当前 shell 的 `PATH` 中；服务模式下建议在配置里使用绝对路径。
- **登录失效**：先在终端重新登录对应 CLI，再重启 Nectar 服务。
- **一直停在 Working**：用上面的验证命令手动运行一次，确认不是引擎本身在等待审批、模型或网络。
- **权限不足**：Cursor 需要 `--trust`，Claude 需要 `auto_approve` 或合适的 `permission_mode`，Pi 需要 `trust_workspace`，Antigravity 需要 `auto_approve` 或 `permissions.allow` 规则。

返回：[中文 README](../../README.zh-CN.md) · [配置参考](config.md) · [命令参考](commands.md)
