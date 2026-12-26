---
title: CLI Reference
description: Complete reference for every Weft CLI subcommand, global connection flag, and JSON automation interface.
---

The `weft` CLI controls local and remote Weft servers over the JSON-RPC control protocol. Every command supports structured `--json` output for scripting and AI coding agents.

## Global Flags

| Flag | Environment | Description |
| --- | --- | --- |
| `--socket <path>` | `WEFT_SOCKET` | Connect to a specific Unix domain socket |
| `-S, --server <uri>` | `WEFT_SERVER` / `WEFT_HOST` | Connect to a saved host label or URI (`unix://`, `tcp://`, `ws://`, `wss://`, `ssh://`) |
| `--token <secret>` | `WEFT_TOKEN` | Token for `tcp://`, `ws://` and `wss://` servers, including those on this computer |
| `-C, --client <id\|label>` | — | Target client ID or label |
| `-s, --session <id\|name>` | `WEFT_SESSION` | Target session ID, label, or 1-based index |
| `-w, --window <id\|name>` | `WEFT_WINDOW` | Target window (tab) ID, label, or 1-based index |
| `-b, --block <id\|name>` | `WEFT_BLOCK` | Target block (pane) ID, label, or 1-based index |
| `--json` | — | Emit machine-readable JSON output |
| `--autostart` / `--no-autostart` | — | Auto-start local daemon when connecting to a local Unix socket (default: true) |
| `--timeout <dur>` | — | RPC request timeout (default: `10s`) |
| `--color <mode>` | `NO_COLOR` | Color output: `auto`, `always`, or `never` |
| `-v, --verbose` | — | Enable verbose diagnostic output |

## Workspace & Execution

### `weft new`
Create a new session (alias of `weft session new`) and optionally run an initial command.

```bash
weft new --name backend --cwd ~/api -- go run ./cmd/server
```

### `weft ls` (alias `list`)
List active sessions, window/block counts, labels, and status summaries.

```bash
weft ls
weft ls --json
```

### `weft run`
Run a command in a new window/block. Pass `--wait` to wait until the process exits and report its exit code, or `--keep-open` to keep the pane open after exit until Enter is pressed.

```bash
weft run --wait --dir ~/project --label tests -- go test -race ./...
weft run --keep-open --dir ~/project -- make build
```

### `weft exec`
Execute a command synchronously inside an existing shell pane via `weft.terminal.exec`, printing captured output and returning the command's exact exit code (`--timeout-sec`, default `60`).

```bash
weft exec -b blk_01j9 -- go test ./pkg/...
weft exec -b blk_01j9 --timeout-sec 120 --json -- make check
```

### `weft pane`
Concise pane command group for executing commands and managing blocks (`run`/`exec`, `list`/`ls`, `capture`, `split`, `close`). `weft pane run` and `weft pane exec` are aliases of `weft exec`.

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
Split the focused or target block into a binary split tree node (`--split=right|left|above|below|up|down|auto`, `--ratio`, `--dir`/`--cwd`, `--float`).

```bash
weft split --split=right --ratio 0.45 --cwd ~/project
```

### `weft recipe`
Manage reusable workspace layout templates (`list`/`ls`, `save`, `open`/`apply`, `delete`/`rm`). Ships with built-in starter recipes (`agent-dev`, `agent-review`, `web-preview`) and stores user recipes in `~/.config/weft/recipes/<name>.json`.

```bash
weft recipe list
weft recipe open agent-dev --dir ~/project
weft recipe open web-preview --new-session
weft recipe save my-stack --description "API, worker, and diff pane"
weft recipe delete my-stack
```

### `weft browser`, `weft diff`, `weft view`, `weft markdown`
Open built-in non-terminal split panes alongside your terminals (`--split right|down`, default `right`):

- `weft browser open <url> [--split right|down]` — open a native WebView browser pane (defaults to `http://127.0.0.1:3000`).
- `weft diff [--staged|--branch] [--split right|down] [--dir PATH]` — open a live Git Diff viewer (defaults to unstaged changes).
- `weft view <file> [--split right|down]` — open a read-only file viewer with line numbers (`.md` / `.markdown` files automatically use Markdown preview).
- `weft markdown <file> [--split right|down]` — open a rendered Markdown preview pane.

