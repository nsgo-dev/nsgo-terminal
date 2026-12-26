---
title: CLI 参考
description: Weft 全部命令行子命令、全局连接参数与 JSON 自动化接口完整参考。
---

`weft` CLI 通过 JSON-RPC 控制协议与本地或远程 Weft 服务端通信。所有子命令均支持 `--json` 结构化输出，便于 Shell 脚本与 AI 编程 Agent 调用。

## 全局参数

| 参数 | 环境变量 | 说明 |
| --- | --- | --- |
| `--socket <path>` | `WEFT_SOCKET` | 指定 Unix Domain Socket 路径 |
| `-S, --server <uri>` | `WEFT_SERVER` / `WEFT_HOST` | 指定已保存主机名或连接 URI（`unix://`、`tcp://`、`ws://`、`wss://`、`ssh://`） |
| `--token <secret>` | `WEFT_TOKEN` | `tcp://`、`ws://` 与 `wss://` 服务端的令牌，连接本机服务端时同样需要 |
| `-C, --client <id\|label>` | — | 指定目标客户端 ID 或标签 |
| `-s, --session <id\|name>` | `WEFT_SESSION` | 指定目标会话 ID、名称或从 1 开始的序号 |
| `-w, --window <id\|name>` | `WEFT_WINDOW` | 指定目标窗口（标签页）ID、名称或从 1 开始的序号 |
| `-b, --block <id\|name>` | `WEFT_BLOCK` | 指定目标窗格（Block）ID、名称或从 1 开始的序号 |
| `--json` | — | 以机器可读 JSON 格式输出 |
| `--autostart` / `--no-autostart` | — | 连接本地 Unix Socket 时自动拉起守护进程（默认开启） |
| `--timeout <dur>` | — | RPC 请求超时时间（默认 `10s`） |
| `--color <mode>` | `NO_COLOR` | 彩色输出模式：`auto`、`always` 或 `never` |
| `-v, --verbose` | — | 开启详细诊断输出 |

## 工作区与命令执行

### `weft new`
创建新会话（`weft session new` 的别名），可选直接运行初始命令。

```bash
weft new --name backend --cwd ~/api -- go run ./cmd/server
```

### `weft ls`（别名 `list`）
列出所有活动会话及其窗口/窗格计数、名称与状态摘要。

```bash
weft ls
weft ls --json
```

### `weft run`
在新窗口/窗格中运行命令。加上 `--wait` 会等待进程结束并输出退出码；加上 `--keep-open` 会在进程退出后保持窗格打开，显示退出状态并等待按 Enter 关闭。

```bash
weft run --wait --dir ~/project --label tests -- go test -race ./...
weft run --keep-open --dir ~/project -- make build
```

### `weft exec`
通过 `weft.terminal.exec` 在已有 Shell 窗格中同步执行命令，打印抓取到的输出并返回命令的精确退出码（`--timeout-sec`，默认 `60` 秒）。

```bash
weft exec -b blk_01j9 -- go test ./pkg/...
weft exec -b blk_01j9 --timeout-sec 120 --json -- make check
```

### `weft pane`
简洁的窗格操作子命令组，涵盖命令执行与窗格管理（`run`/`exec`、`list`/`ls`、`capture`、`split`、`close`）。其中 `weft pane run` 与 `weft pane exec` 等价于 `weft exec`。

```bash
weft pane run -b blk_01j9 -- git status -sb
weft pane list --json
weft pane capture blk_01j9 --lines 80
weft pane split --split=right
weft pane rename blk_01j9 logs
weft pane zoom blk_01j9 --on
weft pane close blk_01j9
```

### `weft split`
在二分分屏树中切分当前或指定窗格（`--split=right|left|above|below|up|down|auto`、`--ratio`、`--dir`/`--cwd`、`--float`）。

```bash
weft split --split=right --ratio 0.45 --cwd ~/project
```

### `weft recipe`
管理可复用的工作区布局模板（`list`/`ls`、`save`、`open`/`apply`、`delete`/`rm`）。内置三套开箱即用模板（`agent-dev`、`agent-review`、`web-preview`），用户自定义模板保存在 `~/.config/weft/recipes/<name>.json`。

```bash
weft recipe list
weft recipe open agent-dev --dir ~/project
weft recipe open web-preview --new-session
weft recipe save my-stack --description "API, worker, and diff pane"
weft recipe delete my-stack
```

### `weft browser`、`weft diff`、`weft view`、`weft markdown`
在终端旁打开内置非终端分屏窗格（`--split right|down`，默认 `right`）：

