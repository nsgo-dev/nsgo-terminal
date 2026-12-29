package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

type ticketKind int

const (
	ticketKindMirror ticketKind = iota
	ticketKindDownload
	ticketKindUpload
	ticketKindTunnel
)

type streamTicket struct {
	id        string
	protocol  string
	kind      ticketKind
	blockID   string
	clientID  string
	fsPath    string
	fsRec     bool
	netConn   net.Conn
	expiresAt time.Time
}

type tunnelListener struct {
	id        string
	clientID  string
	network   string
	address   string
	ln        net.Listener
	createdAt time.Time
}

type pendingClientReply struct {
	ch chan clientReplyPayload
}

type clientReplyPayload struct {
	result json.RawMessage
	err    *protocol.RPCError
}

type focusEntry struct {
	windowID string
	blockID  string
}

type closedEntry struct {
	wasWindow   bool
	windowLabel string
	windowID    string
	blockLabel  string
	creator     string
	flavor      string
	hostID      string
	command     []string
	dir         string
	env         map[string]string
	cols        int
	rows        int
}

type sessionState struct {
	id             string
	label          string
	revision       uint64
	activeWindowID string
	windows        []*windowState
	createdAt      time.Time
	updatedAt      time.Time
	undoStack      []closedEntry
	focusHistory   []focusEntry
}

type windowState struct {
	id        string
	label     string
	layout    *layout.WindowLayout
	muted     bool
	unread    bool
	createdAt time.Time
}

type blockEntry struct {
	id          string
	sessionID   string
	windowID    string
	label       string
	creatorName string
	flavor      string
	hostID      string
	command     []string
	dir         string
	env         map[string]string
	createdAt   time.Time
	runtime     BlockRuntime
}

type clientConn struct {
	id               string
	deviceID         string
	sessionID        string
	attachedSessions map[string]bool
	attachAll        bool
	principal        *protocol.Principal
	info             protocol.ClientInfo
	transport        string
	remoteAddr       string
	connectedAt      time.Time
	lastSeenAtNano   atomic.Int64
	authed           bool
	sendCh           chan *protocol.Message
	matcher          *config.Matcher
	cancel           func()
}

func (c *clientConn) send(msg *protocol.Message) {
	if c == nil || c.sendCh == nil {
		return
	}
	select {
	case c.sendCh <- msg:
	default:
		// Drop for slow subscriber so server broadcast never blocks.
	}
}

func (c *clientConn) toRecord() protocol.ClientRecord {
	var principal *protocol.Principal
	if c.principal != nil {
		cp := *c.principal
		principal = &cp
	}
	lastSeen := c.connectedAt
	if ns := c.lastSeenAtNano.Load(); ns != 0 {
		lastSeen = time.Unix(0, ns).UTC()
	}
	return protocol.ClientRecord{
		ClientID:    c.id,
		SessionID:   c.sessionID,
		Principal:   principal,
		Info:        c.info,
		Transport:   c.transport,
		RemoteAddr:  c.remoteAddr,
		ConnectedAt: c.connectedAt,
		LastSeenAt:  lastSeen,
	}
}

type eventEnvelope struct {
	msg protocol.Message
	ev  protocol.Event
}

func (s *Server) registerClientLocked(cc *clientConn) {
	if _, exists := s.clients[cc.id]; exists {
		for i, cur := range s.clientList {
			if cur.id == cc.id {
				s.clientList[i] = cc
				break
			}
		}
	} else {
		s.clientList = append(s.clientList, cc)
	}
	s.clients[cc.id] = cc
}

func (s *Server) unregisterClientLocked(id string) {
	if _, exists := s.clients[id]; !exists {
		return
	}
	delete(s.clients, id)
	for i, cc := range s.clientList {
		if cc.id == id {
			last := len(s.clientList) - 1
			s.clientList[i] = s.clientList[last]
			s.clientList[last] = nil
			s.clientList = s.clientList[:last]
			break
		}
	}
}

// --- Event Publishing ---

