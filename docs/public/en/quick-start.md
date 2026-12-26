---
title: Quick Start
description: Install Weft, start the persistent server daemon, launch the native GUI app, and create your first multiplexed session.
---

Get Weft running on macOS, Linux, Windows, iOS, Android, or Web/WASM in a few minutes.

## Prerequisites

- **Go 1.24+** (pure Go—no C compiler or `CGO_ENABLED=1` required)
- **NSGo toolchain** (`go tool nsgo`, automatically resolved via `go.mod`)

## Install the CLI & Server

Clone the repository and build the unified `weft` CLI and persistent server binary:

```bash
git clone https://github.com/nsgo-dev/weft-app.git
cd weft-app

# Build the CLI & headless server binary (pure Go, zero cgo)
CGO_ENABLED=0 go build -o ./bin/weft ./cmd/weft

# Optionally install to your PATH
go install ./cmd/weft
```

Verify the installation:

```bash
weft version
```

## Start the Persistent Server

Start the background Weft daemon. On macOS and Linux, the server listens on a user-scoped Unix domain socket by default (and can also expose TCP or WebSocket endpoints):

```bash
# Start the local daemon in the background
weft server start

# Check daemon health, PID, and socket path
weft server status
```

:::note[Custom Socket & Isolated Instances]
Use `--socket /path/to/weft.sock` or set `WEFT_SOCKET` when running isolated development or test servers so you never collide with your live personal sessions.
:::

### Exposing WebSocket or Connecting over SSH

To allow mobile (`iOS` / `Android`) or Web/WASM clients to attach over WebSocket (the desktop GUI embeds a WebSocket listener on port **`7502`** by default):

```bash
# Start a headless server listening on Unix socket + WebSocket (default port 7502)
weft server run \
  --socket ~/.local/share/weft/server.sock \
  --ws 0.0.0.0:7502
```

Every WebSocket and TCP connection needs a credential, also from the same computer: a paired device, or the token the server was started with. Set one as `WEFT_TOKEN` for the server and its clients, or [pair each device](mobile/). The Unix socket and SSH need none.

On desktop, you can also attach to remote Linux/macOS hosts over SSH without exposing extra ports—`weft --server ssh://user@hostname` (or `WEFT_SERVER=ssh://user@hostname`) bridges traffic through your local OpenSSH client via `ssh -T user@hostname weft server stdio`.

## Create Your First Session

Use the CLI to create a session, split a pane, and inspect active workspaces:

```bash
# Create a new session rooted in your current project
weft new --name dev --cwd .

# Split the active pane to the right
weft split --split=right

# List all sessions
weft ls
```

## Launch the Native GUI App

Launch the NSGo native application from `apps/terminal`. On desktop, it starts or attaches to your local Weft server and listens on WebSocket port `7502` for mobile QR pairing:

### macOS, Linux, and Windows

```bash
# Run the native desktop GUI via NSGo
go tool nsgo run ./apps/terminal

# Or build a standalone native app bundle
go tool nsgo build ./apps/terminal
```

### Web / WASM

Run the Weft client directly in any modern browser connected to your server's WebSocket endpoint:

```bash
go tool nsgo run --target wasm ./apps/terminal
```

A server refuses web pages it does not know. Start it with the origin that serves the client, then open the client with `?server=ws://HOST:7502&token=TOKEN`:

```bash
WEFT_TOKEN=TOKEN weft server start --ws 0.0.0.0:7502 --allow-origin https://weft.example.com
```

### iOS & Android

```bash
# Build for iOS Simulator or device
go tool nsgo build --target ios ./apps/terminal

# Build for Android arm64 (pure Go, zero cgo)
go tool nsgo build --target android ./apps/terminal
```

Pair your phone via **Settings → Devices** (or the toolbar **Pair** button) on desktop, or by running `weft pair open`. See [Mobile & QR Pairing](mobile/).

## Shell Integration & Agent Hooks

Enable shell completions, install terminfo, and optionally install native status hooks for Claude Code, Codex, and Gemini CLI:

```bash
# Install terminfo entry
weft terminfo install

# Enable shell completions (bash, zsh, or fish)
source <(weft completion zsh)

# Optional: install native AI coding agent status hooks
weft agent hooks install all
```

## Configure Your Keymaps & Settings

Create `~/.config/weft/init.lua` (or point `WEFT_CONFIG` to a custom file) to configure Ghostty themes, font, and prefix chords, then validate it:

```bash
weft config init
weft config check
```

See [Lua Configuration](config/) for `weft.setting`, `weft.bind`, `weft.mode`, and `weft.action`.