- `weft browser open <url> [--split right|down]` — 打开原生 WebView 浏览器窗格（默认地址 `http://127.0.0.1:3000`）。
- `weft diff [--staged|--branch] [--split right|down] [--dir PATH]` — 打开实时 Git Diff 视图窗格（默认查看未暂存变更）。
- `weft view <file> [--split right|down]` — 打开带行号的只读文件查看器（`.md` / `.markdown` 文件自动切换为 Markdown 预览）。
- `weft markdown <file> [--split right|down]` — 打开渲染后的 Markdown 预览窗格。

```bash
weft browser open http://localhost:5173 --split right
weft diff --staged
weft view ./pkg/server/server.go --split down
weft markdown ./README.md
```

### `weft do`
在服务端或指定客户端（`-C`）执行内置或 Lua 定义的命名动作，也可通过 `--lua` 直接运行一段沙箱 Lua 脚本。

```bash
weft do pane.zoom          # 别名：toggle_zoom
weft do pane.undo_close    # 别名：undo_close
weft do client.tab.new
weft do client.unread.next
weft do pane.swap_next
weft do weft.terminal.clear
weft do --lua "weft.client.queue('pane.split', { direction = 'right' })"
```

### `weft send`
向终端窗格写入文本或括号粘贴内容（`--paste`）。若不提供文本参数则读取 stdin；添加 `--newline` 或 `--enter` 发送换行/回车。

面向 Agent 窗格时，可使用 `--submit` 或 `--submit-now` 走单窗格 FIFO **提示词队列（Prompt Queue）**（`weft.terminal.queue_prompt`）：

- `--submit`：窗格空闲时立即发送；窗格处于 `working` 或 `blocked` 时自动排队，并在当前轮次结束时按顺序自动派发。
- `--submit-now`：即使处于 `working` 状态也立即发送，但如果窗格处于 `blocked` 等待审批状态则会拒绝发送并返回冲突错误，防止误触发确认提示。

```bash
weft send -b blk_01j9 --enter "git status"
weft send -b blk_01j9 --submit "Run the full test suite next"
weft send -b blk_01j9 --submit-now "Stop and summarize changes"
```

### `weft send-key`
向终端窗格发送一个或多个命名按键（如 `ctrl+c`、`enter`、`escape`、`up`、`ctrl+a`）。

```bash
weft send-key -b blk_01j9 ctrl+c
weft send-key -b blk_01j9 escape
```

### `weft capture`
抓取窗格可见屏幕或回滚缓冲区内容（支持 `--format text|plain|ansi|html|vt|json`、`--ansi`、`--scrollback`、`--lines`、`--trim`）。

```bash
weft capture blk_01j9 --lines 120
weft capture blk_01j9 --scrollback --ansi
```

### `weft kill`
销毁一个或多个会话（按 ID、名称或 1-based 序号）。关闭单个窗格或标签页请使用 `weft block close` 或 `weft window close`。

```bash
weft kill dev
weft kill --session api-refactor
```

### `weft open`
通过已连接的 Weft 客户端打开一个或多个 URL / 文件路径（传入 `--local` 则直接在本机打开）。

```bash
weft open https://localhost:5173
weft open ./coverage.html
```

## 文件传输与端口转发

### `weft cp`
通过分帧二进制流在本地与远程 Weft 服务端之间拷贝文件或目录（`-r`）。远程路径格式为 `HOST:PATH`。

```bash
weft cp prod:/var/log/app.log ./app.log
weft cp -r ./dist prod:/tmp/dist
```

### `weft forward`（别名 `fwd`）
复用当前 Weft 连接进行本地（`-L`）或远程（`-R`）TCP/Unix 端口转发，在前台运行直到按 `Ctrl+C` 终止。

```bash
# 本地端口转发：本机 8080 -> 远端 127.0.0.1:8080
weft forward -L 8080:127.0.0.1:8080

# 远程端口转发：远端 9000 -> 本机 127.0.0.1:3000
weft forward -R 9000:127.0.0.1:3000
```

## 布局与导航

### `weft focus`
聚焦指定窗格或窗口、按方向移动焦点（`left`、`right`、`up`、`down`、`next`、`prev`），或沿焦点历史回退（`--back`）。

```bash
weft focus left
weft focus blk_01ja
weft focus --back
```

### `weft zoom`
切换或显式开启/关闭当前或指定窗格的缩放状态（`--on`、`--off`、`--toggle`）。

```bash
weft zoom
weft zoom blk_01j9 --on
```

### `weft move`
将窗格移动到另一窗格旁（`--beside TARGET --split=right|left|above|below`）、迁移到其他窗口（`--target-window`），或转为浮动图层（`--float`）。

```bash
weft move blk_01j9 --beside blk_01ja --split=right
weft move blk_01j9 --float
```

### `weft swap`
在不重启进程的前提下交换两个窗格在分屏树中的位置。

```bash
weft swap blk_01j9 blk_01ja
```

