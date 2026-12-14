# Weft (NSGo Terminal Multiplexer)

<p align="center">
  <strong>English</strong> |
  <a href="README.zh-CN.md">简体中文</a>
</p>

A cross-platform, server-client terminal emulator and persistent multiplexer built with [NSGo](https://github.com/nsgo-dev/nsgo) and `libghostty-vt`.

## Highlights

- **Server-Client Persistence**: A background `weft` daemon owns PTYs, sessions, tabs, binary split trees, floating layers, scrollback snapshots, and live `base/terminal.Mirror` streams. Close or restart any client without interrupting running shells, builds, or AI coding agents.
- **Native Everywhere (Pure Go, Zero cgo)**: Native GUI on **macOS, Windows, Linux, iOS, Android arm64, and Web/WASM** with desktop Quick Terminal + Menu Bar tray and touch-native iOS/Android pairing via QR code (`weft pair open`).
- **AI Agent Mission Control**:
  - Automatic Shell Integration (zsh, bash, fish) with OSC 133 prompt marks and OSC 7 CWD reporting.
  - Native OSC 7501 Program Status (`working`, `blocked`, `error`, `done`, `idle`), OSC 7577 Resume Records, OSC 99 / 9 / 777 notifications, and OSC 26 progress indicators.
  - Native hooks & live status tracking for **Claude Code, Codex CLI, and Gemini CLI** (`weft agent hooks install all`).
  - **FIFO Prompt Queue** (`weft send --submit` + Desktop Inspector & Mobile Queue composer) so follow-up prompts wait safely while an agent is working or awaiting approval.
  - **Multi-Agent Inbox** (`weft agent message` / `weft agent inbox`), `Cmd+Shift+U` unread alert jump, and one-tap approval bars on desktop & mobile.
- **Built-in Split Panes & Link Routing**: Open localhost URLs and local files directly inside native **Browser (`core.WebView`)**, **Live Git Diff**, **Markdown Preview**, and **File Viewer** split panes via `weft browser|diff|markdown|view`, clicking terminal links, or Finder/Dock file opens.
- **Workspace Recipes & Config Import**: Save and restore multi-pane workspace layouts (`weft recipe save|open`), import existing **Ghostty, Kitty, or Alacritty** configs (`weft import ghostty`), and run diagnostics with `weft config doctor`.
- **Lua 5.1 Configuration & Remote Transport**: Sandboxed `init.lua` with modal chord keymaps, custom actions, `allow_remote_control` guard, Unix/TCP/WebSocket/SSH transport, `weft server install ssh://`, `weft cp`, and `weft forward`.

## Install

### Release packages

The next tagged release will include the following assets and SHA256 checksums. The mobile and browser clients connect to an existing Weft server.

| Platform | Release assets | Local build |
| --- | --- | --- |
| macOS | DMG and CLI (arm64, x64) | `make build-macos` |
| Windows | Installer and CLI (x64, arm64) | `make build-windows` |
| Linux | Desktop packages and CLI (x64, arm64) | `make build-linux` |
| Android | arm64 APK | `make build-android` |
| iOS | arm64 device IPA | `make build-ios` |
| Web/WASM | Static client ZIP to serve over HTTP(S) | `make build-web` |

Local desktop targets build the default architecture for each platform. Use `go tool nsgo build -target ios_simulator` from `apps/terminal` for a simulator build. Both iOS targets require a Mac with Xcode.

### CLI installer (macOS / Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/nsgo-dev/weft-app/main/scripts/install.sh | sh
```

### Build from Source

```sh
make install-cli          # builds pure-Go weft CLI and installs to ~/.local/bin/weft
make doctor               # verify daemon, shell integration, terminfo, and agent hooks
```

### Run Native GUI App

```sh
cd apps/terminal
go tool nsgo dev
```

## CLI Quick Reference

```sh
# Sessions, splits, and in-pane execution
weft server start
weft new dev
weft split --split=right -- npm run dev
weft exec -- go test ./...                  # run inside existing shell pane + capture exit code
weft run --wait --keep-open -- make test    # keep scrollback open after command finishes

# AI agents, prompt queue, and peer messaging
weft agent hooks install all                # wire Claude Code, Codex CLI, and Gemini CLI hooks
weft send --submit "run the full test suite"
weft agent message --from reviewer "tests passed"
weft pair open                              # print QR code for iOS / Android pairing

# Built-in panes, recipes, and config migration
weft browser http://127.0.0.1:4321
weft diff
weft markdown README.md
weft recipe save dev-stack
weft import ghostty --write
```

## Monorepo Structure

```
.
├── pkg/
│   ├── protocol/      # JSON-RPC control protocol, binary mirror/data frames, Weft schema
│   ├── layout/        # Binary split tree & floating layer layout engine
│   ├── osc/           # Streaming OSC 7501 / 7577 / 99 / 26 / 9 / 777 / 7 / 0 / 2 parser
│   ├── shellint/      # Auto-injected zsh / bash / fish shell integration (OSC 133 + OSC 7)
│   ├── sysinfo/       # Live Git branch/dirty & listening port inspection
│   ├── config/        # Sandboxed Lua 5.1 init.lua engine, recipes, Ghostty/Kitty/Alacritty import
│   ├── server/        # Persistent Weft server daemon, PTYs, scrollback snapshots, prompt queue
│   ├── client/        # Multi-transport client (Unix / TCP / WebSocket / SSH) & MirrorConn
│   └── cli/           # Complete Weft CLI with shell completions and agent skill guide
├── cmd/weft/          # Unified Weft CLI & headless server binary
├── apps/
│   ├── terminal/      # Cross-platform NSGo GUI app (macOS, Windows, Linux, iOS, Android, Web)
│   └── website/       # Official bilingual website (nsgo-website / TanStack Start + Solid + Bun)
├── scripts/install.sh # POSIX installer with SHA-256 verification
└── docs/public/{en,zh}# Bilingual documentation
```

## Development & Tests

```sh
make test-all       # 4-platform zero-cgo go vet + -race package/CLI tests + NSGo headless tests
make test-macos     # Native macOS visual acceptance suite
make website        # Build and typecheck bilingual website
```

### CI and release signing

Pull requests build all six clients. CI runs desktop tests, a browser startup test and an iPhone simulator test, and checks the Android APK signature, package ID and native libraries. Release signing secrets are used only in the release workflow.

- Android uses `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and optionally `ANDROID_KEY_PASSWORD` for a separate key password. Without a keystore, the APK is marked `-debug-signed.apk` and uses a temporary key. Updating across different keys requires uninstalling the previous build, which clears its local data.
- iOS uses `IOS_PROVISIONING_PROFILE_BASE64` for `dev.nsgo.weft` with `IOS_DISTRIBUTION_P12` and `IOS_DISTRIBUTION_P12_PASSWORD`. Without a profile, the archive is marked `-unsigned.ipa` and must be signed before device installation.

## License

[MIT](LICENSE)
