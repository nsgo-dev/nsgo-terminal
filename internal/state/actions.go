package state

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/desktop"
)

// Dispatch executes any Weft action centrally, supporting both canonical Weft action names
// (e.g. "client.tab.new", "client.sidebar.toggle") and short config defaults ("tab.create", "ui.sidebar.toggle").
func (s *Store) Dispatch(action string, args map[string]any) {
	if args == nil {
		args = map[string]any{}
	}
	if cmd := s.command(action); cmd != nil {
		id := strArg(args, "block_id", "")
		if id == "" {
			if blk := s.ActiveBlock(); blk != nil {
				id = blk.BlockID
			}
		}
		cmd.Run(s, s.Blocks[id])
		return
	}

	// Check Lua custom actions first if defined in user's init.lua.
	if s.configMgr != nil {
		if snap := s.configMgr.Snapshot(); snap != nil {
			if spec, ok := snap.Actions[action]; ok && spec.HasRunner {
				actCtx := config.ActionContext{
					Mode: s.ActiveMode.Get(),
				}
				if sess := s.ActiveSession(); sess != nil {
					actCtx.SessionID = sess.SessionID
				}
				if win := s.ActiveWindow(); win != nil {
					actCtx.TabID = win.WindowID
				}
				if blk := s.ActiveBlock(); blk != nil {
					actCtx.PaneID = blk.BlockID
				}
				err := s.configMgr.ExecuteLuaAction(action, actCtx, args, config.HostBridge{
					Call: func(method string, params map[string]any) (any, error) {
						if rs, ok := s.backend.(RemoteSyncer); ok {
							ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
							defer cancel()
							return rs.SyncRawCall(ctx, method, actCtx.SessionID, params)
						}
						s.post(func() { s.Dispatch(method, params) })
						return map[string]any{"ok": true, "local": true}, nil
					},
					Queue: func(act string, a map[string]any) {
						s.post(func() { s.Dispatch(act, a) })
					},
				})
				if err != nil {
					s.Notify("Lua action error: " + err.Error())
				}
				return
			}
		}
	}

	action, args = protocol.DirectionalAction(action, args)
	if !s.Allowed(action) {
		return
	}
	switch action {
	// --- Sessions ---
	case "session.new":
		s.CreateSession(strArg(args, "label", ""))

	case "session.select":
		if id := strArg(args, "session_id", ""); id != "" {
			s.SelectSession(id)
		}

	case "session.next":
		s.cycleSession(1)

	case "session.previous":
		s.cycleSession(-1)

	case "session.rename":
		var target *SessionState
		if id := strArg(args, "session_id", ""); id != "" {
			for _, sess := range s.Sessions {
				if sess.SessionID == id {
					target = sess
					break
				}
			}
		} else {
			target = s.ActiveSession()
		}
		if target != nil {
			if lbl := strings.TrimSpace(strArg(args, "label", "")); lbl != "" {
				target.Label = lbl
				s.bump()
				if rs, ok := s.backend.(RemoteSyncer); ok {
					sid := target.SessionID
					go func() { _ = rs.SyncRenameSession(context.Background(), sid, lbl) }()
				}
			}
		}

	case "session.close":
		id := strArg(args, "session_id", "")
		if id == "" {
			if sess := s.ActiveSession(); sess != nil {
				id = sess.SessionID
			}
		}
		s.closeSession(id)

	case "session.undo_close", "pane.undo_close":
		s.undoClose()

	// --- Tabs / Windows ---
	case "client.tab.new", "tab.create":
		s.newTab(strArg(args, "label", ""))

	case "client.tab.close", "tab.close":
		id := strArg(args, "window_id", "")
		if id == "" {
			if w := s.ActiveWindow(); w != nil {
				id = w.WindowID
			}
		}
		s.askBeforeTabCloses(id)

	case "client.tab.close_others":
		s.closeOtherTabs()

	case "client.tab.next", "tab.next":
		s.cycleTab(1)

	case "client.tab.previous", "tab.prev":
		s.cycleTab(-1)

	case "client.tab.goto", "tab.select":
		idx := intArg(args, "index", 1) - 1
		if sess := s.ActiveSession(); sess != nil && idx >= 0 && idx < len(sess.Windows) {
			s.SelectWindow(sess.SessionID, sess.Windows[idx].WindowID)
		}

	case "client.tab.move.backward":
		s.moveActiveTab(-1)
	case "client.tab.move.forward":
		s.moveActiveTab(1)
	case "client.tab.move":
		delta := intArg(args, "delta", 0)
		s.moveActiveTab(delta)

	case "tab.move":
		winID := strArg(args, "window_id", "")
		toIdx := intArg(args, "index", -1)
		s.moveTabToIndex(winID, toIdx)

	case "client.tab.mute":
		if w := s.findWindowArg(args); w != nil {
			w.Muted = !w.Muted
			s.bump()
		}

	case "client.tab.unread":
		if w := s.findWindowArg(args); w != nil {
			w.Unread = !w.Unread
			s.bump()
		}

	case "client.tab.rename", "tab.rename":
		id := strArg(args, "window_id", "")
		if id == "" {
			if w := s.ActiveWindow(); w != nil {
				id = w.WindowID
			}
		}
		if lbl := strings.TrimSpace(strArg(args, "label", "")); lbl != "" {
			s.renameTab(id, lbl)
		} else if id != "" {
			// Ensure the sidebar and owning session are visible so inline rename input mounts & focuses.
			for _, sess := range s.Sessions {
				for _, w := range sess.Windows {
					if w.WindowID == id {
						if s.CollapsedSessions[sess.SessionID] {
							delete(s.CollapsedSessions, sess.SessionID)
							s.bump()
						}
						break
					}
				}
			}
			s.SidebarTab.Set(SidebarSessions)
			s.SidebarOpen.Set(true)
			s.RenamingSessionID.Set("")
			s.RenamingWindowID.Set(id)
		}

	case "client.tab.duplicate":
		s.duplicateTab(strArg(args, "window_id", ""))

	case "client.tab.color":
		id := strArg(args, "window_id", "")
		if id == "" {
			if w := s.ActiveWindow(); w != nil {
				id = w.WindowID
			}
		}
		s.setTabColor(id, strArg(args, "color", ""))

	// --- Panes / Splits / Floating ---
	case "pane.split":
		dir := parseDirection(strArg(args, "direction", "right"))
		s.splitPane(dir)

	case "pane.focus":
		dir := strArg(args, "direction", "")
		switch dir {
		case "next":
			s.cyclePane(1)
		case "prev", "previous":
			s.cyclePane(-1)
		default:
			if id := strArg(args, "block_id", ""); id != "" {
				s.FocusBlock(id)
			} else if dir != "" {
				s.focusDirection(parseDirection(dir))
			}
		}

	case "pane.focus_next":
		s.cyclePane(1)

	case "pane.focus_previous":
		s.cyclePane(-1)

	case "pane.resize":
		dir := parseDirection(strArg(args, "direction", "right"))
		amt := floatArg(args, "amount", 0.05)
		s.resizePane(dir, amt)

	case "pane.balance":
		s.balanceSplits()

	case "pane.swap_next":
		s.swapPane(1)

	case "pane.swap_prev":
		s.swapPane(-1)

	case "pane.readonly.toggle":
		s.toggleReadOnly(strArg(args, "block_id", ""))

	case "pane.broadcast.toggle":
		s.toggleBroadcast()

	case "pane.broadcast.send":
		if txt := strArg(args, "text", ""); txt != "" {
			if !strings.HasSuffix(txt, "\r") && !strings.HasSuffix(txt, "\n") {
				txt += "\r"
			}
			n := s.SendInputToActiveOrBroadcast(txt)
			if n > 0 {
				s.Notify(fmt.Sprintf("%s · %d", s.Strings().BroadcastActive, n))
			}
		}

	case "layout.preset":
		s.applyLayoutPreset(strArg(args, "preset", "2-columns"))

	case "pane.zoom":
		s.toggleZoom(strArg(args, "block_id", ""))

	case "pane.close":
		s.askBeforePaneCloses(strArg(args, "block_id", ""))

	case "pane.close_others":
		s.closeOtherPanes()

	case "pane.float":
		s.floatPane(strArg(args, "block_id", ""))

	case "pane.new_floating":
		s.newFloatingPane()

	case "pane.minimize_floating":
		s.toggleMinimizeFloating(strArg(args, "layer_id", ""))

	// --- Clipboard & Copy Mode ---
	case "pane.copy":
		if blk := s.ActiveBlock(); blk != nil && blk.Ref != nil {
			blk.Ref.Copy()
		}

	case "pane.paste":
		if blk := s.ActiveBlock(); blk != nil && blk.Ref != nil {
			blk.Ref.Paste()
		}

	case "pane.select_all":
		if blk := s.ActiveBlock(); blk != nil && blk.Ref != nil {
			blk.Ref.SelectAll()
		}

	case "pane.copy_mode.enter":
		s.enterCopyMode()

	case "pane.copy_mode.exit":
		s.exitCopyMode()

	// --- Find ---
	case "client.find.toggle":
		if blk := s.ActiveBlock(); blk != nil {
			if blk.FindOpen {
				blk.FindOpen = false
				blk.FindQuery = ""
				if blk.Terminal != nil {
					blk.Terminal.EndSearch()
				}
				s.bump()
				s.focusBlockRef(blk.BlockID)
			} else {
				blk.FindOpen = true
				s.bump()
			}
		}

	case "client.find.open", "pane.find":
		if blk := s.ActiveBlock(); blk != nil {
			blk.FindOpen = true
			s.bump()
		}

	case "client.find.close":
		if blk := s.ActiveBlock(); blk != nil {
			blk.FindOpen = false
			blk.FindQuery = ""
			if blk.Terminal != nil {
				blk.Terminal.EndSearch()
			}
			s.bump()
			s.focusBlockRef(blk.BlockID)
		}

	case "client.find.next":
		if blk := s.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.SearchNext()
		}

	case "client.find.previous":
		if blk := s.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.SearchPrevious()
		}

	// --- Font ---
	case "client.font.increase", "ui.font.increase":
		s.UpdateSettings(func(st *Settings) {
			st.FontSize = min(st.FontSize+1, 32)
		})

	case "client.font.decrease", "ui.font.decrease":
		s.UpdateSettings(func(st *Settings) {
			st.FontSize = max(st.FontSize-1, 8)
		})

	case "client.font.reset", "ui.font.reset":
		s.UpdateSettings(func(st *Settings) {
			st.FontSize = 13
		})

	// --- UI Chrome ---
	case "client.sidebar.toggle", "ui.sidebar.toggle":
		s.SidebarOpen.Update(func(v bool) bool { return !v })

	case "client.sidebar.activity.toggle":
		if !s.SidebarOpen.Get() {
			s.SidebarOpen.Set(true)
			s.SidebarTab.Set(SidebarActivity)
		} else if s.SidebarTab.Get() == SidebarActivity {
			s.SidebarTab.Set(SidebarSessions)
		} else {
			s.SidebarTab.Set(SidebarActivity)
		}

	case "client.palette.toggle", "ui.palette.toggle":
		open := !s.PaletteOpen.Get()
		if open {
			s.SettingsOpen.Set(false)
			s.PairModalOpen.Set(false)
			s.SnippetsOpen.Set(false)
			s.QuickSelectOpen.Set(false)
		}
		s.PaletteOpen.Set(open)

	case "client.snippets.toggle":
		open := !s.SnippetsOpen.Get()
		if open {
			s.PaletteOpen.Set(false)
			s.SettingsOpen.Set(false)
			s.PairModalOpen.Set(false)
			s.QuickSelectOpen.Set(false)
		}
		s.SnippetsOpen.Set(open)

	case "client.quick_select.toggle":
		open := !s.QuickSelectOpen.Get()
		if open {
			s.PaletteOpen.Set(false)
			s.SettingsOpen.Set(false)
			s.PairModalOpen.Set(false)
			s.SnippetsOpen.Set(false)
		}
		s.QuickSelectOpen.Set(open)

	case "client.inspector.toggle":
		s.InspectorOpen.Update(func(v bool) bool { return !v })

	case "client.statusbar.toggle":
		s.UpdateSettings(func(st *Settings) {
			st.ShowStatusBar = !st.ShowStatusBar
		})

	case "pane.scrollback.copy":
		if txt := s.ActiveScrollbackText(); txt != "" {
			if s.cx != nil {
				s.cx.SetClipboard(txt)
			}
			s.Notify(s.Strings().CopiedText)
		}

	case "pane.scrollback.export":
		if path, err := s.ExportActiveScrollback(); err == nil {
			s.Notify(s.Strings().TranscriptExported + ": " + path)
		} else {
			s.Notify("Export failed: " + err.Error())
		}

	case "client.settings", "ui.settings.open":
		open := !s.SettingsOpen.Get()
		if cat := strArg(args, "category", ""); cat != "" {
			s.SettingsCategory.Set(SettingsCategory(cat))
			open = true
		}
		if open {
			s.PaletteOpen.Set(false)
			s.PairModalOpen.Set(false)
			s.SnippetsOpen.Set(false)
			s.QuickSelectOpen.Set(false)
		}
		s.SettingsOpen.Set(open)

	case "client.pair_device":
		if s.isDesktopEnv() {
			s.OpenPairModal()
		} else {
			s.MobileTab.Set("devices")
		}

	case "client.window.maximize":
		desktop.SetMaximized(s.cx, true)
	case "client.window.restore":
		desktop.SetMaximized(s.cx, false)
	case "client.window.maximize.toggle":
		desktop.ToggleMaximize(s.cx)
	case "client.window.minimize":
		desktop.MinimizeWindow(s.cx)
	case "client.window.fullscreen.toggle":
		desktop.ToggleFullScreen(s.cx)
	case "client.window.fullscreen.on", "client.window.fullscreen.off":
		desktop.SetFullScreen(s.cx, action == "client.window.fullscreen.on")
	case "client.window.close":
		desktop.CloseWindow(s.cx)
	case "client.window.new", "window.create":
		if s.opts.OnNewWindow != nil {
			s.opts.OnNewWindow()
		}

	case "client.config.reload":
		if s.configMgr != nil {
			if snap, err := s.configMgr.Reload(); err == nil && snap != nil {
				s.applyConfigSnapshot(snap)
				s.Notify(s.Strings().ConfigReloaded)
			} else if err != nil {
				s.Notify("Config error: " + err.Error())
			}
		}

	case "client.theme.change":
		name := strArg(args, "theme", "")
		if name != "" {
			dark := s.IsDark()
			s.UpdateSettings(func(st *Settings) {
				if dark {
					st.DarkTheme = name
				} else {
					st.LightTheme = name
				}
			})
		}

	case "client.appearance.switch_mode":
		mode := strArg(args, "mode", "")
		s.UpdateSettings(func(st *Settings) {
			if mode != "" {
				st.ColorScheme = mode
				return
			}
			if st.ColorScheme == "dark" {
				st.ColorScheme = "light"
			} else {
				st.ColorScheme = "dark"
			}
		})

	// --- Terminal operations ---
	case "weft.terminal.clear":
		if blk := s.ActiveBlock(); blk != nil {
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					sid, bid := sess.SessionID, blk.BlockID
					go func() { _ = rs.SyncClearBlock(context.Background(), sid, bid) }()
				}
			} else if blk.Terminal != nil {
				blk.Terminal.ClearScreen()
				blk.Terminal.ClearScrollback()
			}
		}

	case "weft.terminal.reset":
		if blk := s.ActiveBlock(); blk != nil {
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					sid, bid := sess.SessionID, blk.BlockID
					go func() { _ = rs.SyncResetBlock(context.Background(), sid, bid) }()
				}
			} else if blk.Terminal != nil {
				blk.Terminal.Feed([]byte("\x1bc"))
				blk.Terminal.ClearScrollback()
			}
		}

	case "client.prompt.previous":
		if blk := s.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.PreviousCommandMark()
		}

	case "client.prompt.next":
		if blk := s.ActiveBlock(); blk != nil && blk.Terminal != nil {
			blk.Terminal.NextCommandMark()
		}

	case "pane.quick_reply":
		s.SendQuickReply(strArg(args, "block_id", ""), strArg(args, "text", ""))

	case "client.settings.agents":
		s.SettingsCategory.Set(SettingsAgents)
		s.SettingsOpen.Set(true)

	case "client.unread.next":
		s.JumpNextUnread()

	case "client.browser.open":
		u := strArg(args, "url", "http://127.0.0.1:3000")
		s.OpenSpecialPane("browser", "Browser", u, "")

	case "client.diff.open":
		src := strArg(args, "source", "unstaged")
		s.OpenSpecialPane("diff", "Git Diff", "", src)

	case "client.markdown.open":
		p := strArg(args, "path", "")
		if p != "" {
			s.OpenSpecialPane("markdown", filepath.Base(p), p, "")
		}

	case "client.file.open_pane":
		p := strArg(args, "path", "")
		if p != "" {
			s.OpenSpecialPane("file", filepath.Base(p), p, "")
		}

	case "client.recipe.open":
		if name := strArg(args, "name", ""); name != "" {
			s.OpenRecipe(name)
		}

	case "client.recipe.save":
		name := strArg(args, "name", "")
		if name == "" {
			if sess := s.ActiveSession(); sess != nil {
				name = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(sess.Label), " ", "-"))
			}
			if name == "" {
				name = "workspace"
			}
		}
		s.SaveRecipe(name, strArg(args, "description", ""))

	case "client.quick_terminal.toggle":
		if s.OnQuickTerminal != nil {
			s.OnQuickTerminal()
		} else {
			s.QuickTerminalOpen.Update(func(v bool) bool { return !v })
		}

	// --- Keymap modes ---
	case "client.mode.enter", "client.mode.exit", "client.mode.exit_all":
		if s.matcher != nil {
			s.matcher.ApplyModeAction(action, args)
			s.SyncMatcherHUD()
		}
	}
}