func (s *Server) publishEvent(ev protocol.Event) {
	ev.Seq = s.eventSeq.Add(1)

	s.mu.RLock()
	nClients := len(s.clients)
	if nClients == 0 {
		s.mu.RUnlock()
		return
	}

	if ev.ClientID != "" {
		cc, ok := s.clients[ev.ClientID]
		if !ok {
			s.mu.RUnlock()
			return
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now().UTC()
		}
		env := &eventEnvelope{ev: ev}
		env.msg = protocol.Message{
			Type:  protocol.MessageTypeEvent,
			Event: &env.ev,
		}
		cc.send(&env.msg)
		s.mu.RUnlock()
		return
	}

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	env := &eventEnvelope{ev: ev}
	env.msg = protocol.Message{
		Type:  protocol.MessageTypeEvent,
		Event: &env.ev,
	}
	msg := &env.msg

	sessID := ev.SessionID
	if len(s.clientList) == nClients {
		for _, cc := range s.clientList {
			if cc.attachAll || sessID == "" || cc.sessionID == sessID || cc.attachedSessions[sessID] {
				cc.send(msg)
			}
		}
	} else {
		for _, cc := range s.clients {
			if cc.attachAll || sessID == "" || cc.sessionID == sessID || cc.attachedSessions[sessID] {
				cc.send(msg)
			}
		}
	}
	s.mu.RUnlock()
}

// --- Ticket Management ---

func (s *Server) registerTicket(t *streamTicket) string {
	t.id = protocol.NewTicket()
	t.expiresAt = time.Now().Add(60 * time.Second)
	s.mu.Lock()
	s.tickets[t.id] = t
	s.mu.Unlock()
	return t.id
}

func (s *Server) consumeTicket(id, proto string) (*streamTicket, error) {
	s.mu.Lock()
	t, ok := s.tickets[id]
	if ok {
		delete(s.tickets, id)
	}
	s.mu.Unlock()

	if !ok {
		return nil, errors.New("unknown or already used stream ticket")
	}
	if time.Now().After(t.expiresAt) {
		if t.netConn != nil {
			_ = t.netConn.Close()
		}
		return nil, errors.New("stream ticket expired")
	}
	if proto != "" && t.protocol != "" && proto != t.protocol {
		if t.netConn != nil {
			_ = t.netConn.Close()
		}
		return nil, fmt.Errorf("ticket protocol mismatch: expected %q, got %q", t.protocol, proto)
	}
	return t, nil
}

func (s *Server) gcExpiredTickets() {
	now := time.Now()
	var expired []*streamTicket
	s.mu.Lock()
	for id, t := range s.tickets {
		if now.After(t.expiresAt) {
			expired = append(expired, t)
			delete(s.tickets, id)
		}
	}
	s.mu.Unlock()
	for _, t := range expired {
		if t.netConn != nil {
			_ = t.netConn.Close()
		}
	}
}

// --- View Builders (caller must hold s.mu lock) ---

func (b *blockEntry) toView() protocol.BlockView {
	v := protocol.BlockView{
		BlockID:     b.id,
		Label:       b.label,
		CreatorName: b.creatorName,
		Flavor:      b.flavor,
		HostID:      b.hostID,
		CreatedAt:   b.createdAt,
	}
	if b.runtime != nil {
		b.runtime.FillView(&v)
	}
	return v
}

func (s *Server) windowViewLocked(w *windowState) protocol.WindowView {
	layers := w.layout.ToLayerViews(func(blockID string) (protocol.BlockView, bool) {
		b, ok := s.blocks[blockID]
		if !ok {
			return protocol.BlockView{}, false
		}
		return b.toView(), true
	})
	return protocol.WindowView{
		WindowID:       w.id,
		Label:          w.label,
		FocusedBlockID: w.layout.FocusedBlockID,
		ZoomedBlockID:  w.layout.ZoomedBlockID,
		Muted:          w.muted,
		Unread:         w.unread,
		Layers:         layers,
	}
}

func (s *Server) sessionViewLocked(sess *sessionState) protocol.SessionView {
	wins := make([]protocol.WindowView, 0, len(sess.windows))
	for _, w := range sess.windows {
		wins = append(wins, s.windowViewLocked(w))
	}
	return protocol.SessionView{
		Revision:       sess.revision,
		SessionID:      sess.id,
		Label:          sess.label,
		ActiveWindowID: sess.activeWindowID,
		Windows:        wins,
	}
}

