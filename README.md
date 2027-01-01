<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/banner/en-dark.webp">
    <img src=".github/banner/en-light.webp" alt="Weft: persistent terminal sessions on every device" width="100%">
  </picture>
</p>

<p align="center">
  <strong>English</strong> |
  <a href="docs/readme/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-terminal/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-terminal"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev/weft/"><img alt="Website" src="https://img.shields.io/badge/Website-nsgo.dev%2Fweft-0969da"></a>
  <a href="https://nsgo.dev/sponsors/"><img alt="Sponsors" src="https://img.shields.io/badge/Sponsors-nsgo.dev-ea4aaa?logo=githubsponsors&logoColor=white"></a>
</p>

<p align="center">
  A persistent, server-client terminal and multiplexer for macOS, Windows, Linux, iOS, Android and the web, and the Go packages behind it, which you can use to build your own terminal app.
  Built with <a href="https://github.com/nsgo-dev/nsgo">NSGo</a> and <code>libghostty-vt</code>, in pure Go.
</p>

## Features

- With the CLI installed, a background `weft` server owns shells, tabs and splits, so quitting the app never stops them.
- Native apps on macOS, Windows, Linux, iOS, Android and Web/WASM; phones pair with a desktop through a QR code.
- Live status for AI coding agents, with hooks for Claude Code, Codex CLI and Gemini CLI.
- A per-pane prompt queue and an agent inbox, so follow-up prompts wait until an agent is idle.
- Built-in browser, Git diff, Markdown and file viewer panes beside your terminals.
- Lua 5.1 configuration with modal keymaps, workspace recipes and Ghostty, Kitty or Alacritty import.
- Remote servers over SSH, or over TCP and WebSocket with a token or a paired device, with file copy and port forwarding.

## Install

Download the app for your platform from [GitHub Releases](https://github.com/nsgo-dev/nsgo-terminal/releases/latest). v0.1.2 ships these assets with SHA-256 checksums:

| Platform | Release assets |
| --- | --- |
| macOS | DMG and CLI (arm64, x64) |
| Windows | Installer (x64, arm64) and CLI (x64) |
| Linux | Desktop packages and CLI (x64, arm64) |

v0.1.2 has no iOS, Android or web client, so [build them from source](#development) for now. They connect to a Weft server running elsewhere.

Install the CLI too: without it, the app runs the server itself and sessions end when you quit. On macOS or Linux:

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

Run `weft help` for every command; the [guides](https://nsgo.dev/weft/docs/) cover configuration, agents and mobile pairing.

## Build your own terminal app

Weft is built from the Go packages in this repository, and your NSGo app can import the same ones:

| You want | Import |
| --- | --- |
| A finished terminal app under your own name | `pkg/app` |
| Terminals with tabs and splits inside your own app | `pkg/workspace` |
| Only the server, client, protocol or layout | The other packages under `pkg/` |

`pkg/app` and `pkg/workspace` are not in v0.1.2, so get them from `main`:

```sh
go get github.com/nsgo-dev/nsgo-terminal@main
go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo
```

A complete terminal app takes one call. It keeps its own configuration, server and data, apart from the user's Weft:

```go
package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

func main() {
	app.Run(app.Options{Name: "Acme Terminal", ID: "acme-terminal"})
}
```

You can add commands and panes, set the default theme and turn features off through `app.Options`.

To place terminals beside your own UI, add a workspace. It has tabs, nested splits, floating panes, find and shortcuts:

```go
func Root(cx *core.Scope) core.Node {
	terminals := workspace.New(cx, workspace.Options{AutoFocus: true})
	return core.View{
		Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
		Children: []core.Node{sidebar(terminals), terminals.View()},
	}
}
```

Panes run the user's shell by default. Set `Options.Open` to connect them to any `io.ReadWriteCloser` instead, such as a session on a remote server. This also works on phones and the web.

Read the [embedding guide](https://nsgo.dev/weft/docs/embed/) for sessions, saved layouts and settings. Run `go tool nsgo dev` in [`examples/minimal`](examples/minimal) or [`examples/embedded`](examples/embedded) to try each one.

## Development

Requires Go 1.27.5. iOS builds need a Mac with Xcode 26 or later.

```sh
make install-cli    # build the weft CLI into ~/.local/bin
make test-all       # cross-platform go vet, race tests and headless NSGo UI tests
make test-macos     # native macOS visual acceptance suite
```

Run the app from source with `go tool nsgo dev` in `apps/terminal`, or an example in its directory. Build a platform package with `make build-macos`, `build-windows`, `build-linux`, `build-android`, `build-ios` or `build-web`.

Read [ARCHITECTURE.md](ARCHITECTURE.md) before changing code, and [AGENTS.md](AGENTS.md) for project rules.

## Sponsors

<a href="https://blacksmith.sh"><img src=".github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>

## License

Weft is released under the [MIT License](LICENSE).