func (s *Store) cycleSession(delta int) {
	if len(s.Sessions) < 2 {
		return
	}
	cur := s.ActiveSessionID.Get()
	idx := 0
	for i, sess := range s.Sessions {
		if sess.SessionID == cur {
			idx = i
			break
		}
	}
	next := (idx + delta + len(s.Sessions)) % len(s.Sessions)
	s.SelectSession(s.Sessions[next].SessionID)
}

func (s *Store) closeSession(sessionID string) {
	idx := -1
	for i, sess := range s.Sessions {
		if sess.SessionID == sessionID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	sess := s.Sessions[idx]
	for _, w := range sess.Windows {
		s.disposeWindowBlocks(w)
	}
	s.Sessions = append(s.Sessions[:idx], s.Sessions[idx+1:]...)
	if len(s.Sessions) == 0 {
		s.CreateSession("Main")
		if rs, ok := s.backend.(RemoteSyncer); ok {
			s.goSync(func() { _ = rs.SyncDestroySession(context.Background(), sessionID) })
		}
		return
	}
	if s.ActiveSessionID.Get() == sessionID {
		nextIdx := min(idx, len(s.Sessions)-1)
		s.ActiveSessionID.Set(s.Sessions[nextIdx].SessionID)
	}
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		s.goSync(func() { _ = rs.SyncDestroySession(context.Background(), sessionID) })
	}
}