```bash
weft browser open http://localhost:5173 --split right
weft diff --staged
weft view ./pkg/server/server.go --split down
weft markdown ./README.md
```

### `weft do`
Perform a named server, client (`-C`), or Lua action, or evaluate an inline sandboxed Lua snippet via `--lua`.

```bash
weft do pane.zoom          # alias: toggle_zoom
weft do pane.undo_close    # alias: undo_close
weft do client.tab.new
weft do client.unread.next
weft do pane.swap_next
weft do weft.terminal.clear
weft do --lua "weft.client.queue('pane.split', { direction = 'right' })"
```

### `weft send`
Write text or bracketed paste (`--paste`) input to a terminal block. Reads stdin if no text is provided. Add `--newline` or `--enter` to send a line ending.

For agent panes, pass `--submit` or `--submit-now` to route through the per-pane FIFO **Prompt Queue** (`weft.terminal.queue_prompt`):

- `--submit` submits immediately when the pane is idle, or queues the prompt while `working`/`blocked` and flushes automatically on turn completion.
- `--submit-now` submits immediately even while `working`, but refuses with a conflict error while the pane is `blocked` awaiting approval.

```bash
weft send -b blk_01j9 --enter "git status"
weft send -b blk_01j9 --submit "Run the full test suite next"
weft send -b blk_01j9 --submit-now "Stop and summarize changes"
```

### `weft send-key`
Send one or more named keys (`ctrl+c`, `enter`, `escape`, `up`, `ctrl+a`, etc.) to a terminal block.

```bash
weft send-key -b blk_01j9 ctrl+c
weft send-key -b blk_01j9 escape
```

### `weft capture`
Capture the visible screen or scrollback buffer of a block (`--format text|plain|ansi|html|vt|json`, `--ansi`, `--scrollback`, `--lines`, `--trim`).

```bash
weft capture blk_01j9 --lines 120
weft capture blk_01j9 --scrollback --ansi
```

### `weft kill`
Destroy one or more sessions by ID, label, or 1-based index. (To close a single pane or tab, use `weft block close` or `weft window close`.)

```bash
weft kill dev
weft kill --session api-refactor
```

### `weft open`
Open one or more URLs or file paths via a connected Weft client (or directly on the local machine with `--local`).

```bash
weft open https://localhost:5173
weft open ./coverage.html
```

## File Transfer & Tunnels

### `weft cp`
Copy files or directories (`-r`) between the local machine and a remote Weft server over the framed binary stream. Remote paths use `HOST:PATH`.

```bash
weft cp prod:/var/log/app.log ./app.log
weft cp -r ./dist prod:/tmp/dist
```

### `weft forward` (alias `fwd`)
Forward local (`-L`) or remote (`-R`) TCP/Unix ports over the active Weft connection. Runs in the foreground until interrupted (`Ctrl+C`).

```bash
# Local forward: localhost:8080 -> remote 127.0.0.1:8080
weft forward -L 8080:127.0.0.1:8080

# Remote forward: remote:9000 -> local 127.0.0.1:3000
weft forward -R 9000:127.0.0.1:3000
```

## Layout & Navigation

### `weft focus`
Focus a specific block or window, move focus in a direction (`left`, `right`, `up`, `down`, `next`, `prev`), or step back in focus history (`--back`).

```bash
weft focus left
weft focus blk_01ja
weft focus --back
```

### `weft zoom`
Toggle or explicitly enable/disable zoom (`--on`, `--off`, `--toggle`) on the active or specified block.

```bash
weft zoom
weft zoom blk_01j9 --on
```

### `weft move`
Move a block beside another block (`--beside TARGET --split=right|left|above|below`), to another window (`--target-window`), or convert it to a floating layer (`--float`).

```bash
weft move blk_01j9 --beside blk_01ja --split=right
weft move blk_01j9 --float
```

### `weft swap`
Swap the layout positions of two blocks in the split tree without restarting their processes.

