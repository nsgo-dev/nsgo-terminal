---
title: AI Agent 集成与 OSC 7501
description: 内置 8 款 AI 编程 Agent 零配置实时检测、多信号融合、OSC 26/99/7501/7577、提示词队列、通知边框环、多 Agent 收件箱与自动 Shell 集成。
---

现代开发工作流经常会在多个并行窗格中同时运行多个 AI 编程 Agent。Weft 将 Agent 状态检测、审批交互与确定性 CLI 编排直接内建在终端服务端中（`pkg/agent`、`pkg/osc`、`pkg/server`）。

## 8 款编程 Agent 零配置实时检测

无需安装插件或配置 Hook，Weft 内置的检测器（`pkg/agent`）即可实时识别并跟踪每个窗格中的 Agent 状态（`Working`、`Blocked`、`Done`、`Error`、`Idle`），同步呈现在桌面端侧边栏、窗格标题栏、标签状态点、移动端会话列表与 `weft agent status` 中。

| Agent | 标识 | 识别命令 | 检测模式 |
| --- | --- | --- | --- |
| **Claude Code** | `claude` | `claude`、`claude-code` | 零配置 + 原生 Hook（`~/.claude/settings.json`） |
| **Codex** | `codex` | `codex` | 零配置 + 原生 Hook（`~/.codex/config.toml`） |
| **Gemini CLI** | `gemini` | `gemini`、`gemini-cli` | 零配置 + 原生 Hook（`~/.gemini/settings.json`） |
| **OpenCode** | `opencode` | `opencode` | 零配置 |
| **Aider** | `aider` | `aider` | 零配置 |
| **Goose** | `goose` | `goose` | 零配置 |
| **Amp** | `amp` | `amp` | 零配置 |
| **Cursor Agent** | `cursor` | `cursor-agent` | 零配置 |

### 多信号状态融合

`pkg/agent.Detector` 按优先级将多路终端信号融合为去抖后的 `ProgramStatus` 流：

1. **显式 OSC 7501、OSC 26（Terminal Agent Protocol）与原生 Hook**（`weft status`、Agent Hook、原始 OSC 7501 或 OSC 26）— 最高权威级别，带 15 秒宽限窗口，防止普通 PTY 输出覆盖显式状态。
2. **OSC 9;4 原生进度上报** — 现代 CLI 与 Agent 发出的 ConEmu/Ghostty 进度序列（5 秒宽限窗口）。
3. **OSC 9 / OSC 99 / OSC 777 终端通知** — 将通知标题与正文（含支持分块与 base64 的 Kitty OSC 99 桌面通知）分类为 `blocked`（权限/审批等待）、`error` 或 `done`。
4. **OSC 0/2 窗口标题与 Spinner 符号** — 盲文/星标旋转字符识别为 `working`，稳态完成标记（如 `✳`）切为 `done`，切回 Shell 标题则归位为 `idle`。
5. **OSC 133 命令语义标记** — 由 Weft 自动 Shell 集成注入的提示符与命令边界（`A`/`B`/`C`/`D`）追踪命令运行与退出状态。
6. **PTY 输出分类** — 流式剥离 ANSI 转义后分析启动横幅、交互式审批提示、报错与完成信号。

## 原生 Agent Hook 与一键审批

针对 **Claude Code**、**Codex** 与 **Gemini CLI**，你可以一键安装原生 Hook 以获得零延迟的精确状态切换。

### 桌面端：设置 → Agents

打开桌面端 **设置 → Agents**，即可查看全部 8 款支持 Agent 的检测状态，点击单个 **安装** 或 **全部安装**，幂等合并 Weft Hook 到 `~/.claude/settings.json`、`~/.codex/config.toml` 与 `~/.gemini/settings.json`，不会破坏你原有的用户 Hook。

### CLI Hook 与状态查询命令

```bash
# 列出全部 8 款内置支持的编程 Agent
weft agent list

# 查看所有会话中当前活跃的 Agent 状态
weft agent status
weft agent status --json

# 打印、安装、校验或卸载原生 Hook
weft agent hooks print claude
weft agent hooks install all
weft agent hooks status
weft agent hooks doctor all
weft agent hooks uninstall gemini
```

