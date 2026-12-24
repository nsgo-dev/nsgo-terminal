---
title: 简介
description: Weft 概览——基于 NSGo 与 libghostty-vt 打造的跨平台持久化服务端-客户端终端复用器。
---

**Weft** 是基于 [NSGo](https://github.com/nsgo-dev/nsgo) 与 `libghostty-vt` 构建的跨平台、服务端-客户端架构终端模拟器与持久化复用器。它将长生命周期的终端会话与所有 GUI、CLI 客户端解耦，让 Shell、构建任务和 AI 编程 Agent 在窗口关闭、网络切换和跨设备接入时持续运行。

## 为什么选择 Weft？

传统终端模拟器将 UI 进程与 PTY 强绑定——关闭窗口就会终止所有子进程。而 `tmux` 等传统终端复用器虽然解决了持久化问题，却不得不引入嵌套转义序列转译，既缺乏原生桌面/移动端体验，也缺少面向 AI Agent 的结构化状态与控制接口。

Weft 用一套纯 Go 零 cgo 架构将两者合二为一：

- **持久化服务端守护进程（`weft server`）与快照恢复**：统一托管所有 PTY、二分分屏树、浮动图层、回滚缓冲区与 OSC/Agent 状态流，支持多客户端实时镜像同步，并在重启后恢复分屏布局与暗化历史回滚上下文。
- **原生 `libghostty-vt` 仿真与自动 Shell 集成**：完整支持现代终端协议（24 位真彩色、Kitty 图形与键盘协议、同步刷新、超链接、宽字符字素簇），全平台零 cgo；并为 `zsh`、`bash`、`fish` 自动注入免改 dotfiles 的 OSC 133 + OSC 7 Shell 集成（可通过 `WEFT_SHELL_INTEGRATION=0` 退出）。
- **8 款 AI Agent 实时检测、提示词队列与注意力管理**：内置零配置检测（`pkg/agent`）覆盖 Claude Code、Codex、Gemini CLI、OpenCode、Aider、Goose、Amp 与 Cursor Agent，支持原生 Hook、OSC 7501/26/99/7577、桌面/移动端一键 **允许（`y`）** / **拒绝（`n`）**、单窗格 FIFO 提示词队列（`weft send --submit`）、多 Agent 收件箱（`weft agent message`）、通知边框环以及 `Cmd+Shift+U` 跳转下一个未读 Agent。
- **内置非终端分屏窗格与实时侧边栏上下文**：在任意分屏树中原生打开 **WebView 浏览器**（`weft browser`）、实时 **Git Diff**（`weft diff`）、**Markdown 预览**（`weft markdown`）与 **文件查看器**（`weft view`）；侧边栏实时展示 Git 分支/脏状态与可点击的 **监听端口**（点击即开内置浏览器分屏），并支持拖拽重排会话与标签页。
- **工作区模板、Quick Terminal 与效率工具**：支持可复用布局模板（`weft recipe`，内置 `agent-dev`、`agent-review`、`web-preview`）、桌面全局下拉 Quick Terminal（`Alt+\``）、菜单栏托盘图标、远程控制守卫（`allow_remote_control`）、Terminal Inspector、命令片段（Snippets）、Quick-Select、广播输入、只读锁定、布局预设与 Vim 复制模式。
- **可编程 Lua 5.1 配置与配置导入**：在 `~/.config/weft/init.lua` 中配置实时生效选项（`weft.setting`）、和弦快捷键（`ctrl+a>|`）、独占模式（`repeat`）、Ghostty 配色主题与 JSON-RPC 自定义动作，并支持通过 `weft import` 一键导入 Ghostty、Kitty 或 Alacritty 配置。
- **多传输协议互联**：本地走 Unix Domain Socket，远程支持 TCP、WebSocket（`ws://` / `wss://` 配合扫码配对与单设备 Bearer Token）以及桌面端 OpenSSH stdio 桥接（`ssh -T ... weft server stdio`），内置远端一键部署（`weft server install`）、端口转发（`weft forward`）与文件传输（`weft cp`）。

## 跨平台支持

服务端、传输层、布局引擎、Lua 虚拟机与 NSGo 图形界面均为 **纯 Go 零 cgo** 实现，覆盖所有主流平台：

| 平台 | 形态 | 主要传输方式 |
| --- | --- | --- |
| **macOS**（Apple Silicon 与 Intel） | NSGo 原生桌面端 + `weft` CLI 与服务端 | Unix Socket、OpenSSH（`ssh://`）、TCP、WebSocket |
| **Linux**（amd64 与 arm64） | NSGo 原生桌面端 + 无头 `weft server` | Unix Socket、OpenSSH（`ssh://`）、TCP、WebSocket |
| **Windows**（amd64 与 arm64） | NSGo 原生桌面端 + `weft` CLI 与服务端 | 命名管道 / TCP、OpenSSH（`ssh://`）、WebSocket |
| **iOS**（iPhone 与 iPad） | NSGo 原生触控客户端 | WebSocket（`ws://` / `wss://` + 扫码配对与 Token） |
| **Android**（arm64） | NSGo 原生触控客户端 | WebSocket（`ws://` / `wss://` + 扫码配对与 Token） |
| **Web / WASM** | 浏览器端 NSGo 客户端 | WebSocket（`ws://` / `wss://`） |

:::tip[一个服务端，多块屏幕实时同步]
macOS 桌面端、通过 WebSocket 配对连接的手机和平板以及后台自动化 CLI 可以同时附着到同一个 Weft 会话。每个客户端均通过 `base/terminal.Mirror` 实时同步终端帧状态。
:::

## 核心概念

Weft 将工作区抽象为四个层次：

1. **Session（会话）**：命名工作区容器（例如 `api-refactor` 或 `prod-ops`），包含独立的工作目录、环境变量和窗口列表。
2. **Window（窗口 / 标签页）**：会话内的标签页，持有一棵平铺窗格的二分分屏树以及可选的浮动悬浮图层。
3. **Block（窗格 / 块）**：由 PTY（或内置 Browser、实时 Git Diff、Markdown、File Viewer 窗格）驱动的独立表面，拥有唯一 ID（如 `blk_01j9`）、独立的 `libghostty-vt` 镜像状态、当前目录、Git 分支状态、标题、提示词队列与实时程序/Agent 状态。
4. **Client（客户端）**：通过 JSON-RPC 控制协议和分帧二进制数据流接入的任意 GUI 窗口、CLI 命令或自动化 Agent。

## 下一步

- 阅读[快速开始](quick-start/)，安装 Weft、启动服务端并创建第一个会话。
- 查看[移动端与扫码配对](mobile/)，将 iOS 或 Android 设备快速接入桌面端。
- 查阅[CLI 参考](cli/)，了解全部子命令与 `--json` 自动化参数。
- 通过[Lua 配置与快捷键](config/)定制实时配置、和弦键位、独占模式与 Ghostty 主题。
- 查看[AI Agent 集成与 OSC 7501](agents/)，启用 8 款 Agent 状态监测与原生 Hook。
- 深入[架构与终端镜像](architecture/)，理解服务端镜像、传输层与零 cgo 设计。
- 用同一套 Go 包[构建自己的终端应用](embed/)。
