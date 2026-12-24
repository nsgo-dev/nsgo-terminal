<h1 align="center">Weft</h1>

<p align="center">
  <strong>English</strong> |
  <a href="docs/readme/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-terminal/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-terminal"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev"><img alt="Website" src="https://img.shields.io/badge/Website-nsgo.dev-0969da"></a>
  <a href="https://nsgo.dev/sponsors/"><img alt="Sponsors" src="https://img.shields.io/badge/Sponsors-nsgo.dev-ea4aaa?logo=githubsponsors&logoColor=white"></a>
</p>

<p align="center">
  A persistent, server-client terminal and multiplexer for macOS, Windows, Linux, iOS, Android and the web.
  Built with <a href="https://github.com/nsgo-dev/nsgo">NSGo</a> and <code>libghostty-vt</code>, in pure Go.
</p>

## Features

- A background `weft` server owns shells, tabs and splits, so closing or restarting a client never stops them.
- Native apps on macOS, Windows, Linux, iOS, Android and Web/WASM; phones pair with a desktop through a QR code.
- Live status for AI coding agents, with hooks for Claude Code, Codex CLI and Gemini CLI.
- A per-pane prompt queue and an agent inbox, so follow-up prompts wait until an agent is idle.
- Built-in browser, Git diff, Markdown and file viewer panes beside your terminals.
- Lua 5.1 configuration with modal keymaps, workspace recipes and Ghostty, Kitty or Alacritty import.
- Remote servers over TCP, WebSocket or SSH, with file copy and port forwarding.

## Build your own

This repository is both a finished app and a set of Go packages. A complete terminal app under your own name takes one call:

```go
package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

func main() {
	app.Run(app.Options{Name: "Acme Terminal", ID: "acme-terminal"})
}
```

To place terminals beside other UI in an existing NSGo app, use `pkg/workspace`: tabs, nested splits and floating panes whose sessions can come from any `io.ReadWriteCloser`. The [embedding guide](docs/public/en/embed.md) covers both, and [examples](examples) has a runnable app for each.

## Install

Download the app for your platform from [GitHub Releases](https://github.com/nsgo-dev/nsgo-terminal/releases/latest). Each release ships these assets with SHA-256 checksums:

| Platform | Release assets |
| --- | --- |
| macOS | DMG and CLI (arm64, x64) |
| Windows | Installer and CLI (x64, arm64) |
| Linux | Desktop packages and CLI (x64, arm64) |
| Android | arm64 APK |
| iOS | arm64 device IPA |
| Web/WASM | Static client ZIP to serve over HTTP(S) |

The mobile and web clients connect to a Weft server running elsewhere.

To install only the CLI on macOS or Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/nsgo-dev/nsgo-terminal/main/scripts/install.sh | sh
```

## Getting started

1. Open a session and split it:

   ```sh
   weft new dev
   weft split --split=right -- npm run dev
   ```

2. Wire up your coding agents and queue a prompt for the focused pane:

   ```sh
   weft agent hooks install all
   weft send --submit "run the full test suite"
   ```

3. Open a built-in pane or save the layout as a recipe:

   ```sh
   weft browser http://127.0.0.1:4321
   weft recipe save dev-stack
   ```

4. Pair a phone with `weft pair open`, or import an existing config with `weft import ghostty --apply`.

Run `weft help` for every command; the [guides](docs/public/en/index.md) cover configuration, agents and mobile pairing.

## Development

Requires Go 1.27.5. iOS builds need a Mac with Xcode; the website needs Bun.

```sh
make install-cli    # build the weft CLI into ~/.local/bin
make test-all       # cross-platform go vet, race tests and headless NSGo UI tests
make test-macos     # native macOS visual acceptance suite
make website        # typecheck and build the website
```

Run the app from source with `go tool nsgo dev` in `apps/terminal`, or an example in its directory. Build a platform package with `make build-macos`, `build-windows`, `build-linux`, `build-android`, `build-ios` or `build-web`.

Read [ARCHITECTURE.md](ARCHITECTURE.md) before changing code, and [AGENTS.md](AGENTS.md) for project rules.

## Sponsors

<a href="https://blacksmith.sh"><img src=".github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>

## License

Weft is released under the [MIT License](LICENSE).
