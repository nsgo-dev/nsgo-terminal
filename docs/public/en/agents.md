---
title: AI Agent Integration & OSC 7501
description: Zero-config live detection for 8 AI coding agents, multi-signal status fusion, OSC 26/99/7501/7577, Prompt Queue, Notification Ring, multi-agent inbox, and automatic shell integration.
---

Modern development routinely runs multiple AI coding agents across parallel panes. Weft builds agent observability, approval controls, and deterministic CLI orchestration directly into the terminal server (`pkg/agent`, `pkg/osc`, `pkg/server`).

## Zero-Config Live Detection for 8 Coding Agents

Out of the box—without installing plugins or hooks—Weft's built-in detector (`pkg/agent`) tracks live agent activity across every pane and surfaces `Working`, `Blocked`, `Done`, `Error`, and `Idle` states in the desktop sidebar, pane headers, tab indicators, mobile Sessions list, and `weft agent status`.

| Agent | Identifier | Detected Commands | Mode |
| --- | --- | --- | --- |
| **Claude Code** | `claude` | `claude`, `claude-code` | Zero-config + native hooks (`~/.claude/settings.json`) |
| **Codex** | `codex` | `codex` | Zero-config + native hooks (`~/.codex/config.toml`) |
| **Gemini CLI** | `gemini` | `gemini`, `gemini-cli` | Zero-config + native hooks (`~/.gemini/settings.json`) |
| **OpenCode** | `opencode` | `opencode` | Zero-config |
| **Aider** | `aider` | `aider` | Zero-config |
| **Goose** | `goose` | `goose` | Zero-config |
| **Amp** | `amp` | `amp` | Zero-config |
| **Cursor Agent** | `cursor` | `cursor-agent` | Zero-config |

### Multi-Signal Status Fusion

`pkg/agent.Detector` fuses multiple terminal signals into a single debounced `ProgramStatus` stream, prioritized from highest to lowest authority:

1. **Explicit OSC 7501, OSC 26 (Terminal Agent Protocol) & Hooks** (`weft status`, native agent hooks, raw OSC 7501, or OSC 26) — authoritative, with a 15-second grace window so noisy PTY output cannot overwrite explicit state transitions.
2. **OSC 9;4 Native Progress** — ConEmu/Ghostty progress sequences emitted natively by modern CLIs and agents (5-second grace window).
3. **OSC 9 / OSC 99 / OSC 777 Notifications** — desktop notification titles and bodies (including multi-chunk and base64 Kitty OSC 99 notifications) classified into `blocked` (permission/approval prompts), `error`, or `done`.
4. **OSC 0/2 Window Titles & Spinners** — Braille and star spinner runes indicate `working`; steady completion markers (such as `✳`) transition to `done`; reclaiming a shell title returns to `idle`.
5. **OSC 133 Command Marks** — semantic prompt/command boundaries (`A`/`B`/`C`/`D`) injected automatically by Weft's shell integration track command execution and exit codes.
6. **PTY Output Classification** — streaming ANSI-stripped output analysis detects agent banners, interactive approval prompts, failures, and completion cues.

## Native Agent Hooks & One-Tap Approval

For instant, zero-latency transitions on **Claude Code**, **Codex**, and **Gemini CLI**, install Weft's native hooks either from the CLI or in one click from the desktop app.

### Desktop Settings → Agents

Open **Settings → Agents** in the Weft desktop app to view all 8 supported agents, inspect hook status, and click **Install** (or **Install All**) to idempotently merge Weft status hooks into `~/.claude/settings.json`, `~/.codex/config.toml`, and `~/.gemini/settings.json` without touching your existing hooks.

### CLI Hook & Agent Commands

```bash
# List all 8 supported coding agents and their detection modes
weft agent list

# Show currently active coding agents across all sessions
weft agent status
weft agent status --json

# Preview, install, verify, or remove native hooks
weft agent hooks print claude
weft agent hooks install all
weft agent hooks status
weft agent hooks doctor all
weft agent hooks uninstall gemini
```

`weft agent hooks install` and `uninstall` also support `--dry-run`, `--path <file>`, and `--bin <weft-path>`.

### One-Tap Approve / Deny Controls

Whenever a pane enters the `blocked` state (for example, waiting on a tool permission or command approval prompt):

- **Desktop**: The pane header renders inline **Approve (`y`)** and **Deny (`n`)** buttons right next to the status badge.
- **Mobile**: A dedicated **Approval Quick-Reply bar** appears above the terminal with one-tap **Approve (`y↵`)**, **Deny (`n↵`)**, **Enter (`↵`)**, **Esc**, and **Ctrl+C** actions.

## Attention Management: Notification Ring & Jump to Next Unread

When running agents across multiple sessions and tabs, Weft highlights panes that need attention without interrupting your current focus:

- **Notification Ring**: Any `blocked` pane renders a full-perimeter alert border ring, and any unfocused `unread` pane (from a completion, error, or desktop notification) renders an accent border ring. Unread and blocked panes stay undimmed even when `inactive_pane_dimming` is enabled.
- **Jump to Next Unread Agent (`Cmd+Shift+U` / `Ctrl+Shift+U`)**: Press `Cmd+Shift+U` on macOS or `Ctrl+Shift+U` on Linux/Windows (`shift+mod+u`, action `client.unread.next`) to jump across sessions and tabs to the highest-priority pane needing attention (`blocked` → unread `error` → `unread` → `error`). Also available in the Command Palette, Menu Bar Tray menu, and Mobile Tools strip.

## Prompt Queue (`weft send --submit` / `--submit-now`)

Every terminal pane maintains a server-side FIFO **Prompt Queue** (`weft.terminal.queue_prompt`, plus `weft.terminal.queue_list` and `weft.terminal.queue_clear`) so you or an orchestrator can queue follow-up prompts safely while an agent is mid-turn:

- **`weft send --submit`**: Dispatches immediately if the pane is `idle`. If the pane is `working` or `blocked`, the prompt is appended to the pane's FIFO queue (showing a `Queued: N` badge in the pane header) and automatically flushed as soon as the turn finishes (`done` or `idle`).
- **`weft send --submit-now`**: Forces immediate submission even while `working`, **but refuses with a conflict error while the pane is `blocked`** so a queued prompt can never accidentally answer an approval dialog.

```bash
# Queue a follow-up prompt that auto-flushes when the current agent turn completes
weft send -b blk_01j9 --submit "Add regression tests for the new parser"

# Force immediate send while working (still blocked-safe when awaiting approval)
weft send -b blk_01j9 --submit-now "Pause and print current diff summary"
```

## Multi-Agent Inbox (`weft agent message` & `weft agent inbox`)

Agents running in separate panes can exchange structured messages through the Weft server's per-block inbox (retaining up to 128 messages per block and emitting `agent.message` events):

```bash
# Send a message to another agent pane's inbox
weft agent message blk_01ja --from reviewer "Found a race in pkg/server/rpc.go"

# Deliver to inbox and also enqueue directly into the target pane's Prompt Queue
weft agent message blk_01ja --from reviewer --submit "Fix the race in rpc.go and re-run tests"

# Read unread messages for a pane and mark them read
weft agent inbox --block blk_01ja --unread --mark-read
weft agent inbox --json
```

## Automatic Shell Integration (OSC 133 + OSC 7)

On macOS and Linux, Weft automatically injects lightweight shell integration (`pkg/shellint`) for interactive **zsh**, **bash**, and **fish** shells without modifying your dotfiles (`~/.zshrc`, `~/.bashrc`, or `ZDOTDIR`):

- Emits **OSC 133** semantic prompt and command marks (`A`, `B`, `C` with command line, and `D` with exact exit code) to power accurate `working`/`idle` detection and command boundaries.
- Emits **OSC 7** live working-directory updates on every prompt so pane headers, sidebar Git branch badges, and new splits inherit your real CWD.
- Verified via `weft config doctor`. To opt out for a session or globally, set `WEFT_SHELL_INTEGRATION=0` (also accepts `false`, `off`, or `no`).

## Reporting Status Manually (`weft status`)

Custom scripts, CI tasks, and agent hooks can report status with `weft status`. When `WEFT_SOCKET` and `WEFT_BLOCK` are present in the environment, it updates the block directly via server RPC; otherwise (or with `--osc`) it writes an OSC 7501 sequence to the terminal.

```bash
# Mark current pane as working with optional agent name and progress
weft status working "Running integration tests" --agent claude --progress 40

# Request user approval
weft status blocked "Approve schema migration?" --agent codex

# Mark completion or failure
weft status done "All 42 tests passed"
weft status error "Migration failed"

# Clear status back to idle
weft status idle
weft status clear

# Always emit raw OSC 7501 to stdout
weft status working "Building..." --osc
```

## OSC 7501, OSC 26, OSC 99 & OSC 7577 Wire Protocols

### Standard Status Values

| State | Meaning | Indicator |
| --- | --- | --- |
| `idle` | Waiting at a prompt with no active work | Neutral dot |
| `working` | Agent or build tool is actively executing a task | Amber dot |
| `blocked` | Agent needs user confirmation, input, or approval | Alert badge + Notification Ring + one-tap Approve/Deny |
| `error` | Task failed or encountered an error | Red indicator |
| `done` | Task finished cleanly and is ready for review | Green dot |

### OSC 7501 Wire Format

`pkg/osc` accepts JSON, shorthand state-first, or key-value payloads terminated with BEL (`\x07`) or ST (`\x1b\\`):

```bash
# JSON payload (emitted by `weft status --osc`)
printf '\033]7501;{"state":"working","id":"claude","message":"Running tests"}\007'

# Key-value format
printf '\033]7501;state=blocked;message=Approve schema migration?\007'

# Shorthand state-first format
printf '\033]7501;done;All 42 tests passed\007'
printf '\033]7501;clear\007'
```