func (s *Store) newTab(label string) {
	sess := s.ActiveSession()
	if sess == nil {
		s.CreateSession("Main")
		return
	}
	s.newTabInSession(sess, label)
}

func (s *Store) newTabInSession(sess *SessionState, label string) {
	if sess == nil {
		return
	}
	if s.opts.Embed != nil {
		background := s.nextSpec != nil && s.nextSpec.Background && len(sess.Windows) > 0
		win := s.newEmbeddedWindow()
		win.Label = strings.TrimSpace(label)
		sess.Windows = append(sess.Windows, win)
		if background {
			s.bump()
			return
		}
		sess.ActiveWindowID = win.WindowID
		s.recordFocus(win.Layout.FocusedBlockID)
		s.focusBlockRef(win.Layout.FocusedBlockID)
		s.bump()
		return
	}
	s.tabSeq++
	if strings.TrimSpace(label) == "" {
		label = fmt.Sprintf("Tab %d", s.tabSeq)
	}
	if rs, ok := s.backend.(RemoteSyncer); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		wv, err := rs.SyncNewWindow(ctx, sess.SessionID, label)
		cancel()
		if err != nil || wv == nil {
			if err != nil {
				s.Notify(err.Error())
			}
			return
		}
		win := s.windowFromView(*wv)
		sess.Windows = append(sess.Windows, win)
		sess.ActiveWindowID = win.WindowID
		if s.ActiveSessionID.Get() == sess.SessionID && win.Layout != nil {
			s.recordFocus(win.Layout.FocusedBlockID)
			s.focusBlockRef(win.Layout.FocusedBlockID)
		}
		s.bump()
		return
	}
	blk := s.newBlock("zsh")
	win := &WindowState{
		WindowID: protocol.NewWindowID(),
		Label:    label,
		Layout:   layout.NewWindowLayout(protocol.NewLayerID(), blk.BlockID),
	}
	sess.Windows = append(sess.Windows, win)
	sess.ActiveWindowID = win.WindowID
	if s.ActiveSessionID.Get() == sess.SessionID {
		s.recordFocus(blk.BlockID)
	}
	s.bump()
}

