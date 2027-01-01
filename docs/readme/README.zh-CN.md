<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/zh-dark.webp">
    <img src="../../.github/banner/zh-light.webp" alt="Weft：终端会话不中断，换个设备接着用" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <strong>简体中文</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-terminal/releases/latest"><img alt="版本" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-terminal"></a>
  <a href="../../LICENSE"><img alt="许可证" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev/zh/weft/"><img alt="官网" src="https://img.shields.io/badge/%E5%AE%98%E7%BD%91-nsgo.dev%2Fweft-0969da"></a>
  <a href="https://nsgo.dev/sponsors/"><img alt="赞助" src="https://img.shields.io/badge/%E8%B5%9E%E5%8A%A9-nsgo.dev-ea4aaa?logo=githubsponsors&logoColor=white"></a>
</p>

<p align="center">
  面向 macOS、Windows、Linux、iOS、Android 与 Web 的持久化服务端-客户端终端与复用器，同时也是一组 Go 包，可以用来构建你自己的终端应用。
  基于 <a href="https://github.com/nsgo-dev/nsgo">NSGo</a> 与 <code>libghostty-vt</code>，纯 Go 实现。
</p>

## 功能

- 安装 CLI 后，后台 `weft` 服务端托管 Shell、标签页与分屏，退出应用不会中断它们。
- macOS、Windows、Linux、iOS、Android 与 Web/WASM 原生应用；手机扫二维码即可与桌面配对。
- 实时显示 AI 编码代理状态，并为 Claude Code、Codex CLI 与 Gemini CLI 提供 Hook。
- 每个窗格都有提示词队列与代理收件箱，后续提示词会等代理空闲后再发送。
- 内置浏览器、Git Diff、Markdown 与文件查看窗格，与终端并排显示。
- Lua 5.1 配置，支持模态快捷键、工作区配方，以及导入 Ghostty、Kitty 或 Alacritty 配置。
- 通过 SSH 连接远程服务端，或凭令牌或已配对的设备通过 TCP、WebSocket 连接，支持文件复制与端口转发。

## 安装

从 [GitHub Releases](https://github.com/nsgo-dev/nsgo-terminal/releases/latest) 下载对应平台的应用。v0.1.2 附带以下产物及 SHA-256 校验文件：

| 平台 | 发布产物 |
| --- | --- |
| macOS | DMG 与 CLI（arm64、x64） |
| Windows | 安装包（x64、arm64）与 CLI（x64） |
| Linux | 桌面安装包与 CLI（x64、arm64） |

v0.1.2 不包含 iOS、Android 与 Web 客户端，目前需要[从源码构建](#开发)。它们连接到在其他设备上运行的 Weft 服务端。

建议同时安装 CLI：没有它时，应用自己运行服务端，退出应用会话就会结束。在 macOS 或 Linux 上：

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

运行 `weft help` 查看全部命令；配置、代理与移动端配对见[使用指南](https://nsgo.dev/zh/weft/docs/)。

## 构建自己的终端应用

Weft 就是用本仓库的 Go 包构建的，你的 NSGo 应用也可以直接引入：

| 你想要 | 引入 |
| --- | --- |
| 使用自己名称的完整终端应用 | `pkg/app` |
| 在自己的应用里放入带标签页和分屏的终端 | `pkg/workspace` |
| 只用服务端、客户端、协议或布局 | `pkg/` 下的其他包 |

v0.1.2 尚未包含 `pkg/app` 和 `pkg/workspace`，请从 `main` 获取：

```sh
go get github.com/nsgo-dev/nsgo-terminal@main
go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo
```

只需一次调用，就能得到一个完整的终端应用。它有自己的配置、服务端和数据，与用户的 Weft 互不影响：

```go
package main

import "github.com/nsgo-dev/nsgo-terminal/pkg/app"

func main() {
	app.Run(app.Options{Name: "Acme Terminal", ID: "acme-terminal"})
}
```

通过 `app.Options` 可以添加命令和窗格、设置默认主题，以及关闭不需要的功能。

要把终端和自己的界面并排放置，就加入一个工作区。它自带标签页、嵌套分屏、浮动窗格、查找和快捷键：

```go
func Root(cx *core.Scope) core.Node {
	terminals := workspace.New(cx, workspace.Options{AutoFocus: true})
	return core.View{
		Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
		Children: []core.Node{sidebar(terminals), terminals.View()},
	}
}
```

窗格默认运行用户的 Shell。设置 `Options.Open` 后，可以改为连接任意 `io.ReadWriteCloser`，例如远程服务器上的会话，在手机和 Web 上同样可用。

会话、布局保存和设置见[嵌入指南](https://nsgo.dev/zh/weft/docs/embed/)。在 [`examples/minimal`](../../examples/minimal) 或 [`examples/embedded`](../../examples/embedded) 目录里运行 `go tool nsgo dev`，可以分别体验这两种方式。

## 开发

需要 Go 1.27.5。iOS 构建需要装有 Xcode 26 或更高版本的 Mac。

```sh
make install-cli    # 构建 weft CLI 并安装到 ~/.local/bin
make test-all       # 跨平台 go vet、竞态测试与 NSGo 无头界面测试
make test-macos     # macOS 原生视觉验收测试
```

在 `apps/terminal` 或某个示例的目录运行 `go tool nsgo dev`，即可从源码启动它。用 `make build-macos`、`build-windows`、`build-linux`、`build-android`、`build-ios` 或 `build-web` 构建各平台安装包。

修改代码前请先阅读 [ARCHITECTURE.md](../../ARCHITECTURE.md)，项目规则见 [AGENTS.md](../../AGENTS.md)。

## 赞助

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>

## 许可证

Weft 基于 [MIT 许可证](../../LICENSE) 发布。
