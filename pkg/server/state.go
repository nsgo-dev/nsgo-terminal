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

// --- Event Publishing ---

func (s *Server) publishEvent(ev protocol.Event) {
	ev.Seq = s.eventSeq.Add(1)

	s.mu.RLock()
	if len(s.clients) == 0 {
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

	if ev.ClientID != "" {
		if cc, ok := s.clients[ev.ClientID]; ok {
			cc.send(msg)
		}
		s.mu.RUnlock()
		return
	}
	sessID := ev.SessionID
	for _, cc := range s.clients {
		if cc.attachAll || sessID == "" || cc.sessionID == sessID || cc.attachedSessions[sessID] {
			cc.send(msg)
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
	if err := json.Unmarshal(raw, &list); err != nil {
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
	raw, err := json.MarshalIndent(list, "", "  ")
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
	if m, ok := decodeParamsMapFast(trimmed); ok {
		return m, nil
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid params object: %v", err), nil)
	}
	return m, nil
}

func skipParamWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func scanSimpleParamString(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, 0, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 || c >= 0x80 {
			return nil, 0, false
		}
		i++
	}
	return nil, 0, false
}

// decodeParamsMapFast decodes flat JSON objects with simple ASCII string/int/bool/null
// values without encoding/json reflection. Numeric values are stored as float64 to match
// encoding/json.Unmarshal into map[string]any identically.
func decodeParamsMapFast(b []byte) (map[string]any, bool) {
	if len(b) < 2 || b[0] != '{' {
		return nil, false
	}
	i := skipParamWS(b, 1)
	if i < len(b) && b[i] == '}' {
		if skipParamWS(b, i+1) == len(b) {
			return make(map[string]any), true
		}
		return nil, false
	}

	type kvEntry struct {
		key    []byte
		strVal []byte
		numVal float64
		boolV  bool
		kind   uint8 // 0=string, 1=float64, 2=bool, 3=null
	}
	var entries [8]kvEntry
	nEnt := 0
	strTotal := 0

	for {
		if nEnt >= len(entries) {
			return nil, false
		}
		k, next, ok := scanSimpleParamString(b, i)
		if !ok {
			return nil, false
		}
		i = skipParamWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return nil, false
		}
		i = skipParamWS(b, i+1)
		if i >= len(b) {
			return nil, false
		}
		ent := kvEntry{key: k}
		strTotal += len(k)
		switch b[i] {
		case '"':
			v, end, ok := scanSimpleParamString(b, i)
			if !ok {
				return nil, false
			}
			ent.strVal = v
			ent.kind = 0
			strTotal += len(v)
			i = end
		case 't':
			if i+4 > len(b) || b[i+1] != 'r' || b[i+2] != 'u' || b[i+3] != 'e' {
				return nil, false
			}
			ent.kind = 2
			ent.boolV = true
			i += 4
		case 'f':
			if i+5 > len(b) || b[i+1] != 'a' || b[i+2] != 'l' || b[i+3] != 's' || b[i+4] != 'e' {
				return nil, false
			}
			ent.kind = 2
			ent.boolV = false
			i += 5
		case 'n':
			if i+4 > len(b) || b[i+1] != 'u' || b[i+2] != 'l' || b[i+3] != 'l' {
				return nil, false
			}
			ent.kind = 3
			i += 4
		default:
			neg := false
			if b[i] == '-' {
				neg = true
				i++
				if i >= len(b) {
					return nil, false
				}
			}
			if b[i] < '0' || b[i] > '9' {
				return nil, false
			}
			if b[i] == '0' && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '9' {
				return nil, false
			}
			var val int64
			digits := 0
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				if digits >= 15 {
					return nil, false
				}
				val = val*10 + int64(b[i]-'0')
				i++
				digits++
			}
			if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
				return nil, false
			}
			if neg {
				val = -val
			}
			ent.kind = 1
			ent.numVal = float64(val)
		}
		entries[nEnt] = ent
		nEnt++

		i = skipParamWS(b, i)
		if i >= len(b) {
			return nil, false
		}
		if b[i] == ',' {
			i = skipParamWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			if skipParamWS(b, i+1) != len(b) {
				return nil, false
			}
			break
		}
		return nil, false
	}

	var packed string
	if strTotal > 0 {
		var stack [256]byte
		var dst []byte
		if strTotal <= len(stack) {
			dst = stack[:0]
		} else {
			dst = make([]byte, 0, strTotal)
		}
		for idx := 0; idx < nEnt; idx++ {
			dst = append(dst, entries[idx].key...)
			if entries[idx].kind == 0 {
				dst = append(dst, entries[idx].strVal...)
			}
		}
		packed = string(dst)
	}

	out := make(map[string]any, nEnt)
	off := 0
	for idx := 0; idx < nEnt; idx++ {
		e := entries[idx]
		k := packed[off : off+len(e.key)]
		off += len(e.key)
		switch e.kind {
		case 0:
			v := packed[off : off+len(e.strVal)]
			off += len(e.strVal)
			out[k] = v
		case 1:
			out[k] = e.numVal
		case 2:
			out[k] = e.boolV
		case 3:
			out[k] = nil
		}
	}
	return out, true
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
