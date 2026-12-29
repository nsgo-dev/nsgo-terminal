package state

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/sysinfo"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	segjson "github.com/segmentio/encoding/json"
)

func (s *Store) createSpecialBlockWithID(blockID, flavor, label, urlStr, filePath, diffSource, pwd string) *BlockState {
	if label == "" {
		switch flavor {
		case "browser":
			label = "Browser"
		case "diff":
			label = "Git Diff"
		case "markdown":
			label = "Markdown"
		case "file":
			label = "File"
		default:
			label = flavor
		}
	}
	title := label
	if flavor == "browser" && urlStr != "" {
		title = urlStr
	} else if filePath != "" {
		title = filepath.Base(filePath)
	}
	if pwd == "" && !strings.HasPrefix(flavor, HostFlavorPrefix) {
		if wd, err := os.Getwd(); err == nil {
			pwd = wd
		}
	}
	blk := &BlockState{
		BlockID:    blockID,
		Label:      label,
		Flavor:     flavor,
		URL:        urlStr,
		FilePath:   filePath,
		DiffSource: diffSource,
		Title:      title,
		Pwd:        pwd,
		Status:     protocol.ProgramStatus{State: protocol.ProgramStateIdle},
		CreatedAt:  time.Now(),
	}
	s.Blocks[blockID] = blk
	return blk
}

// OpenSpecialPane opens a built-in non-terminal split pane (browser, diff, markdown, or file)
// beside the currently focused pane. When connected to a Weft server, the block is created
// authoritatively on the server via split.new so remote sync preserves it and remote RPCs work.
func (s *Store) OpenSpecialPane(flavor, label, urlOrPath, diffSource string) *BlockState {
	sess := s.ActiveSession()
	win := s.ActiveWindow()
	if sess == nil || win == nil || win.Layout == nil || win.Layout.Tiled == nil {
		return nil
	}
	pwd := ""
	if active := s.ActiveBlock(); active != nil && active.Pwd != "" && active.Pwd != "~" {
		pwd = active.Pwd
	}
	var urlStr, filePath string
	switch flavor {
	case "browser":
		urlStr = strings.TrimSpace(urlOrPath)
		if urlStr == "" {
			urlStr = "http://127.0.0.1:3000"
		}
	case "markdown", "file":
		filePath = strings.TrimSpace(urlOrPath)
	case "diff":
		if diffSource == "" {
			diffSource = "unstaged"
		}
	}

	target := win.Layout.FocusedBlockID
	if rs, ok := s.backend.(RemoteSyncer); ok && target != "" {
		args := map[string]any{}
		switch flavor {
		case "browser":
			args["url"] = urlStr
		case "markdown", "file":
			args["path"] = filePath
		case "diff":
			args["source"] = diffSource
		}
		params := map[string]any{
			"target_block_id": target,
			"direction":       "right",
			"flavor":          flavor,
			"label":           label,
			"dir":             pwd,
			"args":            args,
			"focus":           true,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		res, err := rs.SyncRawCall(ctx, "split.new", sess.SessionID, params)
		cancel()
		if err == nil && res != nil {
			if raw, merr := segjson.Marshal(res); merr == nil {
				var bv protocol.BlockView
				if uerr := segjson.Unmarshal(raw, &bv); uerr == nil && bv.BlockID != "" {
					blk := s.createSpecialBlockWithID(bv.BlockID, flavor, label, urlStr, filePath, diffSource, pwd)
					if bv.Title != "" {
						blk.Title = bv.Title
					}
					if bv.URL != "" {
						blk.URL = bv.URL
					}
					if bv.FilePath != "" {
						blk.FilePath = bv.FilePath
					}
					if bv.DiffSource != "" {
						blk.DiffSource = bv.DiffSource
					}
					if win.Layout.Tiled.Tree == nil {
						win.Layout.Tiled.Tree = layout.NewTree(blk.BlockID)
					} else {
						_ = win.Layout.Tiled.Tree.Split(target, layout.DirRight, blk.BlockID)
					}
					win.Layout.FocusedBlockID = blk.BlockID
					win.Layout.ZoomedBlockID = ""
					s.bump()
					return blk
				}
			}
		}
	}

	blk := s.createSpecialBlockWithID(protocol.NewBlockID(), flavor, label, urlStr, filePath, diffSource, pwd)
	if win.Layout.Tiled.Tree == nil {
		win.Layout.Tiled.Tree = layout.NewTree(blk.BlockID)
	} else {
		_ = win.Layout.Tiled.Tree.Split(target, layout.DirRight, blk.BlockID)
	}
	win.Layout.FocusedBlockID = blk.BlockID
	win.Layout.ZoomedBlockID = ""
	s.bump()
	return blk
}

// HasRemoteServer reports whether the Store is currently connected to a Weft server daemon/host.
func (s *Store) HasRemoteServer() bool {
	s.mu.Lock()
	_, ok := s.backend.(RemoteSyncer)
	s.mu.Unlock()
	return ok
}

// CallServerRPC invokes an RPC method on the connected Weft server for the active session.
func (s *Store) CallServerRPC(ctx context.Context, method string, params map[string]any) (any, error) {
	s.mu.Lock()
	rs, ok := s.backend.(RemoteSyncer)
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("not connected to remote server")
	}
	sessID := core.Untracked(s.cx, s.ActiveSessionID.Get)
	return rs.SyncRawCall(ctx, method, sessID, params)
}

