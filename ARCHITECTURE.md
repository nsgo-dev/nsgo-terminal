# Weft architecture

Weft is a terminal multiplexer split into a persistent server that owns every PTY and layout, and thin clients that render or script it. The server, CLI, transports and the [NSGo](https://github.com/nsgo-dev/nsgo) GUI all live in one pure-Go module, so the same code runs on desktop, mobile and Web/WASM.

```text
apps/terminal (NSGo GUI)          cmd/weft (CLI)
        |  JSON-RPC + mirror frames     |  JSON-RPC + data streams
        v                               v
            pkg/client: Unix | TCP | WebSocket | SSH stdio
                              |
                              v
  pkg/server: sessions -> windows -> split tree / floating layers -> blocks
              base/terminal.Terminal + Mirror, pkg/osc, pkg/agent, pkg/config
```

## Code map

| Path | Responsibility |
| --- | --- |
| `pkg/protocol` | Resource IDs, JSON-RPC envelopes and binary mirror/data frames shared by server and clients |
| `pkg/layout` | Split-tree and floating-layer geometry, focus and resizing, with no I/O |
| `pkg/osc` | Chunk-safe parser for Weft's OSC extensions (status, resume records, notifications, CWD, titles) |
| `pkg/agent` | Coding-agent detection and hook installation for Claude Code, Codex CLI and Gemini CLI |
| `pkg/shellint` | Shell integration injected into zsh, bash and fish |
| `pkg/sysinfo` | Git branch state and listening-port inspection for panes |
| `pkg/config` | Sandboxed Lua 5.1 `init.lua`, keymap matcher, recipes and config import |
| `pkg/server` | The daemon: PTYs, block creators, JSON-RPC methods, events, pairing and workspace snapshots |
| `pkg/client` | Transports and `MirrorConn`, which feeds server frames into `base/terminal` |
| `pkg/cli`, `cmd/weft` | The `weft` CLI and the headless server binary |
| `pkg/workspace` | Embeddable component: tabs, splits and floating panes over sessions the host app opens |
| `pkg/app` | Ready-made terminal app with a name, features, commands and panes of the caller's |
| `internal/state` | The UI's store, actions and backends, shared by both packages |
| `internal/*` | Views, themes, strings and startup that hosts use only through `pkg/workspace` and `pkg/app` |
| `apps/terminal` | Weft itself: the options it passes to `pkg/app`, its icons and its UI tests |
| `examples` | One runnable app for each of the two packages |
| `apps/website` | Project website (TanStack Start, Solid, Bun) |
| `docs/public/{en,zh}` | User guides, mirrored in English and Chinese |

## Boundaries

- The server owns all terminal and layout state. Clients render mirror frames and send RPCs; they never own a PTY when connected to a server.
- Every TCP and WebSocket connection presents a token, also from loopback, and web pages connect only from origins the user allowed. Only the Unix socket and SSH rely on the operating system instead.
- `pkg/layout`, `pkg/protocol` and `pkg/osc` stay free of I/O and platform code so every target, including WASM, can use them.
- Everything compiles with `CGO_ENABLED=0` for macOS, Windows, Linux, Android arm64 and `js/wasm`. Platform code uses build tags, as in `internal/launch`.
- Weft gets no private entry into the UI: what it needs that another app could not have belongs in `app.Options`. `internal/state.Store` stays internal, because its fields follow Weft's screens.
- An embedded workspace never writes to disk, starts a server, reads configuration or changes its app's window, menus or badge. Features are turned off by action name in one place, `Store.Allowed`.
- A host's session belongs to the host. Closing its connection detaches, and only `workspace.Options.OnClose` tells the host that the user is done with it; `OnOrphan` tells of one that no pane got in time.
- Lua configuration runs sandboxed. A GUI client refuses UI actions sent by other clients unless the user enables `allow_remote_control`.
- Release signing secrets are used only in `.github/workflows/release.yml`; pull request CI builds unsigned.

## Core flows

**Attach.** The desktop app connects to the local socket. When no server answers, it starts a detached `weft` daemon if the CLI is installed, and an in-process server otherwise (an app built with `pkg/app` detaches its own executable first), so quitting the app keeps sessions alive whenever possible. Mobile and Web clients connect over WebSocket with a per-device token issued by QR pairing. `--standalone` and `--demo` run local PTYs without a server.

**Embedded sessions.** `base/terminal` ends a terminal for good when its connection fails, so `internal/hostconn` stands between the two: it opens the host's session again after a network error and passes on only a real end.

**Terminal output.** The server feeds PTY output into a headless `base/terminal.Terminal`, scans it with `pkg/osc` and `pkg/agent` for status, and fans `Mirror` frames out to every attached client. Each client renders those frames through `MirrorConn`.

**Agent prompts.** Agent status comes from hooks, OSC 7501 or output detection. Prompts sent with `weft send --submit` wait in the block's FIFO queue and are delivered when the agent becomes idle.

## Data and state

| State | Location | Writer |
| --- | --- | --- |
| Server socket | `WEFT_SOCKET`, else `<UserCacheDir>/weft/server.sock` | `pkg/server` |
| Workspace snapshot and paired devices | Beside the socket (`sessions.json`, `paired_devices.json`) | `pkg/server` |
| Configuration | `WEFT_CONFIG`, else `~/.config/weft/init.lua` (`%AppData%\weft` on Windows) | The user; `weft import --apply` |
| Remote hosts | `hosts.list` in the same `weft` config directory (`WEFT_HOSTS_FILE` overrides) | `weft hosts` |

## Verification

`make test-all` vets every package for macOS, Linux, Windows and WASM, runs race tests and runs the headless NSGo UI tests. `make test-macos` runs the visual acceptance suite on a real macOS window. Pull request CI builds all six clients and runs desktop, browser and iPhone simulator boot tests.

Release builds sign Android with `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and optional `ANDROID_KEY_PASSWORD`. iOS uses `IOS_PROVISIONING_PROFILE_BASE64`, `IOS_DISTRIBUTION_P12` and `IOS_DISTRIBUTION_P12_PASSWORD`. Without them, artifacts are marked `-debug-signed.apk` or `-unsigned.ipa`.
