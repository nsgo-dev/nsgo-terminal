---
title: Build Your Own Terminal App
description: Import Weft's terminal as Go packages—a ready-made app under your own name, or a workspace component inside another NSGo app.
---

Everything you see in Weft is available as Go packages, and Weft itself is built from them. Pick the layer that fits:

| You want | Import |
| --- | --- |
| A finished terminal app with your name, theme and extras | `github.com/nsgo-dev/nsgo-terminal/pkg/app` |
| Terminals with tabs and splits inside an app of your own | `github.com/nsgo-dev/nsgo-terminal/pkg/workspace` |
| The server, client, protocol, layout or OSC parser alone | The other packages under `pkg/` |

```sh
go get github.com/nsgo-dev/nsgo-terminal@main
go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo
```

## A Ready-Made App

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

Run it with `go tool nsgo dev`, and package it with `go tool nsgo build` and an `nsgo.yaml` that sets the icon and the bundle ID.

- **`ID` keeps apps apart.** `acme-terminal` has its configuration in `~/.config/acme-terminal`, its own server socket, and variables such as `ACME_TERMINAL_SOCKET`. It never touches the user's Weft.
- **`app.Persistent`**, the default, runs shells in a background server, so they survive closing the app. The app starts its own executable as that server. **`app.Standalone`** runs them in the app.
- **`Panes`** adds panes you draw yourself to the command palette and the splits.
- **`Open`** replaces local shells with sessions of your own, as described below. `OnClose`, `Layout`, `OnLayout` and `OnOrphan` then work as they do for a workspace.

:::note[Pairing links]
Pairing uses links with the scheme `weft:`. Declare it under `url_schemes` in `nsgo.yaml` to open them, or turn off `app.FeaturePairing`, after which the server accepts no network connections. Those need a paired device or the token in `ACME_TERMINAL_TOKEN`. List the origins of your own web client in `ACME_TERMINAL_ALLOW_ORIGIN`.
:::

## A Workspace in Your App

`workspace.New` makes a component that lives as long as its scope. `View` is a node for any flex container.

```go
func Root(cx *core.Scope) core.Node {
	terminals := workspace.New(cx, workspace.Options{AutoFocus: true})
	return core.View{
		Style:    core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100)},
		Children: []core.Node{sidebar(terminals), terminals.View()},
	}
}
```

A workspace saves nothing, starts no server, reads no configuration and shares no state, so one app may have several. Shortcuts act on the workspace that has the keyboard focus and leave the rest of your app alone.

### Sessions From Anywhere

Without `Open`, panes run the user's shell on this computer. With it, a pane is any `io.ReadWriteCloser`, which also works on phones and the web:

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
		if pane.SessionID != "" { // A pane may close before it has a session.
			daemon.Kill(pane.SessionID)
		}
	},
	OnOrphan: daemon.Kill,
}
```

- **Size**: a connection with a method `Resize(cols, rows int) error` or `ResizePixels(cols, rows, cellWidth, cellHeight int) error` hears about every change.
- **Output**: a new connection sends the session's current screen first. Set `Resumed` when it goes on exactly where the last one stopped.
- **End**: `io.EOF` ends the session, `*workspace.ExitError` with a code. After any other error the pane keeps its place and its text, and connects to the same session again.
- **Failure**: when a new session was made but could not be reached, return its ID with the error, as above. The pane then tries to reach that session instead of asking for another new one. `Pane.Error` says what went wrong.
- **Lifetime**: closing a connection only detaches. A session outlives its view, the workspace and your app unless you end it in `OnClose`, which runs only when a pane is closed. `OnOrphan` gets a session that was still being made as the workspace went away, which no saved layout can name.
- **Asking first**: `BeforeClose` hears about the panes the user is about to close and can hold them back, such as to ask about a command that still runs. Call the function it gets once the user agrees.
- **Undo**: `UndoClose` asks for the session the closed pane had, and for a new one when `Open` answers `ErrSessionGone`.
- **Attaching**: `terminals.Split(workspace.Right, workspace.OpenOptions{SessionID: id})` shows a session that exists already and returns the ID of its pane.

Call `Reconnect` when your app learns that the network is back.

### Saving the Layout

`OnLayout` gives you a `Layout` to store as JSON. Passed back in `Options.Layout`, it restores tabs, splits and floating panes, each attached to its session. A layout without tabs restores an empty workspace.

### Fitting In

- `Settings` is a function. It may read signals, and the workspace follows your theme, font and language as they change. `Strings` replaces UI text for languages Weft does not have.
- `Disable` turns off features with their buttons, menus and shortcuts. With `FeatureTabBar` off, draw tabs yourself from `Tabs`, `SelectTab` and `CloseTab`.
- `Shortcuts` replaces keys per action, and `Do` runs an action from your own button or menu.
- `Commands` adds items to the menu of a pane, which `Disabled` can gray out, and `Panes` adds kinds of pane you render.
- `SelectedText` returns what is selected in a pane, for an action of your own on it, and `Selected` tells a button when to show.
- `RenamePane` gives a pane a title of your own, and `OpenOptions.Background` adds a tab for a session that started elsewhere without going to it.
- `OnKeyboardFocus` tells whether a terminal has the keyboard, so that your own shortcuts can leave it its keys.
- `OnFocus`, `OnChange`, `OnExit`, `OnBell` and `OnNotification` tell you what happens inside.

## Examples

- [`examples/minimal`](https://github.com/nsgo-dev/nsgo-terminal/tree/main/examples/minimal): a terminal app in a few lines.
- [`examples/embedded`](https://github.com/nsgo-dev/nsgo-terminal/tree/main/examples/embedded): a workspace beside other UI, with sessions of its own.

The [package reference](https://pkg.go.dev/github.com/nsgo-dev/nsgo-terminal/pkg/workspace) documents every option.