// JumpNextUnread focuses the highest-priority unread/attention pane across all sessions & tabs
// (priority: blocked -> error -> unread done/notification), matching cmux's Cmd+Shift+U workflow.
func (s *Store) JumpNextUnread() bool {
	activeBlk := s.ActiveBlock()
	activeID := ""
	if activeBlk != nil {
		activeID = activeBlk.BlockID
	}

	type candidate struct {
		blockID  string
		priority int
	}
	var best *candidate
	consider := func(bid string, prio int) {
		if bid == activeID {
			return
		}
		if best == nil || prio < best.priority {
			best = &candidate{blockID: bid, priority: prio}
		}
	}

	for _, sess := range s.Sessions {
		for _, w := range sess.Windows {
			if w.Layout == nil {
				continue
			}
			for _, layer := range w.Layout.AllLayers() {
				if layer.Tree == nil {
					continue
				}
				for _, bid := range layer.Tree.BlockOrder() {
					blk := s.Blocks[bid]
					if blk == nil {
						continue
					}
					switch {
					case blk.Status.State == protocol.ProgramStateBlocked:
						consider(bid, 0)
					case blk.Status.State == protocol.ProgramStateError && blk.Unread:
						consider(bid, 1)
					case blk.Unread || w.Unread:
						consider(bid, 2)
					case blk.Status.State == protocol.ProgramStateError:
						consider(bid, 3)
					}
				}
			}
		}
	}
	if best == nil {
		s.Notify("No unread agent alerts")
		return false
	}
	s.FocusBlock(best.blockID)
	return true
}

