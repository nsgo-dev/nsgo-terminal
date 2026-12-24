package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// hostEntry represents a saved host shortcut stored in hosts.list.
type hostEntry struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Address string `json:"address"`
	Scheme  string `json:"scheme,omitempty"`
}

func (s *runState) hostsListPath() string {
	if env := s.getenv("WEFT_HOSTS_FILE"); env != "" {
		return env
	}
	if runtime.GOOS == "windows" {
		if appData := s.getenv("AppData"); appData != "" {
			return filepath.Join(appData, "weft", "hosts.list")
		}
		if dir, err := os.UserConfigDir(); err == nil && dir != "" {
			return filepath.Join(dir, "weft", "hosts.list")
		}
		return filepath.Join("weft", "hosts.list")
	}
	if xdg := s.getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "weft", "hosts.list")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "weft", "hosts.list")
	}
	return filepath.Join(".config", "weft", "hosts.list")
}

func (s *runState) loadHosts() ([]hostEntry, error) {
	path := s.hostsListPath()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read hosts list %q: %w", path, err)
	}
	defer f.Close()

	var entries []hostEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		var entry hostEntry
		if len(fields) >= 3 && strings.HasPrefix(fields[0], protocol.PrefixHost) {
			entry = hostEntry{
				ID:      fields[0],
				Label:   fields[1],
				Address: fields[2],
			}
		} else {
			entry = hostEntry{
				ID:      protocol.PrefixHost + fields[0],
				Label:   fields[0],
				Address: fields[1],
			}
		}
		if parsed, err := client.ParseAddress(entry.Address); err == nil {
			entry.Scheme = string(parsed.Scheme)
		}
		entries = append(entries, entry)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan hosts list %q: %w", path, err)
	}
	return entries, nil
}

func (s *runState) saveHosts(entries []hostEntry) error {
	path := s.hostsListPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create hosts config dir: %w", err)
	}
	var b strings.Builder
	b.WriteString("# Weft remote hosts list: <id> <label> <address>\n")
	for _, e := range entries {
		id := e.ID
		if id == "" {
			id = protocol.NewHostID()
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\n", id, e.Label, e.Address)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func (s *runState) resolveHostSpec(spec string) (string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", fmt.Errorf("empty server address")
	}
	// If it already parses as a valid transport address, use it directly.
	if _, err := client.ParseAddress(spec); err == nil {
		return spec, nil
	}
	hosts, err := s.loadHosts()
	if err != nil {
		return "", err
	}
	for _, h := range hosts {
		if h.Label == spec || h.ID == spec || strings.EqualFold(h.Label, spec) {
			return h.Address, nil
		}
	}
	return "", fmt.Errorf("unknown server or host label %q", spec)
}

// shortID formats a Weft resource ID for compact human display.
func shortID(id string) string {
	if idx := strings.IndexByte(id, ':'); idx >= 0 {
		rest := id[idx+1:]
		if len(rest) > 8 {
			return id[:idx+1] + rest[:8]
		}
	}
	return id
}

// matchIDOrSuffix reports whether fullID matches query exactly or via unique UUID prefix/suffix.
func matchIDOrSuffix(fullID, prefix, query string) bool {
	if fullID == query {
		return true
	}
	trimmed := strings.TrimPrefix(fullID, prefix)
	qTrimmed := strings.TrimPrefix(query, prefix)
	if trimmed == "" || qTrimmed == "" {
		return false
	}
	if trimmed == qTrimmed {
		return true
	}
	if len(qTrimmed) >= 4 && (strings.HasPrefix(trimmed, qTrimmed) || strings.HasSuffix(trimmed, qTrimmed)) {
		return true
	}
	return false
}

