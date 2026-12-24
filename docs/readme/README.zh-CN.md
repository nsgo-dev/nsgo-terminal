<h1 align="center">Weft</h1>

<p align="center">
  <a href="../../README.md">English</a> |
  <strong>简体中文</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-terminal/releases/latest"><img alt="版本" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-terminal"></a>
  <a href="../../LICENSE"><img alt="许可证" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev"><img alt="官网" src="https://img.shields.io/badge/%E5%AE%98%E7%BD%91-nsgo.dev-0969da"></a>
  <a href="https://nsgo.dev/sponsors/"><img alt="赞助" src="https://img.shields.io/badge/%E8%B5%9E%E5%8A%A9-nsgo.dev-ea4aaa?logo=githubsponsors&logoColor=white"></a>
</p>

<p align="center">
  面向 macOS、Windows、Linux、iOS、Android 与 Web 的持久化服务端-客户端终端与复用器。
  基于 <a href="https://github.com/nsgo-dev/nsgo">NSGo</a> 与 <code>libghostty-vt</code>，纯 Go 实现。
</p>

## 功能

- 后台 `weft` 服务端托管 Shell、标签页与分屏，关闭或重启客户端都不会中断它们。
- macOS、Windows、Linux、iOS、Android 与 Web/WASM 原生应用；手机扫二维码即可与桌面配对。
- 实时显示 AI 编码代理状态，并为 Claude Code、Codex CLI 与 Gemini CLI 提供 Hook。
- 每个窗格都有提示词队列与代理收件箱，后续提示词会等代理空闲后再发送。
- 内置浏览器、Git Diff、Markdown 与文件查看窗格，与终端并排显示。
- Lua 5.1 配置，支持模态快捷键、工作区配方，以及导入 Ghostty、Kitty 或 Alacritty 配置。
- 通过 TCP、WebSocket 或 SSH 连接远程服务端，支持文件复制与端口转发。

## 构建自己的终端

本仓库既是一个完整应用，也是一组 Go 包。只需一次调用，就能得到一个使用你自己名称的完整终端应用：

```go
package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

func main() {
	app.Run(app.Options{Name: "Acme Terminal", ID: "acme-terminal"})
}
```

要在现有 NSGo 应用中把终端与其他界面并排放置，请使用 `pkg/workspace`：标签页、嵌套分屏与浮动窗格，会话可以来自任意 `io.ReadWriteCloser`。[嵌入指南](../public/zh/embed.md)介绍了这两种方式，[examples](../../examples) 中各有一个可运行的示例。

## 安装

从 [GitHub Releases](https://github.com/nsgo-dev/nsgo-terminal/releases/latest) 下载对应平台的应用。每个版本都附带以下产物及 SHA-256 校验文件：

| 平台 | 发布产物 |
| --- | --- |
| macOS | DMG 与 CLI（arm64、x64） |
| Windows | 安装包与 CLI（x64、arm64） |
| Linux | 桌面安装包与 CLI（x64、arm64） |
| Android | arm64 APK |
| iOS | arm64 真机 IPA |
| Web/WASM | 可通过 HTTP(S) 托管的静态客户端 ZIP |

移动端与 Web 客户端需连接到在其他设备上运行的 Weft 服务端。

在 macOS 或 Linux 上只安装 CLI：

```sh
curl -fsSL https://raw.githubusercontent.com/nsgo-dev/nsgo-terminal/main/scripts/install.sh | sh
```

## 快速上手

1. 新建会话并分屏：

   ```sh
   weft new dev
   weft split --split=right -- npm run dev
   ```

2. 接入编码代理，并向当前焦点窗格排队一条提示词：

   ```sh
   weft agent hooks install all
   weft send --submit "run the full test suite"
   ```

3. 打开内置窗格，或把当前布局保存为配方：

   ```sh
   weft browser http://127.0.0.1:4321
   weft recipe save dev-stack
   ```

4. 用 `weft pair open` 配对手机，或用 `weft import ghostty --apply` 导入现有配置。

运行 `weft help` 查看全部命令；配置、代理与移动端配对见[使用指南](../public/zh/index.md)。

## 开发

需要 Go 1.27.5。iOS 构建需要装有 Xcode 的 Mac，官网需要 Bun。

```sh
make install-cli    # 构建 weft CLI 并安装到 ~/.local/bin
make test-all       # 跨平台 go vet、竞态测试与 NSGo 无头界面测试
make test-macos     # macOS 原生视觉验收测试
make website        # 类型检查并构建官网
```

在 `apps/terminal` 或某个示例的目录运行 `go tool nsgo dev`，即可从源码启动它。用 `make build-macos`、`build-windows`、`build-linux`、`build-android`、`build-ios` 或 `build-web` 构建各平台安装包。

修改代码前请先阅读 [ARCHITECTURE.md](../../ARCHITECTURE.md)，项目规则见 [AGENTS.md](../../AGENTS.md)。

## 赞助

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>

## 许可证

Weft 基于 [MIT 许可证](../../LICENSE) 发布。