// QueuePrompt queues a prompt for blockID (submitting immediately if idle, or holding in FIFO
// order while working/blocked so it never fires into a pending approval dialog).
func (s *Store) QueuePrompt(blockID, text string, submitNow bool) error {
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return nil
	}
	if blockID == "" {
		if blk := s.ActiveBlock(); blk != nil {
			blockID = blk.BlockID
		}
	}
	blk := s.Blocks[blockID]
	if blk == nil {
		return fmt.Errorf("block not found")
	}
	if blk.ReadOnly {
		s.Notify(s.Strings().PaneLockedNotice)
		return fmt.Errorf("pane is read-only")
	}

	// Remote server owns authoritative queue when connected.
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sessID := s.ActiveSessionID.Get()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			res, err := rs.SyncRawCall(ctx, "weft.terminal.queue_prompt", sessID, map[string]any{
				"block_id": blockID,
				"text":     text,
				"now":      submitNow,
				"source":   "gui",
			})
			cancel()
			if err != nil {
				s.post(func() { s.Notify(err.Error()) })
				return
			}
			s.refreshBlockPromptQueueAsync(sessID, blockID)
			if m, ok := res.(map[string]any); ok {
				if st, _ := m["status"].(string); st == "queued" {
					if qf, ok := m["queued"].(float64); ok {
						s.post(func() { s.Notify(fmt.Sprintf("Queued prompt (%d pending)", int(qf))) })
					}
				}
			}
		}()
		return nil
	}

	if blk.Status.State == protocol.ProgramStateBlocked {
		if submitNow {
			err := fmt.Errorf("pane is awaiting approval; refusing immediate submit")
			s.Notify(err.Error())
			return err
		}
		blk.QueuedPrompts = append(blk.QueuedPrompts, protocol.QueuedPrompt{
			ID:        fmt.Sprintf("pq_%d", time.Now().UnixNano()),
			Text:      text,
			Source:    "gui",
			CreatedAt: time.Now(),
		})
		s.bumpStatus()
		s.Notify(fmt.Sprintf("Queued prompt (%d pending)", len(blk.QueuedPrompts)))
		return nil
	}
	if !submitNow && (blk.Status.State == protocol.ProgramStateWorking || len(blk.QueuedPrompts) > 0) {
		blk.QueuedPrompts = append(blk.QueuedPrompts, protocol.QueuedPrompt{
			ID:        fmt.Sprintf("pq_%d", time.Now().UnixNano()),
			Text:      text,
			Source:    "gui",
			CreatedAt: time.Now(),
		})
		s.bumpStatus()
		s.Notify(fmt.Sprintf("Queued prompt (%d pending)", len(blk.QueuedPrompts)))
		return nil
	}
	s.SendQuickReply(blockID, text+"\r")
	return nil
}

func (s *Store) flushLocalPromptQueue(blockID string) {
	blk := s.Blocks[blockID]
	if blk == nil || len(blk.QueuedPrompts) == 0 || blk.ReadOnly {
		return
	}
	if blk.Status.State == protocol.ProgramStateBlocked || blk.Status.State == protocol.ProgramStateWorking {
		return
	}
	next := blk.QueuedPrompts[0]
	blk.QueuedPrompts = append([]protocol.QueuedPrompt(nil), blk.QueuedPrompts[1:]...)
	s.bumpStatus()
	s.SendQuickReply(blockID, next.Text+"\r")
}

// MoveSession reorders sessions in-place (used by drag-and-drop sidebar reordering).
func (s *Store) MoveSession(fromIdx, toIdx int) {
	if fromIdx < 0 || fromIdx >= len(s.Sessions) || toIdx < 0 || toIdx >= len(s.Sessions) || fromIdx == toIdx {
		return
	}
	item := s.Sessions[fromIdx]
	s.Sessions = append(s.Sessions[:fromIdx], s.Sessions[fromIdx+1:]...)
	if toIdx > len(s.Sessions) {
		toIdx = len(s.Sessions)
	}
	s.Sessions = append(s.Sessions[:toIdx], append([]*SessionState{item}, s.Sessions[toIdx:]...)...)
	s.bump()
}