// resolveSessionID resolves a session target by full ID, UUID prefix/suffix,
// exact/case-insensitive label, 1-based index, $WEFT_BLOCK owner, or single/active session.
func (s *runState) resolveSessionID(ctx context.Context, c *client.Client, requested string) (string, error) {
	target := strings.TrimSpace(requested)
	if target == "" {
		target = strings.TrimSpace(s.global.Session)
	}
	// A transferred tab retains the shell's original WEFT_SESSION. Prefer the live block owner.
	if target == "" && s.global.Block == "" && s.getenv("WEFT_BLOCK") == "" {
		target = s.getenv("WEFT_SESSION")
	}

	sessions, err := c.ListSessions(ctx)
	if err != nil {
		return "", err
	}

	if target != "" {
		return matchSessionSummary(sessions, target)
	}

	// If a block target is specified (via -b or $WEFT_BLOCK), prefer the session owning it.
	blockHint := strings.TrimSpace(s.global.Block)
	if blockHint == "" {
		blockHint = s.getenv("WEFT_BLOCK")
	}
	if blockHint != "" {
		var owner string
		for _, sess := range sessions {
			view, err := c.ViewSession(ctx, sess.SessionID)
			if err != nil || view == nil {
				continue
			}
			if b, ok := findBlockInSessionView(view, blockHint); ok {
				if b.Block.BlockID == blockHint {
					return sess.SessionID, nil
				}
				if owner != "" {
					return "", fmt.Errorf("ambiguous block %q, specify a session with -s", blockHint)
				}
				owner = sess.SessionID
			}
		}
		if owner != "" {
			return owner, nil
		}
		if hint := s.getenv("WEFT_SESSION"); hint != "" {
			return matchSessionSummary(sessions, hint)
		}
	}

	if len(sessions) == 0 {
		return "", fmt.Errorf("no sessions found (create one with 'weft new')")
	}
	if len(sessions) == 1 {
		return sessions[0].SessionID, nil
	}

	// Multiple sessions: check caller identity for an active session attachment.
	if who, err := c.WhoAmI(ctx); err == nil && who != nil && who.SessionID != "" {
		for _, sess := range sessions {
			if sess.SessionID == who.SessionID {
				return sess.SessionID, nil
			}
		}
	}

	return "", fmt.Errorf("multiple sessions active (%d); specify one with -s/--session", len(sessions))
}

func matchSessionSummary(sessions []protocol.SessionSummary, query string) (string, error) {
	// 1. Exact ID match.
	for _, sess := range sessions {
		if sess.SessionID == query {
			return sess.SessionID, nil
		}
	}
	// 2. Exact label match.
	var labelMatches []string
	for _, sess := range sessions {
		if sess.Label != "" && sess.Label == query {
			labelMatches = append(labelMatches, sess.SessionID)
		}
	}
	if len(labelMatches) == 1 {
		return labelMatches[0], nil
	}
	if len(labelMatches) > 1 {
		return "", fmt.Errorf("ambiguous session label %q (%d matches)", query, len(labelMatches))
	}

	// 3. 1-based index match.
	if idx, err := strconv.Atoi(query); err == nil && idx >= 1 && idx <= len(sessions) {
		return sessions[idx-1].SessionID, nil
	}

	// 4. Case-insensitive label or UUID suffix/prefix match.
	var fuzzy []string
	for _, sess := range sessions {
		if (sess.Label != "" && strings.EqualFold(sess.Label, query)) ||
			matchIDOrSuffix(sess.SessionID, protocol.PrefixSession, query) {
			fuzzy = append(fuzzy, sess.SessionID)
		}
	}
	if len(fuzzy) == 1 {
		return fuzzy[0], nil
	}
	if len(fuzzy) > 1 {
		return "", fmt.Errorf("ambiguous session target %q (%d matches)", query, len(fuzzy))
	}
	return "", fmt.Errorf("session %q not found", query)
}