`weft agent hooks install` / `uninstall` 同时支持 `--dry-run`、`--path <file>` 与 `--bin <weft-path>` 参数。

### 桌面端 / 移动端一键审批（Approve / Deny）

当任意窗格进入 `blocked` 状态（例如等待工具执行权限或命令确认）时：

- **桌面端**：窗格标题栏在状态徽章旁直接显示内联 **允许（`y`）** 与 **拒绝（`n`）** 按钮。
- **移动端**：终端上方自动弹出 **审批快捷回复栏**，支持单手一键发送 **允许（`y↵`）**、**拒绝（`n↵`）**、`Enter ↵`、`Esc` 与 `Ctrl+C`。

## 注意力管理：通知边框环与跳转下一个未读 Agent

同时在多个会话与标签页中运行多个 Agent 时，Weft 会在不打断当前焦点的前提下标注需要处理的窗格：

- **通知边框环（Notification Ring）**：处于 `blocked` 状态的窗格会显示整圈警示边框，未聚焦的 `unread` 窗格（来自任务完成、报错或桌面通知）会显示主题色高亮边框；即使启用了 `inactive_pane_dimming`，未读与阻塞窗格也不会被暗化。
- **跳转下一个未读 Agent（`Cmd+Shift+U` / `Ctrl+Shift+U`）**：在 macOS 上按 `Cmd+Shift+U`、在 Linux/Windows 上按 `Ctrl+Shift+U`（`shift+mod+u`，动作 `client.unread.next`），按优先级跨会话、跨标签页直达最需要关注的窗格（`blocked` → 未读 `error` → `unread` → `error`）。命令面板、菜单栏托盘菜单与移动端快捷工具条也均提供入口。

## 提示词队列（`weft send --submit` / `--submit-now`）

每个终端窗格都内置服务端 FIFO **提示词队列（Prompt Queue）**（`weft.terminal.queue_prompt`，并配套 `weft.terminal.queue_list` 与 `weft.terminal.queue_clear`），便于在 Agent 正在执行当前轮次时安全地追加后续指令：

- **`weft send --submit`**：窗格处于 `idle` 时立即派发；处于 `working` 或 `blocked` 时自动加入 FIFO 队列（窗格标题栏显示 `Queued: N` 徽章），并在当前轮次结束（`done` 或 `idle`）时自动按序投递。
- **`weft send --submit-now`**：即使窗格处于 `working` 状态也会立即发送，**但在窗格处于 `blocked` 等待审批状态时会拒绝发送并返回冲突错误**，避免排队指令误应答权限确认弹窗。

```bash
# 排队发送后续指令，当前 Agent 轮次结束后自动投递
weft send -b blk_01j9 --submit "Add regression tests for the new parser"

# 运行中强制立即发送（处于 blocked 审批态时仍受安全保护拒绝发送）
weft send -b blk_01j9 --submit-now "Pause and print current diff summary"
```

## 多 Agent 收件箱（`weft agent message` 与 `weft agent inbox`）

位于不同窗格的多个 Agent 可通过服务端为每个窗格维护的收件箱交换结构化消息（单窗格最多保留 128 条，并同步广播 `agent.message` 事件）：

```bash
# 向另一个 Agent 窗格的收件箱投递消息
weft agent message blk_01ja --from reviewer "Found a race in pkg/server/rpc.go"

# 投递到收件箱的同时通过 --submit 排入目标窗格的 Prompt Queue
weft agent message blk_01ja --from reviewer --submit "Fix the race in rpc.go and re-run tests"

# 读取指定窗格的未读消息并标记已读
weft agent inbox --block blk_01ja --unread --mark-read
weft agent inbox --json
```

## 自动 Shell 集成（OSC 133 + OSC 7）

在 macOS 与 Linux 上，Weft 会自动为交互式 **zsh**、**bash** 与 **fish** 注入轻量级 Shell 集成（`pkg/shellint`），全程不修改用户的 `~/.zshrc`、`~/.bashrc` 或 `ZDOTDIR` 配置文件：