// RefreshContextAsync refreshes Git branch/dirty status for the active pane and
// listening ports owned by terminal blocks on the connected Weft host.
func (s *Store) RefreshContextAsync() {
	if s.opts.DemoMode {
		return
	}
	s.mu.Lock()
	backend := s.backend
	s.mu.Unlock()

	if runtime.GOOS != "ios" && runtime.GOOS != "android" && runtime.GOOS != "js" {
		if blk := s.ActiveBlock(); blk != nil && blk.Pwd != "" && blk.Pwd != "~" {
			s.refreshBlockGitAsync(blk.BlockID, blk.Pwd)
		}
	}

	if rs, ok := backend.(RemoteSyncer); ok {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			ports, err := rs.SyncServerPorts(ctx, "")
			if err != nil {
				return
			}
			s.post(func() {
				if s.closed.Load() {
					return
				}
				s.mu.Lock()
				same := s.backend == backend
				s.mu.Unlock()
				if same {
					s.ListeningPorts.Set(ports)
				}
			})
		}()
		return
	}

	if runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "js" {
		return
	}

	// Standalone local backend: scope port discovery strictly to live local Weft PTY trees.
	s.post(func() {
		if s.closed.Load() {
			return
		}
		rootToBlock := make(map[int]string, len(s.Blocks))
		unresolved := make(map[string]bool)
		for id, blk := range s.Blocks {
			if blk == nil || blk.Exited || (blk.Flavor != "" && blk.Flavor != "terminal") {
				continue
			}
			if blk.ShellPID > 0 {
				rootToBlock[blk.ShellPID] = id
			} else {
				unresolved[id] = true
			}
		}
		go func() {
			if len(unresolved) > 0 {
				if byBlock := sysinfo.BlockPIDsFromEnv(os.Getpid()); len(byBlock) > 0 {
					var discovered map[string]int
					for id := range unresolved {
						if pid := byBlock[id]; pid > 0 {
							rootToBlock[pid] = id
							if discovered == nil {
								discovered = make(map[string]int)
							}
							discovered[id] = pid
						}
					}
					if len(discovered) > 0 {
						s.post(func() {
							for id, pid := range discovered {
								if b := s.Blocks[id]; b != nil && b.ShellPID == 0 {
									b.ShellPID = pid
								}
							}
						})
					}
				}
			}
			ports := sysinfo.ListeningPortsForTrees(rootToBlock, 0)
			s.post(func() {
				if s.closed.Load() {
					return
				}
				s.mu.Lock()
				same := s.backend == backend
				s.mu.Unlock()
				if same {
					s.ListeningPorts.Set(ports)
				}
			})
		}()
	})
}

// PortBrowserTarget returns the display title and URL for opening a host-discovered
// listening port in the built-in Browser split pane.
func (s *Store) PortBrowserTarget(port int) (title, targetURL string) {
	host := "127.0.0.1"
	displayHost := "localhost"
	s.mu.Lock()
	b := s.backend
	s.mu.Unlock()
	if b != nil {
		addr := strings.TrimSpace(b.Address())
		if strings.HasPrefix(addr, "tcp://") || strings.HasPrefix(addr, "ws://") || strings.HasPrefix(addr, "wss://") {
			if u, err := url.Parse(addr); err == nil {
				h := strings.TrimSpace(u.Hostname())
				if h != "" && h != "127.0.0.1" && h != "localhost" && h != "::1" && h != "0.0.0.0" && h != "::" {
					host = h
					displayHost = h
				}
			}
		}
	}
	return fmt.Sprintf("%s:%d", displayHost, port), fmt.Sprintf("http://%s:%d", host, port)
}

func (s *Store) refreshBlockGitAsync(blockID, dir string) {
	if s.opts.DemoMode || dir == "" || dir == "~" {
		return
	}
	// The directory may be on another computer, and an embedded Store shows no Git state anyway.
	if s.usesHostSessions() {
		return
	}
	go func() {
		gi := sysinfo.InspectGit(dir)
		s.post(func() {
			if s.closed.Load() {
				return
			}
			if b := s.Blocks[blockID]; b != nil && (b.GitBranch != gi.Branch || b.GitDirty != gi.Dirty) {
				b.GitBranch = gi.Branch
				b.GitDirty = gi.Dirty
				s.bumpStatus()
			}
		})
	}()
}

// ListRecipes returns built-in and user-saved workspace layout recipes.
func (s *Store) ListRecipes() []config.Recipe {
	recipes, err := config.LoadRecipes(s.recipesDir())
	if err != nil {
		return config.BuiltInRecipes()
	}
	return recipes
}

// SaveRecipe saves the current active session's tab/split layout as a named recipe.
func (s *Store) SaveRecipe(name, desc string) {
	sess := s.ActiveSession()
	if sess == nil {
		return
	}
	recipe := config.Recipe{Name: name, Description: desc}
	for _, w := range sess.Windows {
		rw := config.RecipeWindow{Label: w.Label}
		if w.Layout != nil && w.Layout.Tiled != nil && w.Layout.Tiled.Tree != nil {
			rw.Tree = s.snapshotLocalRecipeNode(w.Layout.Tiled.Tree.Root)
		}
		recipe.Windows = append(recipe.Windows, rw)
	}
	if _, err := config.SaveRecipe(s.recipesDir(), recipe); err != nil {
		s.Notify("Save recipe failed: " + err.Error())
		return
	}
	s.Notify("Saved recipe \"" + name + "\"")
}

