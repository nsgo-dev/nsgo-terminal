# Architecture

## Overview

Weft is split into a persistent server (`pkg/server`), a multi-transport client (`pkg/client`), a scriptable CLI (`pkg/cli`, `cmd/weft`), and a cross-platform native GUI (`apps/terminal`) built with [NSGo](https://github.com/nsgo-dev/nsgo).

```
+-----------------------------+     +------------------------------+
|  apps/terminal (NSGo GUI)   |     |       cmd/weft (CLI)         |
|  macOS / Win / Linux / iOS  |     |  34 commands, JSON, scripts  |
|  Android arm64 / Web WASM   |     |                              |
+--------------+--------------+     +--------------+---------------+
               |  MirrorConn (VT frames)           | JSON-RPC / Data
               |  + JSON-RPC + Events              | Streams
               v                                   v
+------------------------------------------------------------------+
|                   pkg/client (Multi-Transport)                   |
|           Unix Socket  |  TCP  |  WebSocket  |  SSH              |
+---------------------------------+--------------------------------+
                                  |
                                  v
+------------------------------------------------------------------+
|                  pkg/server (Persistent Daemon)                  |
|  Sessions -> Windows -> Tiled Tree / Floating Layers -> Blocks   |
|  base/terminal.Terminal + Mirror  |  pkg/osc  |  pkg/config Lua  |
|  Block Creators: weft.terminal.shell, weft.fs, weft.tunnel.*     |
+------------------------------------------------------------------+
```

## Key Subsystems

1. **`pkg/protocol`**: Defines Weft resource IDs (`session:`, `window:`, `layer:`, `block:`, `client:`, `host:`, `ticket:` using UUIDv7), NDJSON/WebSocket JSON-RPC envelopes, and length-prefixed binary frames (`weft.terminal.mirror.v1` and `weft.data.bytes.v1`).
2. **`pkg/layout`**: Pure-Go binary split-tree and floating-layer layout engine supporting aspect-ratio auto splits, nearest-neighbor directional focus, path-addressed interactive divider resizing, recursive leaf-weighted balancing, zoom, swap, move, and Z-ordered floating layers.
3. **`pkg/osc`**: Chunk-safe streaming escape parser extracting OSC 7501 (agent status), OSC 7577 (resume records), OSC 9/777 (notifications), OSC 7 (working directory), and OSC 0/2 (titles) across arbitrary PTY chunk boundaries.
4. **`pkg/config`**: Sandboxed Lua 5.1 engine (`gopher-lua`) executing `init.lua`, tracking `file:line` source locations, SHA-256 hashes, generations, custom Lua actions (`weft.action`, `weft.call`, `weft.client.queue`), and driving a thread-safe modal/chord `Matcher` with HUD hints.
5. **`pkg/server`**: Manages persistent headless `base/terminal.Terminal` instances, fans out `Mirror.Frame()` updates to connected clients, negotiates block ownership & resizing, exposes 50+ JSON-RPC methods, and serves Unix, TCP, WebSocket, and SSH stdio transports. Every TCP and WebSocket connection presents a token, also from loopback, and web pages connect only from origins the user allowed; only the Unix socket and SSH rely on the operating system instead.
6. **`apps/terminal`**: Native NSGo UI wrapping `ui/terminal.View` with a collapsible Sessions/Activity sidebar, tab bar, interactive split-pane workspace, floating layers, Find bar, Vim Copy Mode, Command Palette, Ghostty theme Settings, and Key Sequence Hints HUD.