```bash
weft swap blk_01j9 blk_01ja
```

### `weft resize`
Resize a pane along a direction (`left`, `right`, `up`, `down`) using `--amount` (percentage points, default `5`), `--delta`, or an explicit `--ratio` (`0.1`–`0.9`).

```bash
weft resize --direction right --amount 8
weft resize -b blk_01j9 --direction right --ratio 0.6
```

## Resource Management

### `weft session`
Manage sessions (`new`, `ls`/`list`, `inspect`, `rename`, `move`, `kill`, `undo-close`).

```bash
weft session inspect dev --json
weft session rename dev api-refactor
weft session move api-refactor --index 1
weft session undo-close
```

### `weft tab` / `weft window`
Use `weft tab` or `weft window` to manage tabs. Pass a tab ID, label or one-based position. When renaming, an explicit tab takes priority over the caller’s pane, then the active tab. `weft rename tab` is also accepted.

For tab and session moves, `--index` starts at 1. Moving with `--to` keeps the destination’s current tab selected unless you pass `--focus`.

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
Control a native desktop window. Use `weft zoom` to enlarge a single pane. With multiple GUI clients, choose the full client ID from `weft client ls` using `-C` or `WEFT_CLIENT`. The app must allow remote control. `app restore` reverses maximization. Use `app fullscreen --off` to leave full screen.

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
Low-level block inspection and lifecycle commands (`new`, `ls`/`list`, `inspect`/`info`, `focus`, `types`, `send`, `send-key`, `capture`, `zoom`, `move`, `swap`, `stream`, `call`, `rename`, `close`/`kill`).

```bash
weft block ls --json
weft block inspect blk_01j9 --json
weft block call blk_01j9 weft.terminal.clear
```

### `weft client`
Manage connected GUI/CLI clients (`ls`/`list`, `inspect`/`info`, `rename`). To trigger client-side UI actions, use `weft do -C <client> <action>`.

```bash
weft client ls --json
weft client rename cli_01 macbook-pro
```

## Automation, Agents & Events

### `weft status`
Report explicit OSC 7501 program/agent status (`working`, `blocked`, `done`, `error`, `idle`, `clear`) to the current terminal block. Uses server RPC when `WEFT_SOCKET` and `WEFT_BLOCK` are present; otherwise writes OSC 7501 (or pass `--osc` to always emit OSC 7501 to stdout).

```bash
weft status working "Running test suite" --agent claude --progress 60
weft status blocked "Approve migration?" --agent codex
weft status done "Build complete"
weft status clear
```

### `weft agent`
Inspect supported AI coding agents, list live active agents across all sessions, manage native hooks, or exchange multi-agent inbox messages (`list`/`ls`, `status`, `hooks print|install|uninstall|status|doctor`, `message`/`msg`, `inbox`).

```bash
weft agent list
weft agent status --json
weft agent hooks print claude
weft agent hooks install all
weft agent hooks status
weft agent hooks doctor all
weft agent hooks uninstall gemini

# Multi-agent inbox messaging
weft agent message blk_01ja --from reviewer --submit "Please re-run migrations"
weft agent inbox --block blk_01ja --unread --mark-read
```

`weft agent message <target> [--from NAME] [--reply-to ID] [--submit] <text>` stores a message in the target block's inbox, publishes an `agent.message` event, and optionally queues it through the target pane's Prompt Queue when `--submit` is set. `weft agent inbox [--block ID] [--unread] [--mark-read]` lists inbox messages for a block (or across all blocks).

### `weft events`
Stream real-time server pub/sub events as NDJSON (`--json`)—covering block status transitions (`block.status_changed`), resume records (`block.resume_recorded`), notifications (`block.notification`), CWD/title updates, and layout changes.

```bash
weft events --type block.status_changed --json
weft events --type block.status_changed,block.notification --json
```

### `weft wait`
Wait until a target block exits, a window/session closes, or a block reaches a target program status (`--status done,blocked,error,idle`).

```bash
weft wait blk_01j9 --status done,blocked --timeout 5m
```

### `weft api`
Inspect and invoke raw JSON-RPC 2.0 methods exposed by `pkg/server` (`list`/`ls`, `describe`, `call`).