func (s *Store) snapshotLocalRecipeNode(n *layout.Node) *config.RecipeNode {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		rn := &config.RecipeNode{Flavor: "terminal"}
		if blk := s.Blocks[n.BlockID]; blk != nil {
			rn.Label = blk.Label
			rn.Dir = blk.Pwd
			if blk.Flavor != "" {
				rn.Flavor = blk.Flavor
			}
			rn.URL = blk.URL
			rn.Path = blk.FilePath
		}
		return rn
	}
	return &config.RecipeNode{
		Axis:   string(n.Axis),
		Ratio:  n.Ratio,
		First:  s.snapshotLocalRecipeNode(n.First),
		Second: s.snapshotLocalRecipeNode(n.Second),
	}
}

// OpenRecipe applies a named workspace layout recipe into the current session.
func (s *Store) OpenRecipe(name string) {
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sessID := s.ActiveSessionID.Get()
		pwd := ""
		if blk := s.ActiveBlock(); blk != nil && blk.Pwd != "" && blk.Pwd != "~" {
			pwd = blk.Pwd
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			_, err := rs.SyncRawCall(ctx, "recipe.open", sessID, map[string]any{
				"name": name,
				"dir":  pwd,
			})
			cancel()
			s.post(func() {
				if err != nil {
					s.Notify(err.Error())
					return
				}
				s.scheduleRemoteSync()
				s.Notify("Opened recipe \"" + name + "\"")
			})
		}()
		return
	}
	recipe, ok, err := config.GetRecipe(s.recipesDir(), name)
	if err != nil || !ok {
		s.Notify("Recipe not found: " + name)
		return
	}
	for _, rw := range recipe.Windows {
		s.newTab(rw.Label)
		w := s.ActiveWindow()
		if w == nil || rw.Tree == nil || w.Layout == nil {
			continue
		}
		s.applyLocalRecipeSplits(w, w.Layout.FocusedBlockID, rw.Tree)
	}
	s.Notify("Opened recipe \"" + recipe.Name + "\"")
}

func (s *Store) refreshBlockPromptQueueAsync(sessionID, blockID string) {
	if blockID == "" {
		return
	}
	s.mu.Lock()
	rs, ok := s.backend.(RemoteSyncer)
	s.mu.Unlock()
	if !ok {
		return
	}
	if sessionID == "" {
		sessionID = core.Untracked(s.cx, s.ActiveSessionID.Get)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		res, err := rs.SyncRawCall(ctx, "weft.terminal.queue_list", sessionID, map[string]any{"block_id": blockID})
		cancel()
		if err != nil || res == nil {
			return
		}
		raw, merr := segjson.Marshal(res)
		if merr != nil {
			return
		}
		var payload struct {
			Prompts []protocol.QueuedPrompt `json:"prompts"`
		}
		if uerr := segjson.Unmarshal(raw, &payload); uerr != nil {
			return
		}
		s.post(func() {
			if s.closed.Load() {
				return
			}
			if blk := s.Blocks[blockID]; blk != nil {
				blk.QueuedPrompts = payload.Prompts
				s.bumpStatus()
			}
		})
	}()
}

func (s *Store) applyLocalRecipeSplits(w *WindowState, anchorBlockID string, node *config.RecipeNode) {
	if node == nil || (node.First == nil && node.Second == nil) {
		return
	}
	dir := layout.DirRight
	if strings.EqualFold(node.Axis, string(layout.AxisVertical)) {
		dir = layout.DirDown
	}
	second := node.Second
	for second != nil && (second.First != nil || second.Second != nil) {
		second = second.First
	}
	var newBlk *BlockState
	if second != nil && second.Flavor != "" && second.Flavor != "terminal" {
		newBlk = s.createSpecialBlockWithID(protocol.NewBlockID(), second.Flavor, second.Label, second.URL, second.Path, "unstaged", second.Dir)
	} else {
		lbl := ""
		if second != nil {
			lbl = second.Label
		}
		newBlk = s.createBlockWithID(protocol.NewBlockID(), lbl)
	}
	if w.Layout.Tiled.Tree != nil {
		_ = w.Layout.Tiled.Tree.Split(anchorBlockID, dir, newBlk.BlockID)
	}
	s.applyLocalRecipeSplits(w, anchorBlockID, node.First)
	s.applyLocalRecipeSplits(w, newBlk.BlockID, node.Second)
	s.bump()
}