func (s *Store) closeTab(windowID string) {
	sess := s.ActiveSession()
	if sess == nil {
		return
	}
	s.closeTabInSession(sess, windowID)
}

func (s *Store) closeTabInSession(sess *SessionState, windowID string) {
	if sess == nil {
		return
	}
	idx := -1
	for i, w := range sess.Windows {
		if w.WindowID == windowID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	focus := s.TakesFocus()
	w := sess.Windows[idx]
	entry := UndoEntry{SessionID: sess.SessionID, WindowID: w.WindowID, Label: w.Label, IsTab: true}
	if s.usesHostSessions() {
		entry.Window, entry.Index, entry.Panes = w, idx, s.specsOf(w)
	}
	s.UndoStack = append(s.UndoStack, entry)
	s.disposeWindowBlocks(w)
	sess.Windows = append(sess.Windows[:idx], sess.Windows[idx+1:]...)
	if len(sess.Windows) == 0 {
		if e := s.opts.Embed; e != nil && e.OnEmpty != nil {
			sess.ActiveWindowID = ""
			s.bump()
			e.OnEmpty()
			return
		}
		s.focusAway = !focus
		defer func() { s.focusAway = false }()
		if s.ActiveSessionID.Get() == sess.SessionID {
			s.newTab("")
		} else {
			s.newTabInSession(sess, "")
		}
		if rs, ok := s.backend.(RemoteSyncer); ok {
			sid := sess.SessionID
			s.goSync(func() { _ = rs.SyncCloseWindow(context.Background(), sid, windowID) })
		}
		return
	}
	if sess.ActiveWindowID == windowID {
		next := min(idx, len(sess.Windows)-1)
		sess.ActiveWindowID = sess.Windows[next].WindowID
		if nw := sess.Windows[next]; focus && nw != nil && nw.Layout != nil {
			s.focusBlockRef(nw.Layout.FocusedBlockID)
		}
	}
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sid := sess.SessionID
		s.goSync(func() { _ = rs.SyncCloseWindow(context.Background(), sid, windowID) })
	}
}