### OSC 26: Terminal Agent Protocol

Weft parses **OSC 26** key-value status reports (`agent`/`name`, `state`, `session`/`session_id`, `message`, `progress`) and maps states into Weft's `ProgramStatus` (`processing`/`working` → `working`, `awaiting`/`blocked`/`approval` → `blocked`, `done`/`completed` → `done`, `error`/`failed` → `error`, `idle`/`ready` → `idle`):

```bash
printf '\033]26;agent=claude;state=processing;message=Running tests;progress=50\007'
printf '\033]26;agent=claude;state=awaiting;message=Approve file write\007'
```

### OSC 99: Kitty Desktop Notifications

Weft parses **OSC 99** Kitty Desktop Notifications (`i=<id>`, `d=<0|1>` multi-chunk done flag, `p=<title|body>`, `e=<0|1>` base64 decoding) alongside OSC 9 and OSC 777:

```bash
# Single-chunk title notification
printf '\033]99;i=build-1;Build finished\007'

# Multi-chunk title + body notification
printf '\033]99;i=agent-1:d=0:p=title;Claude Code\007'
printf '\033]99;i=agent-1:d=1:p=body;Waiting for tool approval\007'
```

:::note[Additional OSC Extensions]
Alongside OSC 7501, OSC 26, and OSC 99, `pkg/osc` parses **OSC 0/2** (titles), **OSC 7** (live CWD tracking), **OSC 9 / OSC 9;4 / OSC 777** (notifications and native progress), **OSC 52** (clipboard), **OSC 133** (semantic prompt/command marks), and **OSC 7577** (resume records).
:::

### OSC 7577: Agent Resume Records

Programs with resumable conversation IDs can emit **OSC 7577** so Weft attaches structured resume metadata to the block:

```bash
printf '\033]7577;tool=claude;session_id=ses_01j9abc;cwd=/Users/dev/project\007'
```

Inspect saved resume metadata via `weft block inspect <id> --json`.

## Orchestrating Agents with the CLI

Every Weft block injects `WEFT_SESSION`, `WEFT_WINDOW`, `WEFT_BLOCK`, `WEFT_SOCKET`, and `WEFT_SERVER` into its child environment so scripts and agents can inspect their own context with `weft whoami --json`.

### Run and Wait Deterministically

```bash
# Run a command in a new window/block and wait for exit status
weft run --wait --dir ~/project -- go test -race ./pkg/...

# Or wait for a status transition on an existing agent pane
weft wait "$PANE" --status done,blocked,error --timeout 10m
```

### Capture Clean Terminal Output

Read the rendered terminal screen directly from the server's `libghostty-vt` mirror without raw ANSI noise (unless `--ansi` is passed):

```bash
weft capture blk_01j9 --lines 80
weft capture blk_01j9 --scrollback --json
```

### Subscribe to Live Agent Events (`weft events`)

Stream real-time NDJSON events to build dashboards, notification relays, or multi-agent supervisors:

```bash
weft events --type block.status_changed --json
weft events --type block.status_changed,block.resume_recorded,block.notification --json
```

Example `block.status_changed` event payload:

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

## Make agents aware of Weft at startup

Make sure the updated `weft` is on the agent's `PATH`. Preview the affected files before installing. In Codex, review and trust the Weft command in `/hooks`, then start a new session inside a Weft pane.

```bash
weft skill setup --dry-run
weft skill setup
weft skill status --json
weft skill show
```

Setup detects agents by executable or configuration directory. Limit the selection with repeated flags such as `--agent codex --agent claude`. Repeating setup preserves other hooks and settings.

- Claude Code uses `~/.claude/skills/weft/SKILL.md` and `~/.claude/settings.json`. Set `CLAUDE_CONFIG_DIR` to change the root.
- Codex uses `$CODEX_HOME/hooks.json`, defaulting to `~/.codex/hooks.json`. Codex, OpenCode and Pi share `~/.agents/skills/weft/SKILL.md`. OpenCode and Pi get the skill only.
- `--project` installs skills in the repository root or the current directory outside a repository. Only Claude Code receives a project hook in `.claude/settings.local.json`. Use `--dir DIR` or `WEFT_SKILL_DIR` for a standalone skill without hooks.

The `SessionStart` hook returns a short command guide only when it sees a valid `WEFT_BLOCK`. A shared background process can inherit another pane's IDs. Verify targets before acting. The skill loads the full guide on demand from `weft __internal skill`. Manage progress reporting separately with `weft agent hooks`.

Session naming hints default to off. Use `weft skill setup --session-naming` to enable them or `--session-naming=false` to disable them. Omit the flag to keep an existing hook's choice.

Setup protects unrelated skills named weft unless you pass `--force`. Preview removal with `weft skill remove --dry-run`, then run `weft skill remove`. Removing the shared skill affects all three agents that read it.