// resolveWindow prefers an explicit window, then the calling block's owner, WEFT_WINDOW and finally the session's active window.
func (s *runState) resolveWindow(ctx context.Context, c *client.Client, sessionID, requested string) (*protocol.SessionView, *protocol.WindowView, error) {
	view, err := c.ViewSession(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	target := strings.TrimSpace(requested)
	if target == "" {
		target = strings.TrimSpace(s.global.Window)
	}
	if target == "" {
		block := strings.TrimSpace(s.global.Block)
		if block == "" && (s.global.Session == "" || sessionID == s.getenv("WEFT_SESSION")) {
			block = s.getenv("WEFT_BLOCK")
		}
		if block != "" {
			owner, ok := findBlockInSessionView(view, block)
			if !ok {
				return view, nil, fmt.Errorf("block %q not found or ambiguous in session %s", block, shortID(sessionID))
			}
			target = owner.WindowID
		} else if s.global.Session == "" || sessionID == s.getenv("WEFT_SESSION") {
			target = s.getenv("WEFT_WINDOW")
		}
	}

	if target == "" {
		if view.ActiveWindowID != "" {
			for i := range view.Windows {
				if view.Windows[i].WindowID == view.ActiveWindowID {
					return view, &view.Windows[i], nil
				}
			}
		}
		if len(view.Windows) > 0 {
			return view, &view.Windows[0], nil
		}
		return view, nil, fmt.Errorf("session %s has no windows", shortID(sessionID))
	}

	win, err := matchWindowInView(view, target)
	if err != nil {
		return view, nil, err
	}
	return view, win, nil
}

func matchWindowInView(view *protocol.SessionView, query string) (*protocol.WindowView, error) {
	for i := range view.Windows {
		if view.Windows[i].WindowID == query {
			return &view.Windows[i], nil
		}
	}
	var labelMatches []*protocol.WindowView
	for i := range view.Windows {
		if view.Windows[i].Label != "" && view.Windows[i].Label == query {
			labelMatches = append(labelMatches, &view.Windows[i])
		}
	}
	if len(labelMatches) == 1 {
		return labelMatches[0], nil
	}
	if len(labelMatches) > 1 {
		return nil, fmt.Errorf("ambiguous window label %q", query)
	}
	if idx, err := strconv.Atoi(query); err == nil && idx >= 1 && idx <= len(view.Windows) {
		return &view.Windows[idx-1], nil
	}
	var fuzzy []*protocol.WindowView
	for i := range view.Windows {
		w := &view.Windows[i]
		if (w.Label != "" && strings.EqualFold(w.Label, query)) ||
			matchIDOrSuffix(w.WindowID, protocol.PrefixWindow, query) {
			fuzzy = append(fuzzy, w)
		}
	}
	if len(fuzzy) == 1 {
		return fuzzy[0], nil
	}
	if len(fuzzy) > 1 {
		return nil, fmt.Errorf("ambiguous window target %q (%d matches)", query, len(fuzzy))
	}
	return nil, fmt.Errorf("window %q not found", query)
}

type resolvedBlock struct {
	SessionID string
	WindowID  string
	Block     protocol.BlockView
}

// resolveBlock resolves a block target across the active/specified session (or all sessions
// when session isn't specified and a block ID/label is given).
func (s *runState) resolveBlock(ctx context.Context, c *client.Client, requested string) (*resolvedBlock, error) {
	target := strings.TrimSpace(requested)
	if target == "" {
		target = strings.TrimSpace(s.global.Block)
	}
	if target == "" {
		target = s.getenv("WEFT_BLOCK")
	}

	// If explicit session is set (or no target given), resolve within that session.
	if s.global.Session != "" || s.getenv("WEFT_SESSION") != "" || target == "" {
		sessID, err := s.resolveSessionID(ctx, c, "")
		if err != nil {
			return nil, err
		}
		return s.resolveBlockInSession(ctx, c, sessID, target)
	}

	// When a block target is specified without -s, search sessions for a unique owner.
	sessions, err := c.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	var matches []resolvedBlock
	for _, sess := range sessions {
		view, err := c.ViewSession(ctx, sess.SessionID)
		if err != nil || view == nil {
			continue
		}
		if m, ok := findBlockInSessionView(view, target); ok {
			matches = append(matches, m)
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("ambiguous block target %q across %d sessions; specify -s/--session", target, len(matches))
	}
	return nil, fmt.Errorf("block %q not found", target)
}

func (s *runState) resolveBlockInSession(ctx context.Context, c *client.Client, sessionID, target string) (*resolvedBlock, error) {
	view, err := c.ViewSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	if target != "" {
		if m, ok := findBlockInSessionView(view, target); ok {
			return &m, nil
		}
		return nil, fmt.Errorf("block %q not found in session %s", target, shortID(sessionID))
	}

	// Default to focused block of the resolved window.
	_, win, err := s.resolveWindow(ctx, c, sessionID, "")
	if err != nil {
		return nil, err
	}
	blocks := blocksInWindow(win)
	if win.FocusedBlockID != "" {
		for _, b := range blocks {
			if b.BlockID == win.FocusedBlockID {
				return &resolvedBlock{SessionID: sessionID, WindowID: win.WindowID, Block: b}, nil
			}
		}
	}
	if len(blocks) > 0 {
		return &resolvedBlock{SessionID: sessionID, WindowID: win.WindowID, Block: blocks[0]}, nil
	}
	return nil, fmt.Errorf("no blocks found in window %s", shortID(win.WindowID))
}

func blocksInWindow(w *protocol.WindowView) []protocol.BlockView {
	if w == nil {
		return nil
	}
	var out []protocol.BlockView
	for _, layer := range w.Layers {
		out = append(out, layer.Blocks...)
	}
	return out
}

func allBlocksInSession(view *protocol.SessionView) []resolvedBlock {
	if view == nil {
		return nil
	}
	var out []resolvedBlock
	for _, w := range view.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				out = append(out, resolvedBlock{
					SessionID: view.SessionID,
					WindowID:  w.WindowID,
					Block:     b,
				})
			}
		}
	}
	return out
}