func (s *Store) closeOtherTabs() {
	sess := s.ActiveSession()
	if sess == nil || len(sess.Windows) <= 1 {
		return
	}
	active := s.ActiveWindow()
	if active == nil {
		return
	}
	for _, w := range sess.Windows {
		if w.WindowID != active.WindowID {
			s.disposeWindowBlocks(w)
			if rs, ok := s.backend.(RemoteSyncer); ok {
				sid, wid := sess.SessionID, w.WindowID
				s.goSync(func() { _ = rs.SyncCloseWindow(context.Background(), sid, wid) })
			}
		}
	}
	sess.Windows = []*WindowState{active}
	s.bump()
}

func (s *Store) cycleTab(delta int) {
	sess := s.ActiveSession()
	if sess == nil || len(sess.Windows) < 2 {
		return
	}
	idx := 0
	for i, w := range sess.Windows {
		if w.WindowID == sess.ActiveWindowID {
			idx = i
			break
		}
	}
	next := (idx + delta + len(sess.Windows)) % len(sess.Windows)
	s.SelectWindow(sess.SessionID, sess.Windows[next].WindowID)
}

func (s *Store) moveActiveTab(delta int) {
	sess := s.ActiveSession()
	if sess == nil || delta == 0 || len(sess.Windows) < 2 {
		return
	}
	idx := -1
	for i, w := range sess.Windows {
		if w.WindowID == sess.ActiveWindowID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	target := idx + delta
	if target < 0 {
		target = 0
	}
	if target >= len(sess.Windows) {
		target = len(sess.Windows) - 1
	}
	if target == idx {
		return
	}
	movedID := sess.Windows[idx].WindowID
	sess.Windows[idx], sess.Windows[target] = sess.Windows[target], sess.Windows[idx]
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sid := sess.SessionID
		go func() { _ = rs.SyncMoveWindow(context.Background(), sid, movedID, target) }()
	}
}

func (s *Store) moveTabToIndex(windowID string, target int) {
	if windowID == "" || target < 0 {
		return
	}
	for _, sess := range s.Sessions {
		idx := -1
		for i, w := range sess.Windows {
			if w.WindowID == windowID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		if target >= len(sess.Windows) {
			target = len(sess.Windows) - 1
		}
		if target == idx {
			return
		}
		moved := sess.Windows[idx]
		without := append(sess.Windows[:idx], sess.Windows[idx+1:]...)
		sess.Windows = append(without[:target], append([]*WindowState{moved}, without[target:]...)...)
		s.bump()
		if rs, ok := s.backend.(RemoteSyncer); ok {
			sid := sess.SessionID
			s.goSync(func() { _ = rs.SyncMoveWindow(context.Background(), sid, windowID, target) })
		}
		return
	}
}

func (s *Store) splitPane(dir layout.Direction) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	targetID := win.Layout.FocusedBlockID
	layer := win.Layout.FindLayer(targetID)
	if layer == nil || layer.Tree == nil {
		layer = win.Layout.Tiled
		if layer == nil || layer.Tree == nil {
			return
		}
		if order := layer.Tree.BlockOrder(); len(order) > 0 {
			targetID = order[0]
		}
	}
	var blk *BlockState
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sess := s.ActiveSession()
		if sess == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		bv, err := rs.SyncSplit(ctx, sess.SessionID, targetID, string(dir))
		cancel()
		if err != nil || bv == nil {
			if err != nil {
				s.Notify(err.Error())
			}
			return
		}
		blk = s.createBlockWithID(bv.BlockID, bv.Label)
		if bv.Title != "" {
			blk.Title = bv.Title
		}
		if bv.Pwd != "" {
			blk.Pwd = bv.Pwd
		}
	} else {
		blk = s.newBlock("")
	}
	if err := layer.Tree.Split(targetID, dir, blk.BlockID); err != nil {
		s.disposeBlock(blk.BlockID)
		return
	}
	if s.Settings.Get().AutobalanceSplits {
		layer.Tree.Balance()
	}
	win.Layout.ZoomedBlockID = ""
	win.Layout.FocusedBlockID = blk.BlockID
	s.recordFocus(blk.BlockID)
	s.focusBlockRef(blk.BlockID)
	s.bump()
}