func (s *Server) sessionSummariesLocked() []protocol.SessionSummary {
	out := make([]protocol.SessionSummary, 0, len(s.sessionOrder))
	for _, id := range s.sessionOrder {
		sess, ok := s.sessions[id]
		if !ok {
			continue
		}
		blockCount := 0
		for _, w := range sess.windows {
			if w.layout == nil {
				continue
			}
			if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
				blockCount += w.layout.Tiled.Tree.BlockCount()
			}
			for _, l := range w.layout.Floating {
				if l.Tree != nil {
					blockCount += l.Tree.BlockCount()
				}
			}
		}
		clientCount := 0
		for _, cc := range s.clients {
			if cc.sessionID == sess.id || cc.attachedSessions[sess.id] {
				clientCount++
			}
		}
		out = append(out, protocol.SessionSummary{
			SessionID:      sess.id,
			Label:          sess.label,
			Revision:       sess.revision,
			ActiveWindowID: sess.activeWindowID,
			WindowCount:    len(sess.windows),
			BlockCount:     blockCount,
			ClientCount:    clientCount,
			CreatedAt:      sess.createdAt,
			UpdatedAt:      sess.updatedAt,
		})
	}
	return out
}

func (s *Server) touchSessionLocked(sess *sessionState) {
	sess.revision++
	sess.updatedAt = time.Now().UTC()
}

func (s *Server) findWindowLocked(sess *sessionState, winID string) (*windowState, int) {
	if sess == nil {
		return nil, -1
	}
	if winID == "" {
		winID = sess.activeWindowID
	}
	for i, w := range sess.windows {
		if w.id == winID {
			return w, i
		}
	}
	if winID == "" && len(sess.windows) > 0 {
		return sess.windows[0], 0
	}
	return nil, -1
}

func (s *Server) pushFocusLocked(sess *sessionState, winID, blockID string) {
	if sess == nil || blockID == "" {
		return
	}
	if n := len(sess.focusHistory); n > 0 {
		last := sess.focusHistory[n-1]
		if last.windowID == winID && last.blockID == blockID {
			return
		}
	}
	sess.focusHistory = append(sess.focusHistory, focusEntry{
		windowID: winID,
		blockID:  blockID,
	})
	if len(sess.focusHistory) > 128 {
		sess.focusHistory = sess.focusHistory[len(sess.focusHistory)-128:]
	}
}

func (s *Server) pushUndoLocked(sess *sessionState, entry closedEntry) {
	if sess == nil {
		return
	}
	sess.undoStack = append(sess.undoStack, entry)
	if len(sess.undoStack) > 64 {
		sess.undoStack = sess.undoStack[len(sess.undoStack)-64:]
	}
}

// --- Block Creation ---

type blockSpawnSpec struct {
	SessionID string
	WindowID  string
	Label     string
	Creator   string
	Flavor    string
	HostID    string
	Command   []string
	Dir       string
	Env       map[string]string
	Cols      int
	Rows      int
	Args      map[string]any
}

