---
title: 快速开始
description: 安装 Weft、启动持久化服务端守护进程、运行原生跨平台 GUI 应用并创建你的第一个复用会话。
---

几分钟内即可在 macOS、Linux、Windows、iOS、Android 或 Web/WASM 上运行 Weft。

## 环境要求

- **Go 1.24+**（纯 Go 构建，无需 C 编译器或 `CGO_ENABLED=1`）
- **NSGo 工具链**（`go tool nsgo`，已通过 `go.mod` 自动管理）

## 安装 CLI 与服务端

克隆仓库并编译统一的 `weft` CLI 与持久化服务端二进制：

```bash
git clone https://github.com/nsgo-dev/weft-app.git
cd weft-app

# 编译纯 Go 零 cgo 的 CLI 与无头服务端二进制
CGO_ENABLED=0 go build -o ./bin/weft ./cmd/weft

# 可选：安装到 PATH
go install ./cmd/weft
```

验证安装结果：

```bash
weft version
```

## 启动持久化服务端

在后台启动本地 Weft 守护进程。macOS 与 Linux 默认监听用户级 Unix Domain Socket，同时支持开启 TCP 或 WebSocket 端口：

```bash
# 后台启动本地服务端
weft server start

# 查看运行状态、PID 与 Socket 路径
weft server status
```

:::note[隔离实例与自定义 Socket]
在开发或运行测试时，请使用 `--socket /path/to/weft.sock` 或设置 `WEFT_SOCKET` 环境变量，避免与个人日常会话冲突。
:::

### 开启 WebSocket 或通过 SSH 远程接入

如需从移动端（iOS / Android）或 Web/WASM 客户端接入（桌面端 GUI 默认在 **`7502`** 端口启动内置 WebSocket 监听）：

```bash
# 前台运行无头服务端，同时监听 Unix Socket 与 WebSocket（默认端口 7502）
weft server run \
  --socket ~/.local/share/weft/server.sock \
  --ws 0.0.0.0:7502
```

所有 WebSocket 与 TCP 连接都需要凭据，来自本机的连接也不例外：可以是已配对的设备，或服务端启动时指定的令牌。请为服务端和客户端设置相同的 `WEFT_TOKEN`，或[逐台配对设备](mobile/)。Unix Socket 与 SSH 不需要凭据。

在桌面端访问远程 Linux/macOS 主机时无需暴露额外端口——`weft --server ssh://user@hostname`（或设置 `WEFT_SERVER=ssh://user@hostname`）会调用本机 OpenSSH 客户端通过 `ssh -T user@hostname weft server stdio` 桥接流量。

## 创建第一个会话

使用 CLI 创建会话、分屏并查看当前状态：

```bash
# 在当前目录创建名为 dev 的会话
weft new --name dev --cwd .

# 向右分屏创建一个新窗格
weft split --split=right

# 列出所有会话
weft ls
```

## 启动原生 GUI 客户端

从 `apps/terminal` 启动 NSGo 原生应用。桌面端会自动启动或附着到本地 Weft 服务端，并在 `7502` 端口开放移动端扫码配对：

### macOS、Linux 与 Windows

```bash
# 通过 NSGo 直接运行原生桌面端
go tool nsgo run ./apps/terminal

# 或打包独立原生应用
go tool nsgo build ./apps/terminal
```

### Web / WASM

在浏览器中运行完整 Weft 客户端并通过 WebSocket 镜像连接服务端：

```bash
go tool nsgo run --target wasm ./apps/terminal
```

服务端会拒绝未知来源的网页。启动时请指定托管客户端的来源（origin），再用 `?server=ws://HOST:7502&token=TOKEN` 打开客户端：

```bash
WEFT_TOKEN=TOKEN weft server start --ws 0.0.0.0:7502 --allow-origin https://weft.example.com
```

### iOS 与 Android

```bash
# 构建 iOS 模拟器或真机应用
go tool nsgo build --target ios ./apps/terminal

# 构建 Android arm64 原生应用（纯 Go 零 cgo）
go tool nsgo build --target android ./apps/terminal
```

在桌面端打开 **设置 → 设备（Settings → Devices）**（或点击工具栏 **配对** 按钮），或运行 `weft pair open` 即可扫码接入手机，详见[移动端与扫码配对](mobile/)。

## Shell 补全与 Agent Hook

安装 terminfo、启用 Shell 自动补全，并按需安装 Claude Code / Codex / Gemini CLI 原生状态 Hook：

```bash
# 安装 terminfo
weft terminfo install

# 启用 Shell 补全（支持 bash / zsh / fish）
source <(weft completion zsh)

# 可选：一键安装 AI 编程 Agent 原生状态 Hook
weft agent hooks install all
```

## 初始化 Lua 配置

生成 `~/.config/weft/init.lua`（或通过 `WEFT_CONFIG` 指定路径）配置 Ghostty 配色主题、字体与和弦快捷键，并执行校验：

```bash
weft config init
weft config check
```

更多关于 `weft.setting`、`weft.bind`、`weft.mode` 与 `weft.action` 的说明请参见[Lua 配置与快捷键](config/)。