- 自动发送 **OSC 133** 语义提示符与命令边界标记（`A`、`B`、带命令行的 `C` 与带精确退出码的 `D`），驱动更准确的 `working`/`idle` 判定。
- 每次提示符刷新时发送 **OSC 7** 实时工作目录，确保窗格标题、侧边栏 Git 分支徽章与新建分屏自动继承真实当前目录。
- 可通过 `weft config doctor` 检查就绪状态；如需关闭，设置环境变量 `WEFT_SHELL_INTEGRATION=0`（也接受 `false`、`off`、`no`）即可退出。

## 手动上报状态（`weft status`）

自定义脚本、构建流水线或 Agent Hook 可直接调用 `weft status`。当环境中存在 `WEFT_SOCKET` 与 `WEFT_BLOCK` 时优先通过服务端 RPC 上报；否则（或显式传入 `--osc`）直接输出 OSC 7501 序列。

```bash
# 上报运行中状态，可选指定 Agent 名称与进度百分比
weft status working "Running integration tests" --agent claude --progress 40

# 上报需要用户审批
weft status blocked "Approve schema migration?" --agent codex

# 上报完成或失败
weft status done "All 42 tests passed"
weft status error "Migration failed"

# 清除状态恢复为空闲
weft status idle
weft status clear

# 强制向 stdout 输出原始 OSC 7501 序列
weft status working "Building..." --osc
```

## OSC 7501、OSC 26、OSC 99 与 OSC 7577 线协议

### 标准状态值

| 状态 | 含义 | 界面指示 |
| --- | --- | --- |
| `idle` | 进程处于提示符空闲状态，无活动任务 | 中性灰点 |
| `working` | Agent 或构建工具正在执行任务 | 琥珀色运行点 |
| `blocked` | Agent 等待用户确认、输入或审批 | 提醒徽章 + 通知边框环 + 一键允许/拒绝 |
| `error` | 任务执行失败或遇到错误 | 红色错误标识 |
| `done` | 任务已顺利完成，等待审阅 | 绿色完成点 |

### OSC 7501 协议格式

`pkg/osc` 支持 JSON、状态优先简写与键值对三种格式，使用 BEL（`\x07`）或 ST（`\x1b\\`）终止：

```bash
# JSON 格式（`weft status --osc` 默认输出）
printf '\033]7501;{"state":"working","id":"claude","message":"Running tests"}\007'

# 键值对格式
printf '\033]7501;state=blocked;message=Approve schema migration?\007'

# 状态优先简写格式
printf '\033]7501;done;All 42 tests passed\007'
printf '\033]7501;clear\007'
```

### OSC 26：Terminal Agent Protocol

Weft 原生解析 **OSC 26** 键值对状态上报（支持 `agent`/`name`、`state`、`session`/`session_id`、`message`、`progress`），并映射到 Weft 的 `ProgramStatus`（`processing`/`working` → `working`、`awaiting`/`blocked`/`approval` → `blocked`、`done`/`completed` → `done`、`error`/`failed` → `error`、`idle`/`ready` → `idle`）：

```bash
printf '\033]26;agent=claude;state=processing;message=Running tests;progress=50\007'
printf '\033]26;agent=claude;state=awaiting;message=Approve file write\007'
```

### OSC 99：Kitty 桌面通知协议

除 OSC 9 与 OSC 777 外，Weft 同时解析 **OSC 99** Kitty 桌面通知协议（支持 `i=<id>` 通知标识、`d=<0|1>` 多分块结束标记、`p=<title|body>` 分段类型与 `e=<0|1>` Base64 解码）：

```bash
# 单分块标题通知
printf '\033]99;i=build-1;Build finished\007'

# 多分块标题 + 正文通知
printf '\033]99;i=agent-1:d=0:p=title;Claude Code\007'
printf '\033]99;i=agent-1:d=1:p=body;Waiting for tool approval\007'
```

:::note[其他内置 OSC 扩展]
除 OSC 7501、OSC 26 与 OSC 99 外，`pkg/osc` 同时流式解析 **OSC 0/2**（标题）、**OSC 7**（实时工作目录追踪）、**OSC 9 / OSC 9;4 / OSC 777**（通知与原生进度）、**OSC 52**（剪贴板）、**OSC 133**（语义提示符/命令边界）以及 **OSC 7577**（续跑记录）。
:::

