---
title: 构建自己的终端应用
description: 以 Go 包的形式引入 Weft 的终端——既可以得到一个冠以你自己名字的完整应用，也可以把工作区组件放进其他 NSGo 应用。
---

你在 Weft 里看到的一切都以 Go 包的形式提供，Weft 自身也由它们构成。按需选择一层：

| 你想要 | 引入 |
| --- | --- |
| 一个使用自己名称、主题和扩展的完整终端应用 | `github.com/nsgo-dev/nsgo-terminal/pkg/app` |
| 在自己的应用里放入带标签页与分屏的终端 | `github.com/nsgo-dev/nsgo-terminal/pkg/workspace` |
| 单独使用服务端、客户端、协议、布局或 OSC 解析器 | `pkg/` 下的其他包 |

```sh
go get github.com/nsgo-dev/nsgo-terminal@main
go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo
```

## 现成的应用

```go
package main

import (
	"github.com/nsgo-dev/nsgo-terminal/pkg/app"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
)

func main() {
	app.Run(app.Options{
		Name:     "Acme Terminal",
		ID:       "acme-terminal",
		Settings: workspace.Settings{DarkTheme: "Dracula", FontSize: 14},
		Disable:  app.FeaturePairing | app.FeatureHosts,
		Commands: []app.Command{{
			ID:       "deploy",
			Title:    func() string { return "Deploy" },
			Shortcut: "shift+mod+y",
			Run:      func(w *app.Window, pane workspace.Pane) { w.Send(pane.ID, "make deploy\r") },
		}},
	})
}
```

用 `go tool nsgo dev` 运行；打包时使用 `go tool nsgo build`，并在 `nsgo.yaml` 中设置图标与 Bundle ID。

- **`ID` 让各应用互不干扰。** `acme-terminal` 的配置位于 `~/.config/acme-terminal`，拥有自己的服务端 socket，以及 `ACME_TERMINAL_SOCKET` 等环境变量，绝不会触碰用户的 Weft。
- 默认的 **`app.Persistent`** 在后台服务端中运行 Shell，关闭应用后它们仍会继续；该服务端由应用启动自身的可执行文件充当。**`app.Standalone`** 则在应用内运行 Shell。
- **`Panes`** 把你自己绘制的窗格加入命令面板与分屏。
- **`Open`** 用你自己的会话替代本地 Shell，见下文。此时 `OnClose`、`Layout`、`OnLayout` 与 `OnOrphan` 的作用与工作区中相同。

:::note[配对链接]
配对使用 `weft:` 协议的链接。要打开它们，请在 `nsgo.yaml` 的 `url_schemes` 中声明；或者关闭 `app.FeaturePairing`，此后服务端不再接受任何网络连接。网络连接需要已配对的设备，或 `ACME_TERMINAL_TOKEN` 中的令牌。如有自己的网页客户端，请在 `ACME_TERMINAL_ALLOW_ORIGIN` 中列出其来源。
:::

## 应用中的工作区

`workspace.New` 创建一个与其 scope 同生命周期的组件，`View` 是可放入任意 flex 容器的节点。

```go
func Root(cx *core.Scope) core.Node {
	terminals := workspace.New(cx, workspace.Options{AutoFocus: true})
	return core.View{
		Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
		Children: []core.Node{sidebar(terminals), terminals.View()},
	}
}
```

工作区不保存任何内容，不启动服务端，不读取配置，也没有共享状态，因此一个应用可以拥有多个。快捷键只作用于持有键盘焦点的工作区，不影响应用的其余部分。

### 会话可以来自任何地方

未设置 `Open` 时，窗格在本机运行用户的 Shell。设置之后，窗格可以是任意 `io.ReadWriteCloser`，在手机与 Web 上同样可用：