### `weft resize`
沿指定方向（`left`、`right`、`up`、`down`）调整窗格尺寸，支持 `--amount`（百分比步进，默认 `5`）、`--delta` 或显式 `--ratio`（`0.1`–`0.9`）。

```bash
weft resize --direction right --amount 8
weft resize -b blk_01j9 --direction right --ratio 0.6
```

## 资源对象管理

### `weft session`
管理会话生命周期与撤销恢复（`new`、`ls`/`list`、`inspect`、`rename`、`move`、`kill`、`undo-close`）。

```bash
weft session inspect dev --json
weft session rename dev api-refactor
weft session move api-refactor --index 1
weft session undo-close
```

### `weft tab` / `weft window`
用 `weft tab` 或 `weft window` 管理标签页。可以传入 ID、名称或从 1 开始的序号。重命名时优先使用指定的标签页，其次是调用窗格所属的标签页，最后才是当前活动标签页。也可以写成 `weft rename tab`。

移动标签页和会话时，`--index` 从 1 开始。用 `--to` 跨会话移动时保留目标会话的当前标签，加 `--focus` 可选中移入的标签页。

```bash
weft tab new logs --env MODE=dev
weft tab rename logs "API logs"
weft tab next
weft tab previous
weft tab move "API logs" --before editor
weft tab move "API logs" --to ops --index 1 --focus
weft window focus --next
```

### `weft app`
用 `weft app` 控制桌面应用窗口，用 `weft zoom` 放大单个窗格。有多个图形客户端时，用 `weft client ls` 查看完整 ID，通过 `-C` 或 `WEFT_CLIENT` 选择。客户端需要允许远程控制。`app restore` 还原最大化前的大小，`app fullscreen --off` 退出全屏。

```bash
weft app maximize
weft app restore
weft app fullscreen --on
weft do client.window.fullscreen.toggle
weft app minimize
weft app new
weft client ls
weft -C Weft actions --json
```

### `weft block`
底层窗格检查与生命周期命令（`new`、`ls`/`list`、`inspect`/`info`、`focus`、`types`、`send`、`send-key`、`capture`、`zoom`、`move`、`swap`、`stream`、`call`、`rename`、`close`/`kill`）。

```bash
weft block ls --json
weft block inspect blk_01j9 --json
weft block call blk_01j9 weft.terminal.clear
```

### `weft client`
管理已连接的 GUI / CLI 客户端（`ls`/`list`、`inspect`/`info`、`rename`）。如需向客户端派发 UI 动作，请使用 `weft do -C <client> <action>`。

```bash
weft client ls --json
weft client rename cli_01 macbook-pro
```

## 自动化、Agent 与事件流

### `weft status`
向当前终端窗格显式上报 OSC 7501 程序/Agent 状态（`working`、`blocked`、`done`、`error`、`idle`、`clear`）。存在 `WEFT_SOCKET` 与 `WEFT_BLOCK` 时优先走服务端 RPC，否则输出 OSC 7501（加 `--osc` 强制输出到 stdout）。

```bash
weft status working "Running test suite" --agent claude --progress 60
weft status blocked "Approve migration?" --agent codex
weft status done "Build complete"
weft status clear
```

### `weft agent`
查看支持的 AI 编程 Agent、列出所有会话中活跃的 Agent、管理原生 Hook，或在多 Agent 之间收发收件箱消息（`list`/`ls`、`status`、`hooks print|install|uninstall|status|doctor`、`message`/`msg`、`inbox`）。

```bash
weft agent list
weft agent status --json
weft agent hooks print claude
weft agent hooks install all
weft agent hooks status
weft agent hooks doctor all
weft agent hooks uninstall gemini

# 多 Agent 收件箱消息协作
weft agent message blk_01ja --from reviewer --submit "Please re-run migrations"
weft agent inbox --block blk_01ja --unread --mark-read
```

`weft agent message <target> [--from NAME] [--reply-to ID] [--submit] <text>` 向目标窗格收件箱投递消息并发布 `agent.message` 事件，加上 `--submit` 时还会同步排入目标窗格的 Prompt Queue。`weft agent inbox [--block ID] [--unread] [--mark-read]` 用于查看单个窗格或全局收件箱消息。

### `weft events`
以 NDJSON（`--json`）流式订阅服务端实时事件，覆盖状态变化（`block.status_changed`）、续跑记录（`block.resume_recorded`）、通知（`block.notification`）、工作目录/标题更新与布局变更。

```bash
weft events --type block.status_changed --json
weft events --type block.status_changed,block.notification --json
```

### `weft wait`
等待目标窗格进程退出、窗口/会话关闭，或窗格进入指定程序状态（`--status done,blocked,error,idle`）。