### OSC 7577：Agent 续跑记录

具备可恢复对话 ID 的程序可通过 **OSC 7577** 将结构化续跑元数据绑定到窗格：

```bash
printf '\033]7577;tool=claude;session_id=ses_01j9abc;cwd=/Users/dev/project\007'
```

可通过 `weft block inspect <id> --json` 读取已保存的续跑元数据。

## 使用 CLI 编排多 Agent 任务

每个 Weft 窗格都会向子进程注入 `WEFT_SESSION`、`WEFT_WINDOW`、`WEFT_BLOCK`、`WEFT_SOCKET` 与 `WEFT_SERVER`，Agent 和脚本可通过 `weft whoami --json` 感知自身所处上下文。

### 确定性执行与等待

```bash
# 在新窗口/窗格中执行命令并等待退出码
weft run --wait --dir ~/project -- go test -race ./pkg/...

# 或针对已有 Agent 窗格等待状态跃迁
weft wait "$PANE" --status done,blocked,error --timeout 10m
```

### 抓取干净的终端画面

直接从服务端的 `libghostty-vt` 状态镜像读取渲染后的纯文本，默认不含原始 ANSI 转义噪音（如需保留颜色可加 `--ansi`）：

```bash
weft capture blk_01j9 --lines 80
weft capture blk_01j9 --scrollback --json
```

### 订阅实时状态事件（`weft events`）

通过 NDJSON 事件流构建多 Agent 监控面板、通知中继或编排器：

```bash
weft events --type block.status_changed --json
weft events --type block.status_changed,block.resume_recorded,block.notification --json
```

`block.status_changed` 示例事件负载：

```json
{
  "type": "block.status_changed",
  "timestamp": "2026-12-08T08:21:27Z",
  "session_id": "ses_01",
  "window_id": "win_01",
  "block_id": "blk_02k4",
  "data": {
    "state": "blocked",
    "id": "claude",
    "label": "Claude Code",
    "message": "Approval needed"
  }
}
```

## 让 Agent 在启动时识别 Weft

先确保 Agent 的 `PATH` 能找到新版 `weft`。用 `--dry-run` 预览将改动的文件，再安装。安装后在 Codex 的 `/hooks` 中核对并信任 Weft 命令，然后在 Weft 窗格里开启新会话。

```bash
weft skill setup --dry-run
weft skill setup
weft skill status --json
weft skill show
```

默认按可执行文件和配置目录检测 Agent。用 `--agent codex --agent claude` 限定范围。重复安装会保留其他 Hook 和设置。

- Claude Code 使用 `~/.claude/skills/weft/SKILL.md` 和 `~/.claude/settings.json`，可用 `CLAUDE_CONFIG_DIR` 改变根目录。
- Codex 的启动 Hook 写入 `$CODEX_HOME/hooks.json`，默认在 `~/.codex` 下。Codex、OpenCode、Pi 共用 `~/.agents/skills/weft/SKILL.md`。OpenCode 和 Pi 只安装 Skill。
- `--project` 把 Skill 放到仓库根目录下，在仓库外使用当前目录。项目级只写 Claude Code 的 `.claude/settings.local.json` Hook。用 `--dir DIR` 或 `WEFT_SKILL_DIR` 可以只管理一个指定目录中的 Skill。

启动时，`SessionStart` 仅在检测到格式有效的 `WEFT_BLOCK` 时返回简短的命令说明。共享后台进程可能继承其他窗格的 ID，操作前请核对目标。完整指南由 `weft __internal skill` 按需读取。工作状态上报另用 `weft agent hooks` 管理。

自动命名提示默认关闭。用 `weft skill setup --session-naming` 启用，用 `--session-naming=false` 关闭。不传此选项时保留已安装 Hook 的选择。

自定义同名 Skill 默认受保护，只有 `setup --force` 能覆盖。用 `weft skill remove --dry-run` 预览卸载，确认后运行 `weft skill remove`。移除共用的 Skill 文件会同时影响读取它的三个 Agent。