func (s *Server) spawnBlock(spec blockSpawnSpec) (*blockEntry, error) {
	blockID := protocol.NewBlockID()
	creator := strings.TrimSpace(spec.Creator)
	if creator == "" {
		switch strings.ToLower(strings.TrimSpace(spec.Flavor)) {
		case "fs":
			creator = CreatorFSFull
		case "tunnel":
			creator = CreatorTunnel
		case "onboarding":
			creator = CreatorOnboard2
		case "browser":
			creator = CreatorBrowser
		case "markdown":
			creator = CreatorMarkdown
		case "diff":
			creator = CreatorDiff
		case "file":
			creator = CreatorFile
		default:
			creator = CreatorTerminal
			if strings.HasPrefix(spec.Flavor, protocol.HostFlavorPrefix) {
				creator = spec.Flavor
			}
		}
	}

	var rt BlockRuntime
	var err error
	switch creator {
	case CreatorTerminal, CreatorTerminalShell, "terminal":
		creator = CreatorTerminal
		rt, err = NewTerminalBlock(TerminalBlockOptions{
			BlockID:    blockID,
			SessionID:  spec.SessionID,
			WindowID:   spec.WindowID,
			SocketPath: s.SocketPath(),
			Command:    spec.Command,
			Dir:        spec.Dir,
			Env:        spec.Env,
			Cols:       spec.Cols,
			Rows:       spec.Rows,
			OnEvent:    s.publishEvent,
		})
	case CreatorFS, CreatorFSFull, "fs":
		creator = CreatorFSFull
		rt = NewFSBlock(spec.Dir)
	case CreatorTunnel, "tunnel":
		creator = CreatorTunnel
		rt = NewTunnelBlock()
	case CreatorOnboarding, CreatorOnboard2, "onboarding":
		creator = CreatorOnboard2
		step := stringArg(spec.Args, "step")
		rt = NewOnboardingBlock(step)
	case CreatorBrowser, "browser":
		creator = CreatorBrowser
		rt = NewBrowserBlock(stringArg(spec.Args, "url"))
	case CreatorMarkdown, "markdown":
		creator = CreatorMarkdown
		rt = NewMarkdownBlock(stringArg(spec.Args, "path", "file_path"))
	case CreatorDiff, "diff":
		creator = CreatorDiff
		rt = NewDiffBlock(spec.Dir, stringArg(spec.Args, "source"), stringArg(spec.Args, "patch"))
	case CreatorFile, "file":
		creator = CreatorFile
		rt = NewFileBlock(stringArg(spec.Args, "path", "file_path"))
	default:
		if !strings.HasPrefix(creator, protocol.HostFlavorPrefix) {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("unknown block creator %q", creator), nil)
		}
		rt = hostBlock{flavor: creator, dir: spec.Dir}
	}
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}

	return &blockEntry{
		id:          blockID,
		sessionID:   spec.SessionID,
		windowID:    spec.WindowID,
		label:       spec.Label,
		creatorName: rt.CreatorName(),
		flavor:      rt.Flavor(),
		hostID:      spec.HostID,
		command:     append([]string(nil), spec.Command...),
		dir:         spec.Dir,
		env:         cloneStringMap(spec.Env),
		createdAt:   time.Now().UTC(),
		runtime:     rt,
	}, nil
}

// --- Session Creation / Destruction ---

func clientIDOf(cc *clientConn) string {
	if cc == nil {
		return ""
	}
	return cc.id
}

func (s *Server) createSession(spec blockSpawnSpec, sessionLabel, originClientID string) (*protocol.SessionView, error) {
	sessID := protocol.NewSessionID()
	winID := protocol.NewWindowID()
	spec.SessionID = sessID
	spec.WindowID = winID

	blk, err := s.spawnBlock(spec)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	win := &windowState{
		id:        winID,
		layout:    layout.NewWindowLayout(protocol.NewLayerID(), blk.id),
		createdAt: now,
	}
	sess := &sessionState{
		id:             sessID,
		label:          sessionLabel,
		revision:       1,
		activeWindowID: winID,
		windows:        []*windowState{win},
		createdAt:      now,
		updatedAt:      now,
	}

	s.mu.Lock()
	s.sessions[sessID] = sess
	s.sessionOrder = append(s.sessionOrder, sessID)
	s.blocks[blk.id] = blk
	view := s.sessionViewLocked(sess)
	s.mu.Unlock()

	s.publishEvent(protocol.Event{
		Type:           "session.created",
		SessionID:      sessID,
		WindowID:       winID,
		BlockID:        blk.id,
		OriginClientID: originClientID,
	})
	return &view, nil
}

func (s *Server) destroySession(sessID, originClientID string) error {
	s.mu.Lock()
	sess, ok := s.sessions[sessID]
	if !ok {
		s.mu.Unlock()
		return protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("session %q not found", sessID), nil)
	}
	delete(s.sessions, sessID)
	s.sessionOrder = slices.DeleteFunc(s.sessionOrder, func(id string) bool { return id == sessID })

	var toClose []*blockEntry
	for bid, b := range s.blocks {
		if b.sessionID == sessID {
			toClose = append(toClose, b)
			delete(s.blocks, bid)
		}
	}
	for _, cc := range s.clients {
		delete(cc.attachedSessions, sessID)
		if cc.sessionID == sessID {
			cc.sessionID = ""
		}
	}
	empty := len(s.sessions) == 0
	exitEmpty := s.opts.ExitEmpty
	_ = sess
	s.mu.Unlock()

	for _, b := range toClose {
		if b.runtime != nil {
			_ = b.runtime.Close()
		}
	}

	s.publishEvent(protocol.Event{
		Type:           "session.destroyed",
		SessionID:      sessID,
		OriginClientID: originClientID,
	})

	if empty && exitEmpty {
		go func() { _ = s.Shutdown(s.ctx) }()
	}
	return nil
}