```go
workspace.Options{
	Open: func(ctx context.Context, req workspace.OpenRequest) (workspace.Session, error) {
		id := req.SessionID
		if id == "" {
			var err error
			if id, err = daemon.Create(ctx, req.Dir); err != nil {
				return workspace.Session{}, err
			}
		}
		conn, err := daemon.Attach(ctx, id)
		if errors.Is(err, daemon.ErrNotFound) {
			return workspace.Session{}, workspace.ErrSessionGone
		}
		return workspace.Session{ID: id, Conn: conn}, err
	},
	OnClose: func(pane workspace.Pane) {
		if pane.SessionID != "" { // 窗格可能在得到会话之前就被关闭。
			daemon.Kill(pane.SessionID)
		}
	},
	OnOrphan: daemon.Kill,
}
```

- **尺寸**：连接若带有 `Resize(cols, rows int) error` 或 `ResizePixels(cols, rows, cellWidth, cellHeight int) error` 方法，就会收到每次尺寸变化。
- **输出**：新连接先发送会话当前的屏幕内容。如果它恰好从上次中断处继续，请设置 `Resumed`。
- **结束**：`io.EOF` 表示会话结束，`*workspace.ExitError` 附带退出码。遇到其他错误时，窗格保留位置与文字，并重新连接同一个会话。
- **失败**：如果新会话已经创建却无法连接，请像上面那样把它的 ID 与错误一起返回。窗格随后会尝试连接这个会话，而不是再要一个新的。`Pane.Error` 说明出错原因。
- **生命周期**：关闭连接只是分离。除非你在 `OnClose` 中结束会话，否则它会比视图、工作区和你的应用活得更久；`OnClose` 仅在窗格被关闭时运行。工作区消失时仍在创建的会话会交给 `OnOrphan`，因为任何已保存的布局都无法记录它。
- **关闭前询问**：用户要关闭窗格时会先询问 `BeforeClose`，它可以暂时留住这些窗格，例如先确认是否结束仍在运行的命令。用户同意后，调用它收到的函数即可关闭。
- **撤销**：`UndoClose` 会请求被关闭窗格原来的会话；当 `Open` 返回 `ErrSessionGone` 时，改为请求新会话。
- **附着**：`terminals.Split(workspace.Right, workspace.OpenOptions{SessionID: id})` 显示一个已经存在的会话，并返回其窗格的 ID。

当应用得知网络恢复时，调用 `Reconnect`。

### 保存布局

`OnLayout` 会给出一个可以存为 JSON 的 `Layout`。把它传回 `Options.Layout`，即可恢复标签页、分屏与浮动窗格，并让每个窗格附着到原来的会话。没有标签页的布局会恢复为空的工作区。

### 融入你的应用

- `Settings` 是一个函数。它可以读取 signal，工作区会随你的主题、字体与语言一起变化。`Strings` 可替换界面文字，用于 Weft 尚未支持的语言。
- `Disable` 关闭功能及其按钮、菜单与快捷键。关闭 `FeatureTabBar` 后，可用 `Tabs`、`SelectTab` 与 `CloseTab` 自行绘制标签页。
- `Shortcuts` 按动作替换按键，`Do` 可从你自己的按钮或菜单运行动作。
- `Commands` 向窗格菜单添加条目，`Disabled` 可将条目置灰；`Panes` 添加由你渲染的窗格类型。
- `SelectedText` 返回窗格中选中的文字，供你自己的操作使用；`Selected` 告诉按钮何时显示。
- `RenamePane` 给窗格起一个由你决定的标题；`OpenOptions.Background` 为在别处启动的会话添加标签页，但不切换过去。
- `OnKeyboardFocus` 告诉你终端是否持有键盘焦点，这样你自己的快捷键可以把按键留给它。
- `OnFocus`、`OnChange`、`OnExit`、`OnBell` 与 `OnNotification` 告诉你内部发生了什么。

## 示例

- [`examples/minimal`](https://github.com/nsgo-dev/nsgo-terminal/tree/main/examples/minimal)：几行代码的终端应用。
- [`examples/embedded`](https://github.com/nsgo-dev/nsgo-terminal/tree/main/examples/embedded)：与其他界面并排、使用自有会话的工作区。

每个选项的说明见[包参考文档](https://pkg.go.dev/github.com/nsgo-dev/nsgo-terminal/pkg/workspace)。