// ImportGhosttyConfig imports settings from ~/.config/ghostty/config (or path) live into Store.Settings.
func (s *Store) ImportGhosttyConfig(path string) error {
	imp, err := config.ImportExternalConfig("ghostty", path)
	if err != nil {
		s.Notify(err.Error())
		return err
	}
	s.UpdateSettings(func(st *Settings) {
		st.ApplyLuaSettings(imp.Settings)
	})
	s.Notify(fmt.Sprintf("Imported %d Ghostty settings", len(imp.Settings)))
	return nil
}

// ClearQueuedPrompts clears all queued follow-up prompts for blockID.
func (s *Store) ClearQueuedPrompts(blockID string) {
	if blockID == "" {
		if blk := s.ActiveBlock(); blk != nil {
			blockID = blk.BlockID
		}
	}
	if rs, ok := s.backend.(RemoteSyncer); ok {
		sessID := s.ActiveSessionID.Get()
		go func() {
			_, _ = rs.SyncRawCall(context.Background(), "weft.terminal.queue_clear", sessID, map[string]any{"block_id": blockID})
		}()
	}
	if blk := s.Blocks[blockID]; blk != nil && len(blk.QueuedPrompts) > 0 {
		blk.QueuedPrompts = nil
		s.bumpStatus()
	}
}

// AddAgentMessage appends a live inter-agent message to the GUI inbox.
func (s *Store) AddAgentMessage(msg protocol.AgentMessage) {
	cur := append([]protocol.AgentMessage(nil), s.AgentInbox.Get()...)
	cur = append(cur, msg)
	if len(cur) > 64 {
		cur = cur[len(cur)-64:]
	}
	s.AgentInbox.Set(cur)
	s.bumpStatus()
}

// ClearAgentInbox clears displayed messages in the GUI Agent Inbox.
func (s *Store) ClearAgentInbox() {
	s.AgentInbox.Set(nil)
	s.bumpStatus()
}

// HandleTerminalLink intercepts activated terminal links: localhost URLs open directly
// in Weft's built-in Browser split pane; local files open in built-in Markdown/File panes;
// external URLs fall through to the OS browser.
func (s *Store) HandleTerminalLink(link terminal.Link) bool {
	if e := s.opts.Embed; e != nil {
		return e.OnOpenLink != nil && e.OnOpenLink(link)
	}
	if !s.Allowed("client.browser.open") {
		return false
	}
	if link.Path != "" && s.opts.Open == nil {
		fi, err := os.Stat(link.Path)
		if err == nil && !fi.IsDir() {
			lower := strings.ToLower(link.Path)
			flavor := "file"
			if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") {
				flavor = "markdown"
			}
			s.OpenSpecialPane(flavor, filepath.Base(link.Path), link.Path, "")
			return true
		}
	}
	u := strings.TrimSpace(link.URL)
	lowerU := strings.ToLower(u)
	if strings.HasPrefix(lowerU, "http://127.0.0.1") || strings.HasPrefix(lowerU, "http://localhost") || strings.HasPrefix(lowerU, "http://[::1]") {
		s.OpenSpecialPane("browser", u, u, "")
		return true
	}
	return false
}

// OpenLocalFiles handles OS-level file opens (Finder/Dock) by opening files in built-in
// Markdown/File viewer split panes.
func (s *Store) OpenLocalFiles(paths []string) {
	if !s.Allowed("client.file.open_pane") {
		return
	}
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			continue
		}
		lower := strings.ToLower(p)
		flavor := "file"
		if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") {
			flavor = "markdown"
		}
		s.OpenSpecialPane(flavor, filepath.Base(p), p, "")
	}
}
