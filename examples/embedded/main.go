// Embedded places a terminal workspace beside other UI and gives it sessions of its own through workspace.OpenFunc.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func main() {
	nsgo.Run(root(newServer()), nsgo.WindowSize(1100, 700))
}

func root(srv *server) func(cx *core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		terminals := workspace.New(cx, workspace.Options{
			Open:      srv.open,
			AutoFocus: true,
			Settings:  func() workspace.Settings { return workspace.Settings{AppColors: true} },
			// An app would save this and give it back the next time it starts.
			Layout: &workspace.Layout{Tabs: []workspace.TabLayout{
				{Root: &workspace.Node{Pane: &workspace.PaneLayout{SessionID: "api"}}},
			}},
		})
		return core.View{
			StyleFunc: func() core.Style {
				sa := cx.Env().SafeArea()
				return core.Style{
					Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100), Background: cx.Palette().Background,
					Padding: core.Edges{Top: sa.Top, Bottom: sa.Bottom},
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(180), Padding: core.All(12), Gap: 8, FlexShrink: core.NoShrink},
					Children: []core.Node{
						open(terminals, "api"),
						open(terminals, "worker"),
						ui.Button{TestID: "new-session", Text: "New session", Variant: ui.ButtonSecondary, OnPress: func() {
							terminals.Split(workspace.Down, workspace.OpenOptions{})
						}},
						core.Text{TestID: "status", ContentFunc: func() string {
							pane, _ := terminals.Focused()
							return "Showing " + pane.SessionID
						}},
					},
				},
				terminals.View(),
			},
		}
	}
}

// open shows a session: its pane when it has one, else a new pane to the right.
func open(w *workspace.Workspace, session string) core.Node {
	return ui.Button{TestID: "open-" + session, Text: session, Variant: ui.ButtonSecondary, OnPress: func() {
		for _, pane := range w.Panes() {
			if pane.SessionID == session {
				w.FocusPane(pane.ID)
				return
			}
		}
		w.Split(workspace.Right, workspace.OpenOptions{SessionID: session})
	}}
}