```bash
weft wait blk_01j9 --status done,blocked --timeout 5m
```

### `weft api`
查看并直接调用 `pkg/server` 暴露的原始 JSON-RPC 2.0 方法（`list`/`ls`、`describe`、`call`）。

```bash
weft api list --json
weft api describe session.list
weft api call session.list
weft api session.list '{}'
```

### `weft actions`
列出服务端、Lua 配置、窗格与指定客户端（`-C`）的可用动作及其参数说明。

```bash
weft actions --json
weft do client.tab.rename label=logs
weft do pane.split.down
weft do pane.focus.up
```

## 服务端、配对、配置与工具

### `weft server`
管理持久化 Weft 守护进程（`run`、`start`、`status`、`logs`、`stop [--if-idle]`、`stdio`、`pair`、`install`）。

`run` 与 `start` 可用 `--ws ADDRESS` 与 `--tcp ADDRESS` 监听网络。此类客户端需要 `--token` 或 `WEFT_TOKEN` 设置的令牌，或事先完成配对。建议使用 `WEFT_TOKEN`，因为本机其他用户可以看到命令行参数。`--allow-origin ORIGIN`（可重复，或使用 `WEFT_ALLOW_ORIGIN`）允许该来源的网页连接。

`weft server install ssh://USER@HOST [--label NAME] [--binary PATH] [--dry-run]` 自动探测远端平台、将 `weft` 二进制上传到 `~/.local/bin/weft`、执行 `weft server start --daemon` 启动远端服务并在本地注册主机快捷方式。

```bash
weft server start
weft server status --json
weft server logs -n 100
weft server stop --if-idle
weft server install ssh://ops@10.0.4.12 --label prod
weft server install ssh://ops@10.0.4.12 --dry-run
```

### `weft pair`
通过二维码与 6 位验证码配对移动端或远程设备（`open`、`status`、`confirm`、`reject`、`close`、`ls`/`list`、`remove`/`rm`），也可通过 `weft server pair` 调用。

```bash
weft pair open --ttl 5m
weft pair status
weft pair confirm
weft pair ls
weft pair remove <device-id>
```

### `weft config`
初始化、查看、校验、体检或热重载 `~/.config/weft/init.lua`（`init`、`get`、`check`/`validate`、`doctor`、`reload`、`path`）。

`weft config doctor` 会一站式检查 `init.lua` 语法与键位配置、服务端运行状态、自动 Shell 集成脚本目录以及各编程 Agent 的原生 Hook 安装情况。

```bash
weft config init
weft config path
weft config get
weft config get dark_theme
weft config check
weft config doctor
weft config reload
```

### `weft import`
从 Ghostty、Kitty 或 Alacritty 配置文件导入终端设置（字体、配色主题、光标、透明度、Option 键、回滚缓冲、内边距与剪贴板策略）并生成 Weft Lua 配置（`ghostty`、`kitty`、`alacritty`）。默认打印生成的 Lua 片段，加上 `--apply` 直接追加到 `~/.config/weft/init.lua`。

```bash
weft import ghostty
weft import ghostty --apply
weft import kitty --path ~/.config/kitty/kitty.conf --apply
weft import alacritty --apply
```

### `weft keymap`
查看从 `init.lua` 解析出的生效快捷键、模式、配置文件路径、代数与 SHA-256 哈希。

```bash
weft keymap
weft keymap --mode repeat
```

### `weft hosts`
管理常用远程主机快捷方式（`ls`/`list`、`add`、`edit`、`check`、`remove`/`rm`）。

```bash
weft hosts ls
weft hosts add prod ssh://ops@10.0.4.12
weft hosts edit prod --label staging
weft hosts check staging
weft hosts remove staging
```

### `weft whoami`
显示调用者身份、服务端地址、PID、版本以及当前会话/窗口/窗格上下文。

```bash
weft whoami --json
```

### `weft terminfo`
查看或安装终端类型定义（`status`、`show`、`setup`/`install`）。

```bash
weft terminfo status
weft terminfo setup
```

### `weft completion`
生成 `bash`、`zsh` 或 `fish` 的命令行补全脚本。

```bash
weft completion zsh > "${fpath[1]}/_weft"
```

### `weft skill`
检测 Agent 并安装 Skill。Claude Code 和 Codex 还会安装 `SessionStart` Hook。用 `--agent` 选择目标，可重复指定。Codex 用户需在 `/hooks` 中核对并信任命令。

```bash
weft skill setup --dry-run
weft skill setup --agent codex --agent claude
weft skill status --json
weft skill show
weft skill remove --dry-run
```

### `weft version`
打印 CLI 版本、Commit、构建时间、API 修订号（`weft.v1`）与 Go 运行时版本。

```bash
weft version --json
```