func (s *Store) focusDirection(dir layout.Direction) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	layer := win.Layout.FindLayer(win.Layout.FocusedBlockID)
	if layer == nil || layer.Tree == nil {
		return
	}
	if nextID, ok := layer.Tree.FocusDirection(win.Layout.FocusedBlockID, dir); ok {
		win.Layout.FocusedBlockID = nextID
		s.recordFocus(nextID)
		s.focusBlockRef(nextID)
		s.bump()
	}
}

func (s *Store) cyclePane(delta int) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	var all []string
	for _, layer := range win.Layout.AllLayers() {
		if layer.Minimized || layer.Tree == nil {
			continue
		}
		all = append(all, layer.Tree.BlockOrder()...)
	}
	if len(all) < 2 {
		return
	}
	idx := 0
	for i, id := range all {
		if id == win.Layout.FocusedBlockID {
			idx = i
			break
		}
	}
	next := all[(idx+delta+len(all))%len(all)]
	win.Layout.FocusedBlockID = next
	s.recordFocus(next)
	s.focusBlockRef(next)
	s.bump()
}

func (s *Store) resizePane(dir layout.Direction, amount float64) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	bid := win.Layout.FocusedBlockID
	layer := win.Layout.FindLayer(bid)
	if layer == nil || layer.Tree == nil {
		return
	}
	if err := layer.Tree.Resize(bid, dir, amount); err == nil {
		s.bump()
		if rs, ok := s.backend.(RemoteSyncer); ok {
			if sess := s.ActiveSession(); sess != nil {
				sid := sess.SessionID
				go func() { _ = rs.SyncResizePane(context.Background(), sid, bid, string(dir), amount) }()
			}
		}
	}
}

func (s *Store) balanceSplits() {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil {
		return
	}
	win.Layout.Tiled.Tree.Balance()
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		if sess := s.ActiveSession(); sess != nil {
			go func() { _ = rs.SyncBalance(context.Background(), sess.SessionID, win.WindowID) }()
		}
	}
}

func (s *Store) toggleZoom(blockID string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	if blockID == "" {
		blockID = win.Layout.FocusedBlockID
	}
	if _, err := win.Layout.ToggleZoom(blockID, nil); err == nil {
		s.bump()
		if rs, ok := s.backend.(RemoteSyncer); ok {
			if sess := s.ActiveSession(); sess != nil {
				go func() { _ = rs.SyncZoomBlock(context.Background(), sess.SessionID, blockID) }()
			}
		}
	}
}

func (s *Store) closePane(blockID string) {
	sess := s.ActiveSession()
	win := s.ActiveWindow()
	if sess == nil || win == nil || win.Layout == nil {
		return
	}
	if blockID == "" {
		blockID = win.Layout.FocusedBlockID
	}
	s.closePaneInWindow(sess, win, blockID)
}

func (s *Store) closePaneInWindow(sess *SessionState, win *WindowState, blockID string) {
	if sess == nil || win == nil || win.Layout == nil || blockID == "" {
		return
	}
	layer := win.Layout.FindLayer(blockID)
	if layer == nil {
		return
	}
	focus := s.TakesFocus()
	blk := s.Blocks[blockID]
	label := ""
	if blk != nil {
		label = blk.Title
	}
	entry := UndoEntry{SessionID: sess.SessionID, WindowID: win.WindowID, Label: label, Direction: layout.DirRight}
	if s.usesHostSessions() {
		if layer.Kind == protocol.LayerKindTiled && len(layer.Tree.BlockOrder()) == 1 {
			s.closeTabInSession(sess, win.WindowID) // Undoing brings the whole tab back.
			return
		}
		entry.Panes = []BlockSpec{specOf(blk)}
	}
	s.UndoStack = append(s.UndoStack, entry)
	if layer.Kind == protocol.LayerKindFloating {
		if len(layer.Tree.BlockOrder()) <= 1 {
			lid := layer.LayerID
			_, _ = win.Layout.CloseLayer(lid)
			s.disposeBlock(blockID)
			if focus {
				s.focusBlockRef(win.Layout.FocusedBlockID)
			}
			s.bump()
			if rs, ok := s.backend.(RemoteSyncer); ok {
				sid := sess.SessionID
				go func() { _ = rs.SyncCloseLayer(context.Background(), sid, lid) }()
			}
			return
		}
	}
	nextFocus, empty, err := layer.Tree.Remove(blockID)
	if err != nil {
		return
	}
	if win.Layout.ZoomedBlockID == blockID {
		win.Layout.ZoomedBlockID = ""
	}
	s.disposeBlock(blockID)
	if empty && layer.Kind == protocol.LayerKindTiled {
		s.closeTabInSession(sess, win.WindowID)
		return
	}
	if nextFocus != "" {
		win.Layout.FocusedBlockID = nextFocus
		s.recordFocus(nextFocus)
		if focus {
			s.focusBlockRef(nextFocus)
		}
	}
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sid := sess.SessionID
		s.goSync(func() { _ = rs.SyncCloseBlock(context.Background(), sid, blockID) })
	}
}

