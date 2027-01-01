---
title: Quick Start
description: Install Weft, start the persistent server daemon, launch the native GUI app, and create your first multiplexed session.
---

Get Weft running on macOS, Linux, Windows, iOS, Android, or Web/WASM in a few minutes.

## Install

Install the desktop app on macOS, Debian, Ubuntu or Arch Linux:

```bash
curl -fsSL https://github.com/nsgo-dev/nsgo-terminal/releases/latest/download/install.sh | sh
```

On Windows, run this in PowerShell:

```powershell
irm https://github.com/nsgo-dev/nsgo-terminal/releases/latest/download/install.ps1 | iex
```

Or download the app, including an AppImage for other Linux distributions, from [GitHub Releases](https://github.com/nsgo-dev/nsgo-terminal/releases/latest).

Then install the `weft` CLI on macOS or Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/nsgo-dev/nsgo-terminal/main/scripts/install.sh | sh
```

On Windows x64, unpack `weft_windows_amd64.zip` from the release into a directory on your `PATH`. v0.1.2 has no Windows arm64 CLI.

:::note[Why install the CLI]
With the CLI installed, the app leaves sessions to a background server, so they go on after you quit the app. Without it, the app runs the server itself, and sessions end with the app. Quit and reopen the app after installing the CLI.

Update the app and the CLI together, then run `weft server stop`: a running server stays on the old version. This ends open sessions.
:::

### Build from Source

You need Go 1.27.5 or newer, but no C compiler. The iOS, Android and web clients are not in v0.1.2, so build them this way for now.

```bash
git clone https://github.com/nsgo-dev/nsgo-terminal.git
cd nsgo-terminal

# Build the CLI and install it to ~/.local/bin
make install-cli
```

Verify the installation:

```bash
weft version
```

## Start the Persistent Server

Start the background Weft daemon. The server listens on a user-scoped Unix domain socket by default (and can also expose TCP or WebSocket endpoints):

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

Every WebSocket and TCP connection needs a credential, also from the same computer: a paired device, or the token the server was started with. Set one as `WEFT_TOKEN` for the server and its clients, or [pair each device](mobile.md). The Unix socket and SSH need none.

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

Open the installed app, or run it from the source checkout as below. On desktop, it starts or attaches to your local Weft server and listens on WebSocket port `7502` for mobile QR pairing:

### macOS, Linux, and Windows

```bash
# Run the desktop app or build for a specific platform
go tool nsgo dev ./apps/terminal
make build-macos
make build-windows
make build-linux
```

### Web / WASM

Run the Weft client directly in any modern browser connected to your server's WebSocket endpoint:

```bash
go tool nsgo dev -target web ./apps/terminal
make build-web
```

A server refuses web pages it does not know. Start it with the origin that serves the client, then open the client with `?server=ws://HOST:7502&token=TOKEN`:

```bash
WEFT_TOKEN=TOKEN weft server start --ws 0.0.0.0:7502 --allow-origin https://weft.example.com
```

### iOS & Android

```bash
# iOS device and simulator builds require Xcode 26 or later
make build-ios
(cd apps/terminal && go tool nsgo build -target ios_simulator)
make build-android
```

Pair your phone via **Settings → Devices** (or the toolbar **Pair** button) on desktop, or by running `weft pair open`. See [Mobile & QR Pairing](mobile.md).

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

See [Lua Configuration](config.md) for `weft.setting`, `weft.bind`, `weft.mode`, and `weft.action`.