```bash
weft api list --json
weft api describe session.list
weft api call session.list
weft api session.list '{}'
```

### `weft actions`
List server, Lua config, block, and client (`-C`) actions with their descriptions and parameter schemas.

```bash
weft actions --json
weft do client.tab.rename label=logs
weft do pane.split.down
weft do pane.focus.up
```

## Daemon, Pairing, Config & Utilities

### `weft server`
Manage the persistent Weft daemon (`run`, `start`, `status`, `logs`, `stop [--if-idle]`, `stdio`, `pair`, `install`).

`run` and `start` take `--ws ADDRESS` and `--tcp ADDRESS` to listen on the network. Clients there need the token set with `--token` or `WEFT_TOKEN`, or must be paired. Prefer `WEFT_TOKEN`, since other users of the computer can read command lines. `--allow-origin ORIGIN` (repeatable, or `WEFT_ALLOW_ORIGIN`) lets web pages from that origin connect.

`weft server install ssh://USER@HOST [--label NAME] [--binary PATH] [--dry-run]` probes the remote host, uploads the `weft` binary to `~/.local/bin/weft`, starts `weft server start --daemon`, and registers the host shortcut locally.

```bash
weft server start
weft server status --json
weft server logs -n 100
weft server stop --if-idle
weft server install ssh://ops@10.0.4.12 --label prod
weft server install ssh://ops@10.0.4.12 --dry-run
```

### `weft pair`
Pair mobile and remote devices via QR code and 6-digit verification (`open`, `status`, `confirm`, `reject`, `close`, `ls`/`list`, `remove`/`rm`). Also accessible as `weft server pair`.

```bash
weft pair open --ttl 5m
weft pair status
weft pair confirm
weft pair ls
weft pair remove <device-id>
```

### `weft config`
Initialize, inspect, validate, audit, or reload `~/.config/weft/init.lua` (`init`, `get`, `check`/`validate`, `doctor`, `reload`, `path`).

`weft config doctor` audits `init.lua` syntax and bindings, running server status, automatic shell integration scripts, and native agent hook installation across supported coding agents.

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
Import terminal settings (font, theme, cursor, opacity, option-as-meta, scrollback, padding, clipboard) from Ghostty, Kitty, or Alacritty into Weft Lua settings (`ghostty`, `kitty`, `alacritty`). Prints the generated Lua snippet by default, or appends it to `~/.config/weft/init.lua` when `--apply` is passed.

```bash
weft import ghostty
weft import ghostty --apply
weft import kitty --path ~/.config/kitty/kitty.conf --apply
weft import alacritty --apply
```

### `weft keymap`
Display active keybindings, modes, config path, generation, and SHA-256 hash resolved from `init.lua`.

```bash
weft keymap
weft keymap --mode repeat
```

### `weft hosts`
Manage saved remote host shortcuts (`ls`/`list`, `add`, `edit`, `check`, `remove`/`rm`).

```bash
weft hosts ls
weft hosts add prod ssh://ops@10.0.4.12
weft hosts edit prod --label staging
weft hosts check staging
weft hosts remove staging
```

### `weft whoami`
Display caller identity, server endpoint, PID, version, and active session/window/block context.

```bash
weft whoami --json
```

### `weft terminfo`
Inspect or install the terminal info definition (`status`, `show`, `setup`/`install`).

```bash
weft terminfo status
weft terminfo setup
```

### `weft completion`
Generate shell completion scripts for `bash`, `zsh`, or `fish`.

```bash
weft completion zsh > "${fpath[1]}/_weft"
```

### `weft skill`
Detect agents and install the skill. Claude Code and Codex also get a `SessionStart` hook. Repeat `--agent` to select specific agents. Review and trust the command in Codex with `/hooks`.

```bash
weft skill setup --dry-run
weft skill setup --agent codex --agent claude
weft skill status --json
weft skill show
weft skill remove --dry-run
```

### `weft version`
Print CLI version, commit, build timestamp, API revision (`weft.v1`), and Go runtime version.

```bash
weft version --json
```