func (s *Store) closeOtherPanes() {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil || win.Layout.Tiled == nil || win.Layout.Tiled.Tree == nil {
		return
	}
	keep := win.Layout.FocusedBlockID
	if !win.Layout.Tiled.Tree.Contains(keep) {
		return
	}
	for _, id := range win.Layout.Tiled.Tree.BlockOrder() {
		if id != keep {
			_, _, _ = win.Layout.Tiled.Tree.Remove(id)
			s.disposeBlock(id)
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					sid, bid := sess.SessionID, id
					s.goSync(func() { _ = rs.SyncCloseBlock(context.Background(), sid, bid) })
				}
			}
		}
	}
	win.Layout.ZoomedBlockID = ""
	s.bump()
}

func (s *Store) floatPane(blockID string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	if blockID == "" {
		blockID = win.Layout.FocusedBlockID
	}
	// Keep at least one tiled pane so workspace stays anchored; if only one tiled pane exists, create a new floating pane instead.
	if win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil && len(win.Layout.Tiled.Tree.BlockOrder()) <= 1 && win.Layout.Tiled.Tree.Contains(blockID) {
		s.newFloatingPane()
		return
	}
	if _, err := win.Layout.FloatBlock(blockID, layout.DefaultFloatingBounds); err == nil {
		s.bump()
		if rs, ok := s.backend.(RemoteSyncer); ok {
			if sess := s.ActiveSession(); sess != nil {
				go func() { _, _ = rs.SyncFloatBlock(context.Background(), sess.SessionID, blockID) }()
			}
		}
	}
}

func (s *Store) newFloatingPane() {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	offset := float64(len(win.Layout.Floating)%4) * 0.04
	bounds := [4]float64{0.14 + offset, 0.14 + offset, 0.62, 0.62}
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sess := s.ActiveSession()
		if sess == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		lv, err := rs.SyncNewFloating(ctx, sess.SessionID, win.WindowID, &bounds)
		cancel()
		if err != nil || lv == nil {
			if err != nil {
				s.Notify(err.Error())
			}
			return
		}
		var firstBlockID string
		for _, bv := range lv.Blocks {
			blk := s.createBlockWithID(bv.BlockID, bv.Label)
			if bv.Title != "" {
				blk.Title = bv.Title
			}
			if bv.Pwd != "" {
				blk.Pwd = bv.Pwd
			}
			if firstBlockID == "" {
				firstBlockID = bv.BlockID
			}
		}
		if firstBlockID == "" {
			return
		}
		win.Layout.NewFloatingLayer(lv.LayerID, firstBlockID, lv.Bounds)
		s.recordFocus(firstBlockID)
		s.focusBlockRef(firstBlockID)
		s.bump()
		return
	}
	blk := s.newBlock("float")
	win.Layout.NewFloatingLayer(protocol.NewLayerID(), blk.BlockID, bounds)
	s.recordFocus(blk.BlockID)
	s.bump()
}

func (s *Store) toggleMinimizeFloating(layerID string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	if layerID == "" && len(win.Layout.Floating) > 0 {
		layerID = win.Layout.Floating[len(win.Layout.Floating)-1].LayerID
	}
	for _, fl := range win.Layout.Floating {
		if fl.LayerID == layerID {
			_ = win.Layout.SetLayerMinimized(layerID, !fl.Minimized)
			if !fl.Minimized {
				_ = win.Layout.RaiseLayer(layerID, "")
				if fl.Tree != nil {
					if order := fl.Tree.BlockOrder(); len(order) > 0 {
						win.Layout.FocusedBlockID = order[0]
					}
				}
			}
			s.bump()
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					minState := fl.Minimized
					go func() { _ = rs.SyncMinimizeLayer(context.Background(), sess.SessionID, layerID, minState) }()
				}
			}
			return
		}
	}
}

// RaiseFloating brings a floating layer to the front and focuses its pane.
func (s *Store) RaiseFloating(layerID string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	if err := win.Layout.RaiseLayer(layerID, ""); err == nil {
		for _, fl := range win.Layout.Floating {
			if fl.LayerID == layerID {
				fl.Minimized = false
				if fl.Tree != nil {
					if order := fl.Tree.BlockOrder(); len(order) > 0 {
						win.Layout.FocusedBlockID = order[0]
					}
				}
				break
			}
		}
		s.bump()
	}
}

// MoveFloating updates the normalized position of a floating layer.
func (s *Store) MoveFloating(layerID string, x, y float64) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	for _, fl := range win.Layout.Floating {
		if fl.LayerID == layerID {
			b := fl.Bounds
			b[0] = max(0, min(x, 1-b[2]))
			b[1] = max(0, min(y, 1-b[3]))
			_ = win.Layout.ResizeLayer(layerID, b)
			s.bump()
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					sid := sess.SessionID
					go func() { _ = rs.SyncResizeLayer(context.Background(), sid, layerID, b) }()
				}
			}
			return
		}
	}
}