func findBlockInSessionView(view *protocol.SessionView, query string) (resolvedBlock, bool) {
	all := allBlocksInSession(view)
	// 1. Exact ID match.
	for _, item := range all {
		if item.Block.BlockID == query {
			return item, true
		}
	}
	// 2. Exact label match.
	var labelMatches []resolvedBlock
	for _, item := range all {
		if item.Block.Label != "" && item.Block.Label == query {
			labelMatches = append(labelMatches, item)
		}
	}
	if len(labelMatches) == 1 {
		return labelMatches[0], true
	}
	// 3. 1-based index match.
	if idx, err := strconv.Atoi(query); err == nil && idx >= 1 && idx <= len(all) {
		return all[idx-1], true
	}
	// 4. Case-insensitive label or UUID prefix/suffix match.
	var fuzzy []resolvedBlock
	for _, item := range all {
		if (item.Block.Label != "" && strings.EqualFold(item.Block.Label, query)) ||
			matchIDOrSuffix(item.Block.BlockID, protocol.PrefixBlock, query) {
			fuzzy = append(fuzzy, item)
		}
	}
	if len(fuzzy) == 1 {
		return fuzzy[0], true
	}
	return resolvedBlock{}, false
}

// resolveClient resolves a client by full ID, UUID prefix/suffix, exact label (Info.Name),
// or 1-based index. When requested is empty, prefers a single connected GUI client or single client.
func (s *runState) resolveClient(ctx context.Context, c *client.Client, requested string) (*protocol.ClientRecord, error) {
	target := strings.TrimSpace(requested)
	if target == "" {
		target = strings.TrimSpace(s.global.Client)
	}

	clients, err := c.ListClients(ctx)
	if err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return nil, fmt.Errorf("no connected clients")
	}

	if target == "" {
		if len(clients) == 1 {
			cp := clients[0]
			return &cp, nil
		}
		// Prefer a single non-CLI (GUI) client if unambiguous.
		var nonCLI []protocol.ClientRecord
		for _, cl := range clients {
			if cl.Info.Kind != "cli" {
				nonCLI = append(nonCLI, cl)
			}
		}
		if len(nonCLI) == 1 {
			cp := nonCLI[0]
			return &cp, nil
		}
		return nil, fmt.Errorf("multiple clients connected (%d); specify one with -C/--client", len(clients))
	}

	for i := range clients {
		if clients[i].ClientID == target {
			cp := clients[i]
			return &cp, nil
		}
	}
	var labelMatches []protocol.ClientRecord
	for _, cl := range clients {
		if cl.Info.Name != "" && cl.Info.Name == target {
			labelMatches = append(labelMatches, cl)
		}
	}
	if len(labelMatches) == 1 {
		cp := labelMatches[0]
		return &cp, nil
	}
	if len(labelMatches) > 1 {
		return nil, fmt.Errorf("ambiguous client label %q", target)
	}
	if idx, err := strconv.Atoi(target); err == nil && idx >= 1 && idx <= len(clients) {
		cp := clients[idx-1]
		return &cp, nil
	}
	var fuzzy []protocol.ClientRecord
	for _, cl := range clients {
		if (cl.Info.Name != "" && strings.EqualFold(cl.Info.Name, target)) ||
			matchIDOrSuffix(cl.ClientID, protocol.PrefixClient, target) {
			fuzzy = append(fuzzy, cl)
		}
	}
	if len(fuzzy) == 1 {
		cp := fuzzy[0]
		return &cp, nil
	}
	if len(fuzzy) > 1 {
		return nil, fmt.Errorf("ambiguous client target %q (%d matches)", target, len(fuzzy))
	}
	return nil, fmt.Errorf("client %q not found", target)
}