// --- Hosts Persistence ---

func (s *Server) hostsFilePath() string {
	dir := s.stateDir
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "hosts.json")
}

func (s *Server) loadHosts() {
	path := s.hostsFilePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var list []protocol.HostConfig
	if err := segjson.Unmarshal(raw, &list); err != nil {
		return
	}
	s.mu.Lock()
	for _, h := range list {
		if h.HostID != "" {
			s.hosts[h.HostID] = h
		}
	}
	s.mu.Unlock()
}

func (s *Server) saveHostsLocked() error {
	path := s.hostsFilePath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	list := make([]protocol.HostConfig, 0, len(s.hosts))
	for _, h := range s.hosts {
		list = append(list, h)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	raw, err := segjson.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- Keymap Snapshot ---

func (s *Server) keymapResponse(cc *clientConn) protocol.KeymapResponse {
	snap := s.cfgMgr.Snapshot()
	resp := protocol.KeymapResponse{}
	if cc != nil && cc.matcher != nil {
		resp.ActiveMode = cc.matcher.ActiveMode()
	}
	if snap == nil {
		return resp
	}

	modeMap := make(map[string]*protocol.ModeSpec)
	for name := range snap.Modes {
		modeMap[name] = &protocol.ModeSpec{Name: name}
	}

	for _, b := range snap.Bindings {
		spec := protocol.KeyBindingSpec{
			Key:    b.Display,
			Mode:   b.Mode,
			Action: b.Action,
			Args:   b.Args,
		}
		if spec.Key == "" {
			spec.Key = b.Key
		}
		resp.Bindings = append(resp.Bindings, spec)
		if b.Mode != "" {
			ms, ok := modeMap[b.Mode]
			if !ok {
				ms = &protocol.ModeSpec{Name: b.Mode}
				modeMap[b.Mode] = ms
			}
			ms.Bindings = append(ms.Bindings, spec)
		}
	}

	names := make([]string, 0, len(modeMap))
	for name := range modeMap {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		resp.Modes = append(resp.Modes, *modeMap[name])
	}
	return resp
}

// --- Target Resolution ---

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
	return len(qTrimmed) >= 4 && (strings.HasPrefix(trimmed, qTrimmed) || strings.HasSuffix(trimmed, qTrimmed))
}

func (s *Server) resolveSessionLocked(query string, cc *clientConn) (*sessionState, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		if cc != nil && cc.sessionID != "" {
			if sess, ok := s.sessions[cc.sessionID]; ok {
				return sess, nil
			}
		}
		if len(s.sessionOrder) == 1 {
			return s.sessions[s.sessionOrder[0]], nil
		}
		if len(s.sessionOrder) == 0 {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "no sessions exist", nil)
		}
		return nil, protocol.NewRPCError(protocol.ErrCodeAmbiguous, "multiple sessions exist; specify session_id", nil)
	}

	if sess, ok := s.sessions[q]; ok {
		return sess, nil
	}
	if idx, err := strconv.Atoi(q); err == nil && idx >= 1 && idx <= len(s.sessionOrder) {
		return s.sessions[s.sessionOrder[idx-1]], nil
	}
	var matches []*sessionState
	for _, id := range s.sessionOrder {
		sess := s.sessions[id]
		if sess == nil {
			continue
		}
		if sess.label == q || strings.EqualFold(sess.label, q) || matchIDOrSuffix(sess.id, protocol.PrefixSession, q) {
			matches = append(matches, sess)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return nil, protocol.NewRPCError(protocol.ErrCodeAmbiguous, fmt.Sprintf("ambiguous session %q", q), nil)
	}
	return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("session %q not found", q), nil)
}