// ResizeFloating updates the normalized width and height of a floating layer.
func (s *Store) ResizeFloating(layerID string, w, h float64) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	for _, fl := range win.Layout.Floating {
		if fl.LayerID == layerID {
			b := fl.Bounds
			b[2] = max(0.22, min(w, 1-b[0]))
			b[3] = max(0.20, min(h, 1-b[1]))
			_ = win.Layout.ResizeLayer(layerID, b)
			s.bump()
			if rs, ok := s.backend.(RemoteSyncer); ok {
				if sess := s.ActiveSession(); sess != nil {
					sid := sess.SessionID
					go func() { _ = rs.SyncResizeLayer(context.Background(), sid, layerID, b) }()
				}
			}
			return
		}
	}
}

// CloseFloatingLayer removes a floating layer and closes its blocks.
func (s *Store) CloseFloatingLayer(layerID string) {
	win := s.ActiveWindow()
	if win == nil || win.Layout == nil {
		return
	}
	focus := s.TakesFocus()
	removed, err := win.Layout.CloseLayer(layerID)
	if err != nil {
		return
	}
	for _, id := range removed {
		s.disposeBlock(id)
	}
	if focus {
		s.focusBlockRef(win.Layout.FocusedBlockID)
	}
	s.bump()
	if rs, ok := s.backend.(RemoteSyncer); ok {
		if sess := s.ActiveSession(); sess != nil {
			go func() { _ = rs.SyncCloseLayer(context.Background(), sess.SessionID, layerID) }()
		}
	}
}

func (s *Store) undoClose() {
	if rs, ok := s.backend.(RemoteSyncer); ok {
		if sess := s.ActiveSession(); sess != nil {
			sid := sess.SessionID
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				sv, err := rs.SyncUndoClose(ctx, sid)
				cancel()
				if err == nil && sv != nil {
					s.post(func() { s.scheduleRemoteSync() })
				}
			}()
			if len(s.UndoStack) > 0 {
				s.UndoStack = s.UndoStack[:len(s.UndoStack)-1]
			}
			return
		}
	}
	if len(s.UndoStack) == 0 {
		return
	}
	entry := s.UndoStack[len(s.UndoStack)-1]
	if s.usesHostSessions() {
		if s.reopen(entry) {
			s.UndoStack = s.UndoStack[:len(s.UndoStack)-1]
		}
		return
	}
	s.UndoStack = s.UndoStack[:len(s.UndoStack)-1]
	if entry.IsTab {
		s.newTab(entry.Label)
	} else {
		dir := entry.Direction
		if dir == "" {
			dir = layout.DirRight
		}
		s.splitPane(dir)
	}
}

func (s *Store) enterCopyMode() {
	blk := s.ActiveBlock()
	if blk == nil {
		return
	}
	raw := ""
	if blk.Terminal != nil {
		raw = blk.Terminal.Text()
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	lastRow := len(lines) - 1
	blk.CopyMode = CopyModeState{
		Active:    true,
		Mode:      "normal",
		Lines:     lines,
		Row:       lastRow,
		Col:       0,
		AnchorRow: lastRow,
		AnchorCol: 0,
	}
	s.bump()
}

func (s *Store) exitCopyMode() {
	blk := s.ActiveBlock()
	if blk == nil || !blk.CopyMode.Active {
		return
	}
	blk.CopyMode.Active = false
	blk.CopyMode.Mode = ""
	s.bump()
	s.focusBlockRef(blk.BlockID)
}

func (s *Store) disposeWindowBlocks(w *WindowState) {
	if w == nil || w.Layout == nil {
		return
	}
	for _, layer := range w.Layout.AllLayers() {
		if layer.Tree == nil {
			continue
		}
		for _, id := range layer.Tree.BlockOrder() {
			s.disposeBlock(id)
		}
	}
}

func (s *Store) disposeBlock(blockID string) {
	blk := s.Blocks[blockID]
	if blk == nil {
		return
	}
	delete(s.Blocks, blockID)
	if blk.Terminal != nil {
		_ = blk.Terminal.Close()
	}
	if s.opts.OnClose != nil {
		if blk.Conn != nil {
			blk.SessionID = blk.Conn.SessionID()
		}
		s.opts.OnClose(blk)
	}
}

func (s *Store) findWindowArg(args map[string]any) *WindowState {
	if id := strArg(args, "window_id", ""); id != "" {
		for _, sess := range s.Sessions {
			for _, w := range sess.Windows {
				if w.WindowID == id {
					return w
				}
			}
		}
	}
	return s.ActiveWindow()
}

// ApplySearchQuery drives Terminal.Search for a block's Find Bar.
func (s *Store) ApplySearchQuery(blockID, query string) {
	blk := s.Blocks[blockID]
	if blk == nil {
		return
	}
	blk.FindQuery = query
	if blk.Terminal != nil {
		if query == "" {
			blk.Terminal.EndSearch()
			blk.SearchStatus = terminal.SearchStatus{}
		} else {
			blk.Terminal.Search(query)
		}
	}
	s.bumpStatus()
}

func strArg(args map[string]any, key, def string) string {
	if v, ok := args[key]; ok {
		if str, ok := v.(string); ok {
			return str
		}
	}
	return def
}

func intArg(args map[string]any, key string, def int) int {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(n)
		}
	}
	return def
}

func floatArg(args map[string]any, key string, def float64) float64 {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case float64:
			return n
		case int:
			return float64(n)
		}
	}
	return def
}

func parseDirection(s string) layout.Direction {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "left":
		return layout.DirLeft
	case "up":
		return layout.DirUp
	case "down":
		return layout.DirDown
	case "auto":
		return layout.DirAuto
	default:
		return layout.DirRight
	}
}
