# Weft（NSGo 跨平台终端复用器）

<p align="center">
  <a href="README.md">English</a> |
  <strong>简体中文</strong>
</p>

基于 [NSGo](https://github.com/nsgo-dev/nsgo) 与 `libghostty-vt` 构建的跨平台、服务端-客户端分离架构终端模拟器与持久化复用器。

## 核心特性

- **服务端-客户端持久化**：常驻 `weft` 服务端托管所有 PTY、Session、Tab、二叉树分屏、浮动层、回滚缓冲快照以及基于 `base/terminal.Mirror` 的实时镜像流。关闭或重启客户端不会中断后台运行的 Shell、构建任务或 AI 编码代理。
- **全平台原生（纯 Go，零 cgo）**：原生界面覆盖 **macOS、Windows、Linux、iOS、Android arm64 与 Web/WASM**；桌面端内置全局 Quick Terminal 与菜单栏托盘，移动端支持原生扫码配对（`weft pair open`）。
- **AI 编码代理协同中心**：
  - 自动注入 Shell Integration（zsh、bash、fish），支持 OSC 133 命令提示符标记与 OSC 7 工作目录上报。
  - 原生解析 OSC 7501 程序状态（`working`、`blocked`、`error`、`done`、`idle`）、OSC 7577 恢复记录、OSC 99 / 9 / 777 通知与 OSC 26 进度条。
  - 内置 **Claude Code、Codex CLI、Gemini CLI** 原生 Hook 安装与状态感知（`weft agent hooks install all`）。
  - **FIFO 提示词队列**（`weft send --submit` 以及桌面 Inspector / 移动端内联队列输入框），代理忙碌或等待审批时自动排队，空闲后按序派发。
  - **多代理收件箱**（`weft agent message` / `weft agent inbox`）、`Cmd+Shift+U` 跳转未读告警、桌面与移动端一键审批栏。
- **内置功能分屏与链接路由**：通过 `weft browser|diff|markdown|view`、直接点击终端链接或从 Finder/Dock 打开文件，直接在分屏中打开内置 **浏览器（`core.WebView`）**、**实时 Git Diff**、**Markdown 预览** 与 **文件查看器**。
- **工作区配方与配置迁移**：一键保存/恢复多窗格布局配方（`weft recipe save|open`），直接导入 **Ghostty、Kitty、Alacritty** 配置（`weft import ghostty`），并通过 `weft config doctor` 一键体检。
- **Lua 5.1 配置与远程传输**：沙箱化 `init.lua` 支持模态和弦快捷键、自定义动作、`allow_remote_control` 远程控制守卫、Unix/TCP/WebSocket/SSH 传输、`weft server install ssh://`、`weft cp` 与 `weft forward`。

## 安装

### 发布包

下一个带标签的发布版本将包含以下产物及 SHA256 校验文件。移动端与浏览器客户端连接至已有的 Weft 服务端。

| 平台 | 发布产物 | 本地构建 |
| --- | --- | --- |
| macOS | DMG 与 CLI（arm64、x64） | `make build-macos` |
| Windows | 安装包与 CLI（x64、arm64） | `make build-windows` |
| Linux | 桌面安装包与 CLI（x64、arm64） | `make build-linux` |
| Android | arm64 APK | `make build-android` |
| iOS | arm64 真机 IPA | `make build-ios` |
| Web/WASM | 可通过 HTTP(S) 托管的静态客户端 ZIP | `make build-web` |

本地桌面端构建目标对应各平台的默认架构。如需构建 iOS 模拟器版本，请在 `apps/terminal` 目录下运行 `go tool nsgo build -target ios_simulator`。所有 iOS 目标均需配备 Xcode 的 Mac。

### 预编译 CLI（macOS / Linux）

```sh
curl -fsSL https://raw.githubusercontent.com/nsgo-dev/weft-app/main/scripts/install.sh | sh
```

### 从源码构建

```sh
make install-cli          # 编译纯 Go weft CLI 并安装到 ~/.local/bin/weft
make doctor               # 检查服务端、Shell Integration、terminfo 与 Agent Hooks
```

### 运行原生终端 App

```sh
cd apps/terminal
go tool nsgo dev
```

## CLI 常用命令

```sh
# 会话、分屏与现有窗格内执行
weft server start
weft new dev
weft split --split=right -- npm run dev
weft exec -- go test ./...                  # 在现有交互式 Shell 窗格中执行并捕获输出与退出码
weft run --wait --keep-open -- make test    # 命令结束后保留窗格与回滚日志

# AI 代理、提示词队列与跨代理通信
weft agent hooks install all                # 一键接入 Claude Code、Codex CLI、Gemini CLI
weft send --submit "run the full test suite"
weft agent message --from reviewer "tests passed"
weft pair open                              # 生成二维码供 iOS / Android 客户端扫码配对

# 内置分屏、布局配方与配置导入
weft browser http://127.0.0.1:4321
weft diff
weft markdown README.md
weft recipe save dev-stack
weft import ghostty --write
```

## Monorepo 结构

```
.
├── pkg/
│   ├── protocol/      # JSON-RPC 控制协议、二进制镜像/数据帧、Weft 数据模型
│   ├── layout/        # 二叉树分屏与浮动层布局引擎
│   ├── osc/           # 流式 OSC 7501 / 7577 / 99 / 26 / 9 / 777 / 7 / 0 / 2 解析器
│   ├── shellint/      # 自动注入的 zsh / bash / fish Shell Integration（OSC 133 + OSC 7）
│   ├── sysinfo/       # 实时 Git 分支/脏状态与本地监听端口探测
│   ├── config/        # 沙箱化 Lua 5.1 init.lua 引擎、布局配方、Ghostty/Kitty/Alacritty 导入
│   ├── server/        # 常驻 Weft 服务端、PTY、回滚缓冲快照、提示词队列
│   ├── client/        # 多传输客户端（Unix / TCP / WebSocket / SSH）与 MirrorConn
│   └── cli/           # 完整 Weft CLI、Shell 自动补全与 Agent Skill 指南
├── cmd/weft/          # 统一 Weft CLI 与服务端二进制入口
├── apps/
│   ├── terminal/      # 全平台 NSGo 原生桌面/移动/Web 应用
│   └── website/       # 双语官网（nsgo-website / TanStack Start + Solid + Bun）
├── scripts/install.sh # 带 SHA-256 校验的 POSIX 一键安装脚本
└── docs/public/{en,zh}# 中英文文档
```

## 开发与测试

```sh
make test-all       # 四平台零 cgo go vet + -race 包/CLI 测试 + NSGo 无头 UI 测试
make test-macos     # 原生 macOS 视觉与交互验收测试
make website        # 构建并类型检查双语官网
```

### CI 与发布签名

Pull Request 会构建全部六个客户端。CI 会运行桌面端测试、浏览器启动测试与 iPhone 模拟器测试，并校验 Android APK 的签名、包名与原生动态库。发布签名密钥仅在发布工作流中使用。

- Android 使用 `ANDROID_KEYSTORE_BASE64`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`，并可选配置 `ANDROID_KEY_PASSWORD` 指定独立密钥密码。未配置 keystore 时，APK 会标记为 `-debug-signed.apk` 并使用临时密钥；跨不同密钥更新需先卸载旧版本，这会清除本地数据。
- iOS 使用对应 `dev.nsgo.weft` 的 `IOS_PROVISIONING_PROFILE_BASE64`，以及 `IOS_DISTRIBUTION_P12` 和 `IOS_DISTRIBUTION_P12_PASSWORD`。未配置描述文件时，产物会标记为 `-unsigned.ipa`，安装到真机前需自行签名。

## 许可证

[MIT](LICENSE)