func (s *Server) resolveBlockLocked(sessID, blockID string, cc *clientConn) (*sessionState, *windowState, *blockEntry, error) {
	if blockID != "" {
		if b, ok := s.blocks[blockID]; ok {
			sess := s.sessions[b.sessionID]
			w, _ := s.findWindowLocked(sess, b.windowID)
			return sess, w, b, nil
		}
		// Try fuzzy lookup across session or all sessions.
		var matches []*blockEntry
		for _, b := range s.blocks {
			if sessID != "" && b.sessionID != sessID {
				continue
			}
			if b.label == blockID || strings.EqualFold(b.label, blockID) || matchIDOrSuffix(b.id, protocol.PrefixBlock, blockID) {
				matches = append(matches, b)
			}
		}
		if len(matches) == 1 {
			b := matches[0]
			sess := s.sessions[b.sessionID]
			w, _ := s.findWindowLocked(sess, b.windowID)
			return sess, w, b, nil
		}
		if len(matches) > 1 {
			return nil, nil, nil, protocol.NewRPCError(protocol.ErrCodeAmbiguous, fmt.Sprintf("ambiguous block %q", blockID), nil)
		}
		return nil, nil, nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("block %q not found", blockID), nil)
	}

	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, nil, nil, err
	}
	w, _ := s.findWindowLocked(sess, "")
	if w == nil {
		return nil, nil, nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session has no active window", nil)
	}
	if w.layout.FocusedBlockID != "" {
		if b, ok := s.blocks[w.layout.FocusedBlockID]; ok {
			return sess, w, b, nil
		}
	}
	var firstBlock *blockEntry
	findFirst := func(bid string) bool {
		if b, ok := s.blocks[bid]; ok {
			firstBlock = b
			return false
		}
		return true
	}
	if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
		w.layout.Tiled.Tree.ForEachBlock(findFirst)
		if firstBlock != nil {
			return sess, w, firstBlock, nil
		}
	}
	for _, l := range w.layout.Floating {
		if l.Tree != nil {
			l.Tree.ForEachBlock(findFirst)
			if firstBlock != nil {
				return sess, w, firstBlock, nil
			}
		}
	}
	return nil, nil, nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window has no blocks", nil)
}

// --- Parameter Helpers ---

func decodeParamsMap(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return nil, nil
	}
	// Pre-size small map so segmentio/encoding/json does not allocate its default 64-entry map (~4.5 KiB).
	m := make(map[string]any, 4)
	if err := segjson.Unmarshal(trimmed, &m); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid params object: %v", err), nil)
	}
	return m, nil
}

func stringArg(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func intArg(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case int64:
				return int(n)
			case json.Number:
				if i, err := n.Int64(); err == nil {
					return int(i)
				}
			}
		}
	}
	return 0
}

func floatArg(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return n, true
			case int:
				return float64(n), true
			case int64:
				return float64(n), true
			}
		}
	}
	return 0, false
}

func boolArg(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if b, ok := v.(bool); ok {
				return b
			}
		}
	}
	return false
}

func boolPtrArg(m map[string]any, keys ...string) *bool {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if b, ok := v.(bool); ok {
				cp := b
				return &cp
			}
		}
	}
	return nil
}

func stringSliceArg(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch s := v.(type) {
		case []string:
			return append([]string(nil), s...)
		case []any:
			out := make([]string, 0, len(s))
			for _, item := range s {
				if str, ok := item.(string); ok {
					out = append(out, str)
				}
			}
			return out
		}
	}
	return nil
}

func stringMapArg(m map[string]any, keys ...string) map[string]string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch mm := v.(type) {
		case map[string]string:
			return cloneStringMap(mm)
		case map[string]any:
			out := make(map[string]string, len(mm))
			for ek, ev := range mm {
				if str, ok := ev.(string); ok {
					out[ek] = str
				}
			}
			return out
		}
	}
	return nil
}

func mapArg(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if mm, ok := v.(map[string]any); ok {
				return mm
			}
		}
	}
	return nil
}

func boundsArg(m map[string]any, key string) ([4]float64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return [4]float64{}, false
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != 4 {
		return [4]float64{}, false
	}
	var out [4]float64
	for i := 0; i < 4; i++ {
		f, ok := arr[i].(float64)
		if !ok {
			return [4]float64{}, false
		}
		out[i] = f
	}
	return out, true
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]string, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}
