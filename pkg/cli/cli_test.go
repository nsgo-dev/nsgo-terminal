package cli

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// fakeWeftServer is an in-memory Weft JSON-RPC and binary stream server listening on
// a temporary Unix socket (or serving over net.Pipe) for deterministic CLI testing.
type fakeWeftServer struct {
	t          *testing.T
	socketPath string
	ln         net.Listener

	mu           sync.Mutex
	sessions     map[string]*protocol.SessionView
	sessionOrder []string
	clients      []protocol.ClientRecord
	calls        []recordedCall
	writes       map[string][]byte
	sentKeys     map[string][]string
	captureText  map[string]string
	stopped      bool
	reloaded     bool

	// Pairing state
	pairingSession *protocol.PairingSession
	pairingPending *protocol.PendingPairRequest
	pairedDevices  []protocol.PairedDevice

	// Binary stream tickets (for cp, forward, block stream)
	tickets map[string]func(conn net.Conn, hs client.DataHandshake)

	// Connected control peers for broadcasting events
	peers []*fakePeer
}

type recordedCall struct {
	Method    string
	SessionID string
	Params    map[string]any
}

type fakePeer struct {
	conn net.Conn
	mu   sync.Mutex
}

func (p *fakePeer) send(msg *protocol.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return protocol.WriteMessage(p.conn, msg)
}

func newFakeWeftServer(t *testing.T) *fakeWeftServer {
	t.Helper()

	// Use short temp dir path so Unix socket path never exceeds sun_path limit on macOS.
	sockDir, err := os.MkdirTemp("", "weft-cli-test-")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "s.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}

	srv := &fakeWeftServer{
		t:          t,
		socketPath: sockPath,
		ln:         ln,
		sessions:   make(map[string]*protocol.SessionView),
		writes:     make(map[string][]byte),
		sentKeys:   make(map[string][]string),
		captureText: map[string]string{
			"block:11111111-aaaa-bbbb-cccc-000000000001": "hello from pane 1\nline 2   \n\n",
			"block:22222222-aaaa-bbbb-cccc-000000000002": "pane 2 output\n",
		},
		tickets: make(map[string]func(conn net.Conn, hs client.DataHandshake)),
		clients: []protocol.ClientRecord{
			{
				ClientID:  "client:aaaa1111-0000-0000-0000-000000000001",
				SessionID: "session:aaaa1111-0000-0000-0000-000000000001",
				Info: protocol.ClientInfo{
					Name:     "desktop-gui",
					Kind:     "gui",
					Platform: "darwin/arm64",
				},
				Transport:   "unix",
				ConnectedAt: time.Now().Add(-5 * time.Minute),
			},
		},
	}

	// Seed default session with one window and two blocks.
	sess1 := &protocol.SessionView{
		Revision:       3,
		SessionID:      "session:aaaa1111-0000-0000-0000-000000000001",
		Label:          "dev",
		ActiveWindowID: "window:11111111-0000-0000-0000-000000000001",
		Windows: []protocol.WindowView{
			{
				WindowID:       "window:11111111-0000-0000-0000-000000000001",
				Label:          "main",
				FocusedBlockID: "block:11111111-aaaa-bbbb-cccc-000000000001",
				Layers: []protocol.LayerView{
					{
						LayerID: "layer:1",
						Kind:    protocol.LayerKindTiled,
						Blocks: []protocol.BlockView{
							{
								BlockID:   "block:11111111-aaaa-bbbb-cccc-000000000001",
								Label:     "editor",
								Flavor:    "terminal",
								Title:     "nvim",
								Pwd:       "/workspace/project",
								Cols:      120,
								Rows:      40,
								CreatedAt: time.Now().Add(-10 * time.Minute),
							},
							{
								BlockID:   "block:22222222-aaaa-bbbb-cccc-000000000002",
								Label:     "logs",
								Flavor:    "terminal",
								Title:     "tail",
								Pwd:       "/workspace/project",
								Cols:      80,
								Rows:      40,
								CreatedAt: time.Now().Add(-9 * time.Minute),
							},
						},
					},
				},
			},
		},
	}
	srv.sessions[sess1.SessionID] = sess1
	srv.sessionOrder = append(srv.sessionOrder, sess1.SessionID)

	go srv.acceptLoop()
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func (s *fakeWeftServer) Close() error {
	return s.ln.Close()
}

func (s *fakeWeftServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *fakeWeftServer) broadcastEvent(ev protocol.Event) {
	s.mu.Lock()
	peers := append([]*fakePeer(nil), s.peers...)
	s.mu.Unlock()
	msg := protocol.NewEventMessage(&ev)
	for _, p := range peers {
		_ = p.send(msg)
	}
}

type bufferedNetConn struct {
	net.Conn
	r io.Reader
}

func (b *bufferedNetConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func (s *fakeWeftServer) handleConn(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)

	// Peek first line to detect DataHandshake vs JSON-RPC message.
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}

	var probe struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(bytes.TrimSpace(line), &probe) == nil && probe.Type == client.DataHandshakeType {
		var hs client.DataHandshake
		if err := json.Unmarshal(bytes.TrimSpace(line), &hs); err != nil {
			return
		}
		s.mu.Lock()
		handler := s.tickets[hs.Ticket]
		s.mu.Unlock()
		if handler != nil {
			handler(&bufferedNetConn{Conn: conn, r: br}, hs)
		}
		return
	}

	peer := &fakePeer{conn: conn}
	s.mu.Lock()
	s.peers = append(s.peers, peer)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		for i, p := range s.peers {
			if p == peer {
				s.peers = append(s.peers[:i], s.peers[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()

	// Process first already-read JSON-RPC message.
	var first protocol.Message
	if err := json.Unmarshal(bytes.TrimSpace(line), &first); err != nil {
		return
	}
	s.dispatchMsg(peer, &first)

	for {
		msg, err := protocol.ReadMessage(br)
		if err != nil {
			return
		}
		s.dispatchMsg(peer, msg)
	}
}

func (s *fakeWeftServer) dispatchMsg(peer *fakePeer, msg *protocol.Message) {
	if msg.Type != protocol.MessageTypeRequest {
		return
	}
	var params map[string]any
	if len(msg.Params) > 0 {
		_ = json.Unmarshal(msg.Params, &params)
	}

	s.mu.Lock()
	s.calls = append(s.calls, recordedCall{
		Method:    msg.Method,
		SessionID: msg.SessionID,
		Params:    params,
	})
	s.mu.Unlock()

	replyOK := func(res any) {
		resp, _ := protocol.NewResponse(msg.ID, res)
		_ = peer.send(resp)
	}
	replyErr := func(code, text string) {
		resp := protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(code, text, nil))
		_ = peer.send(resp)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	switch msg.Method {
	case client.MethodWhoAmI:
		replyOK(protocol.WhoAmI{
			ClientID:  "client:cli-9999",
			SessionID: "session:aaaa1111-0000-0000-0000-000000000001",
			Principal: &protocol.Principal{ID: "user:alice", Name: "alice"},
			Info: protocol.ClientInfo{
				Name:     "weft-cli",
				Metadata: map[string]string{"instance_id": "inst-42", "host_id": "devbox"},
			},
		})

	case client.MethodServerStatus:
		blockCount := 0
		for _, sv := range s.sessions {
			for _, w := range sv.Windows {
				for _, l := range w.Layers {
					blockCount += len(l.Blocks)
				}
			}
		}
		replyOK(protocol.ServerStatus{
			Running:       !s.stopped,
			PID:           4242,
			SocketPath:    s.socketPath,
			UptimeSeconds: 123,
			SessionCount:  len(s.sessions),
			ClientCount:   len(s.clients),
			BlockCount:    blockCount,
			Version: protocol.ServerVersion{
				Version:  "0.9.0-test",
				Protocol: "weft.v1",
			},
		})

	case client.MethodServerStop:
		s.stopped = true
		replyOK(map[string]any{"ok": true})

	case client.MethodConfigReload:
		s.reloaded = true
		replyOK(map[string]any{"ok": true})

	case client.MethodPairingOpen:
		now := time.Now().UTC()
		ttl := 5 * time.Minute
		if raw, ok := params["ttl"].(string); ok && raw != "" {
			if d, err := time.ParseDuration(raw); err == nil && d > 0 {
				ttl = d
			}
		}
		uri := protocol.FormatPairingURI("ws://192.168.1.42:7502", "chal-test-1", "sec-test-1", "482-913", "devbox")
		s.pairingSession = &protocol.PairingSession{
			ChallengeID: "chal-test-1",
			Code:        "482-913",
			Endpoint:    "ws://192.168.1.42:7502",
			HostName:    "devbox",
			PairingURI:  uri,
			OpenedAt:    now,
			ExpiresAt:   now.Add(ttl),
		}
		replyOK(s.pairingSession)

	case client.MethodPairingStatus:
		devs := append([]protocol.PairedDevice{}, s.pairedDevices...)
		replyOK(protocol.PairingStatus{
			Open:        s.pairingSession != nil,
			WSAddr:      ":7502",
			LANEndpoint: "ws://192.168.1.42:7502",
			Session:     s.pairingSession,
			Pending:     s.pairingPending,
			Devices:     devs,
		})

	case client.MethodPairingConfirm:
		if s.pairingPending == nil {
			replyErr(protocol.ErrCodeNotFound, "no pending pairing request")
			return
		}
		reqID, _ := params["request_id"].(string)
		if reqID != "" && reqID != s.pairingPending.RequestID {
			replyErr(protocol.ErrCodeNotFound, "pairing request not found")
			return
		}
		now := time.Now().UTC()
		dev := protocol.PairedDevice{
			DeviceID: protocol.NewDeviceID(),
			Name:     s.pairingPending.DeviceName,
			Platform: s.pairingPending.Platform,
			Token:    "weft_test_token",
			PairedAt: now,
			LastSeen: now,
		}
		s.pairedDevices = append(s.pairedDevices, dev.Redacted())
		s.pairingPending = nil
		s.pairingSession = nil
		replyOK(dev)

	case client.MethodPairingReject:
		if s.pairingPending == nil {
			replyErr(protocol.ErrCodeNotFound, "no pending pairing request")
			return
		}
		reqID := s.pairingPending.RequestID
		s.pairingPending = nil
		replyOK(map[string]any{"rejected": reqID})

	case client.MethodPairingClose:
		s.pairingSession = nil
		s.pairingPending = nil
		replyOK(map[string]any{"closed": true})

	case client.MethodPairingList:
		devs := append([]protocol.PairedDevice{}, s.pairedDevices...)
		replyOK(devs)

	case client.MethodPairingRemove:
		devID, _ := params["device_id"].(string)
		idx := -1
		for i, d := range s.pairedDevices {
			if d.DeviceID == devID {
				idx = i
				break
			}
		}
		if idx < 0 {
			replyErr(protocol.ErrCodeNotFound, "device not found")
			return
		}
		s.pairedDevices = append(s.pairedDevices[:idx], s.pairedDevices[idx+1:]...)
		replyOK(map[string]any{"removed": devID})

	case client.MethodSessionList:
		out := make([]protocol.SessionSummary, 0, len(s.sessionOrder))
		for _, id := range s.sessionOrder {
			sv := s.sessions[id]
			if sv == nil {
				continue
			}
			blks := 0
			for _, w := range sv.Windows {
				for _, l := range w.Layers {
					blks += len(l.Blocks)
				}
			}
			out = append(out, protocol.SessionSummary{
				SessionID:      sv.SessionID,
				Label:          sv.Label,
				Revision:       sv.Revision,
				ActiveWindowID: sv.ActiveWindowID,
				WindowCount:    len(sv.Windows),
				BlockCount:     blks,
				ClientCount:    1,
				CreatedAt:      time.Now().Add(-5 * time.Minute),
			})
		}
		replyOK(map[string]any{"sessions": out})

	case client.MethodSessionCreate:
		label, _ := params["label"].(string)
		newID := fmt.Sprintf("session:new-%04d", len(s.sessionOrder)+1)
		winID := fmt.Sprintf("window:new-%04d", len(s.sessionOrder)+1)
		blkID := fmt.Sprintf("block:new-%04d", len(s.sessionOrder)+1)
		sv := &protocol.SessionView{
			Revision:       1,
			SessionID:      newID,
			Label:          label,
			ActiveWindowID: winID,
			Windows: []protocol.WindowView{
				{
					WindowID:       winID,
					Label:          "main",
					FocusedBlockID: blkID,
					Layers: []protocol.LayerView{
						{
							LayerID: "layer:1",
							Kind:    protocol.LayerKindTiled,
							Blocks: []protocol.BlockView{
								{BlockID: blkID, Label: "shell", Flavor: "terminal"},
							},
						},
					},
				},
			},
		}
		s.sessions[newID] = sv
		s.sessionOrder = append(s.sessionOrder, newID)
		replyOK(sv)

	case client.MethodSessionDestroy:
		id, _ := params["session_id"].(string)
		if id == "" {
			id = msg.SessionID
		}
		if _, ok := s.sessions[id]; !ok {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		delete(s.sessions, id)
		for i, sid := range s.sessionOrder {
			if sid == id {
				s.sessionOrder = append(s.sessionOrder[:i], s.sessionOrder[i+1:]...)
				break
			}
		}
		replyOK(map[string]any{"ok": true})

	case client.MethodSessionView:
		id, _ := params["session_id"].(string)
		if id == "" {
			id = msg.SessionID
		}
		sv, ok := s.sessions[id]
		if !ok {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		replyOK(sv)

	case client.MethodSessionAttach:
		id := msg.SessionID
		if sv, ok := s.sessions[id]; ok {
			replyOK(sv)
			return
		}
		replyErr(protocol.ErrCodeNotFound, "session not found")

	case client.MethodSessionAttachA:
		var views []protocol.SessionView
		for _, id := range s.sessionOrder {
			if sv := s.sessions[id]; sv != nil {
				views = append(views, *sv)
			}
		}
		replyOK(map[string]any{"sessions": views})

	case client.MethodSessionRename:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		sv.Label, _ = params["label"].(string)
		replyOK(sv)

	case client.MethodSessionMove:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		replyOK(sv)

	case client.MethodWindowNew:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		winID := fmt.Sprintf("window:w-%d", len(sv.Windows)+1)
		blkID := fmt.Sprintf("block:b-%d", len(sv.Windows)+10)
		label, _ := params["label"].(string)
		blk := protocol.BlockView{BlockID: blkID, Label: label, Flavor: "terminal"}
		// If command contains "exit-7", mark exited with code 7; if "echo", mark exited with code 0.
		if cmdSlice, ok := params["command"].([]any); ok && len(cmdSlice) > 0 {
			cmd0, _ := cmdSlice[0].(string)
			if cmd0 == "exit-7" {
				code := 7
				blk.Exited = true
				blk.ExitCode = &code
			} else if cmd0 == "echo" {
				code := 0
				blk.Exited = true
				blk.ExitCode = &code
			}
		}
		win := protocol.WindowView{
			WindowID:       winID,
			Label:          label,
			FocusedBlockID: blkID,
			Layers: []protocol.LayerView{
				{LayerID: "layer:1", Kind: protocol.LayerKindTiled, Blocks: []protocol.BlockView{blk}},
			},
		}
		sv.Windows = append(sv.Windows, win)
		sv.ActiveWindowID = winID
		replyOK(win)

	case client.MethodWindowFocus, client.MethodWindowFocusNext, client.MethodWindowFocusPrev,
		client.MethodWindowMove, client.MethodWindowTransfer, client.MethodBlockFocus,
		client.MethodPaneFocusDirection, client.MethodPaneFocusNext, client.MethodPaneFocusPrev,
		client.MethodPaneResize, client.MethodBlockSwap, client.MethodBlockMove, client.MethodFocusHistoryReverse:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		if blkID, _ := params["block_id"].(string); blkID != "" && msg.Method == client.MethodBlockFocus && len(sv.Windows) > 0 {
			sv.Windows[0].FocusedBlockID = blkID
		}
		replyOK(sv)

	case client.MethodWindowRename:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		winID, _ := params["window_id"].(string)
		label, _ := params["label"].(string)
		for i := range sv.Windows {
			if sv.Windows[i].WindowID == winID {
				sv.Windows[i].Label = label
				replyOK(sv.Windows[i])
				return
			}
		}
		replyErr(protocol.ErrCodeNotFound, "window not found")

	case client.MethodWindowClose:
		replyOK(map[string]any{"ok": true})

	case client.MethodSplitNew, client.MethodBlockNew:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		label, _ := params["label"].(string)
		blk := protocol.BlockView{
			BlockID: "block:split-new-001",
			Label:   label,
			Flavor:  "terminal",
		}
		if len(sv.Windows) > 0 && len(sv.Windows[0].Layers) > 0 {
			sv.Windows[0].Layers[0].Blocks = append(sv.Windows[0].Layers[0].Blocks, blk)
		}
		replyOK(blk)

	case client.MethodBlockZoom:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		blkID, _ := params["block_id"].(string)
		if len(sv.Windows) > 0 {
			if sv.Windows[0].ZoomedBlockID == blkID {
				sv.Windows[0].ZoomedBlockID = ""
			} else {
				sv.Windows[0].ZoomedBlockID = blkID
			}
		}
		replyOK(sv)

	case client.MethodBlockFloat:
		replyOK(protocol.LayerView{LayerID: "layer:float-1", Kind: protocol.LayerKindFloating})

	case client.MethodBlockList:
		sv := s.sessions[msg.SessionID]
		if sv == nil {
			replyErr(protocol.ErrCodeNotFound, "session not found")
			return
		}
		var out []protocol.BlockView
		for _, w := range sv.Windows {
			for _, l := range w.Layers {
				out = append(out, l.Blocks...)
			}
		}
		replyOK(map[string]any{"blocks": out})

	case client.MethodBlockDescribe:
		sv := s.sessions[msg.SessionID]
		blkID, _ := params["block_id"].(string)
		if sv != nil {
			for _, w := range sv.Windows {
				for _, l := range w.Layers {
					for _, b := range l.Blocks {
						if b.BlockID == blkID {
							replyOK(b)
							return
						}
					}
				}
			}
		}
		replyErr(protocol.ErrCodeNotFound, "block not found")

	case client.MethodBlockRename:
		sv := s.sessions[msg.SessionID]
		blkID, _ := params["block_id"].(string)
		label, _ := params["label"].(string)
		if sv != nil {
			for wi := range sv.Windows {
				for li := range sv.Windows[wi].Layers {
					for bi := range sv.Windows[wi].Layers[li].Blocks {
						if sv.Windows[wi].Layers[li].Blocks[bi].BlockID == blkID {
							sv.Windows[wi].Layers[li].Blocks[bi].Label = label
							replyOK(sv.Windows[wi].Layers[li].Blocks[bi])
							return
						}
					}
				}
			}
		}
		replyErr(protocol.ErrCodeNotFound, "block not found")

	case client.MethodBlockClose:
		replyOK(map[string]any{"ok": true})

	case client.MethodBlockTypes:
		replyOK(map[string]any{
			"types": []protocol.BlockCreatorInfo{
				{Name: "terminal", Flavor: "pty", Description: "Interactive PTY terminal", BuiltIn: true},
				{Name: "browser", Flavor: "web", Description: "Embedded web pane", BuiltIn: true},
			},
		})

	case client.MethodTerminalWrite:
		blkID, _ := params["block_id"].(string)
		dataStr, _ := params["data"].(string)
		s.writes[blkID] = append(s.writes[blkID], []byte(dataStr)...)
		replyOK(map[string]any{"ok": true})

	case client.MethodTerminalSendKey:
		blkID, _ := params["block_id"].(string)
		key, _ := params["key"].(string)
		s.sentKeys[blkID] = append(s.sentKeys[blkID], key)
		replyOK(map[string]any{"ok": true})

	case client.MethodTerminalFormat:
		blkID, _ := params["block_id"].(string)
		fmtName, _ := params["format"].(string)
		content := s.captureText[blkID]
		if fmtName == "html" {
			content = "<pre>" + strings.TrimSpace(content) + "</pre>"
		}
		replyOK(client.TerminalFormatResult{
			BlockID: blkID,
			Format:  fmtName,
			Content: content,
			Cols:    120,
			Rows:    40,
		})

	case client.MethodTerminalPwd:
		replyOK(map[string]any{"pwd": "/workspace/project"})

	case client.MethodClientList:
		replyOK(map[string]any{"clients": s.clients})

	case client.MethodClientInspect:
		cid, _ := params["client_id"].(string)
		for _, cl := range s.clients {
			if cl.ClientID == cid {
				replyOK(cl)
				return
			}
		}
		replyErr(protocol.ErrCodeNotFound, "client not found")

	case client.MethodClientSetLabel:
		cid, _ := params["client_id"].(string)
		label, _ := params["label"].(string)
		for i := range s.clients {
			if s.clients[i].ClientID == cid {
				s.clients[i].Info.Name = label
				replyOK(s.clients[i])
				return
			}
		}
		replyErr(protocol.ErrCodeNotFound, "client not found")

	case client.MethodClientAction, client.MethodClientPerform:
		replyOK(map[string]any{"dispatched": params["action"]})

	case client.MethodAPIList:
		replyOK(map[string]any{
			"methods": []protocol.MethodDoc{
				{Name: "session.list", Category: "session", Summary: "List active sessions"},
				{Name: "terminal.format", Category: "terminal", Summary: "Capture terminal output"},
				{Name: "whoami", Category: "server", Summary: "Inspect caller identity"},
			},
		})

	case client.MethodAPIDescribe:
		m, _ := params["method"].(string)
		if m == "session.list" {
			replyOK(protocol.MethodDoc{
				Name:        "session.list",
				Category:    "session",
				Summary:     "List active sessions",
				Description: "Returns summaries for all active Weft sessions.",
			})
			return
		}
		replyErr(protocol.ErrCodeNotFound, "method not found")

	case client.MethodDataConnect:
		ticket := "ticket:mirror-1"
		s.tickets[ticket] = func(conn net.Conn, _ client.DataHandshake) {
			dc := client.NewFramedDataConn(conn)
			_ = dc.WriteFrame(protocol.FrameData, []byte("streamed mirror bytes\n"))
			_ = dc.WriteFrame(protocol.FrameEOF, nil)
		}
		replyOK(map[string]any{"ticket": ticket})

	case "weft.fs.download_begin":
		ticket := "ticket:dl-1"
		s.tickets[ticket] = func(conn net.Conn, _ client.DataHandshake) {
			dc := client.NewFramedDataConn(conn)
			bs := client.NewByteStream(dc)
			tw := tar.NewWriter(bs)
			body := []byte("remote file content\n")
			_ = tw.WriteHeader(&tar.Header{
				Name: "hello.txt",
				Mode: 0o644,
				Size: int64(len(body)),
			})
			_, _ = tw.Write(body)
			_ = tw.Close()
			_ = bs.SendEOF()
		}
		replyOK(map[string]any{"ticket": ticket})

	case "weft.fs.upload_begin":
		ticket := "ticket:ul-1"
		s.tickets[ticket] = func(conn net.Conn, _ client.DataHandshake) {
			dc := client.NewFramedDataConn(conn)
			bs := client.NewByteStream(dc)
			tr := tar.NewReader(bs)
			for {
				hdr, err := tr.Next()
				if err != nil {
					break
				}
				data, _ := io.ReadAll(tr)
				s.mu.Lock()
				s.writes["upload:"+hdr.Name] = data
				s.mu.Unlock()
			}
			// Drain client's trailing FrameEOF before closing the data connection.
			_, _ = io.Copy(io.Discard, bs)
			_ = dc.WriteFrame(protocol.FrameOK, nil)
			_ = dc.WriteFrame(protocol.FrameEOF, nil)
		}
		replyOK(map[string]any{"ticket": ticket})

	case "weft.tunnel.dial":
		targetAddr, _ := params["address"].(string)
		ticket := fmt.Sprintf("ticket:tun-%d", time.Now().UnixNano())
		s.tickets[ticket] = func(conn net.Conn, _ client.DataHandshake) {
			dc := client.NewFramedDataConn(conn)
			bs := client.NewByteStream(dc)
			defer bs.Close()
			upstream, err := net.Dial("tcp", targetAddr)
			if err != nil {
				_ = dc.WriteFrame(protocol.FrameError, []byte(err.Error()))
				return
			}
			defer upstream.Close()
			pipeBidirectional(upstream, bs)
		}
		replyOK(map[string]any{"ticket": ticket})

	case "custom.echo":
		replyOK(params)

	default:
		replyErr(protocol.ErrCodeUnsupported, "unsupported method "+msg.Method)
	}
}

func newTestApp(t *testing.T, srv *fakeWeftServer, extraEnv map[string]string) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	tmp := t.TempDir()
	envMap := map[string]string{
		"WEFT_SOCKET":     "",
		"WEFT_HOSTS_FILE": filepath.Join(tmp, "hosts.list"),
		"WEFT_CONFIG":     filepath.Join(tmp, "init.lua"),
		"WEFT_SKILL_DIR":  filepath.Join(tmp, "skill"),
	}
	if srv != nil {
		envMap["WEFT_SOCKET"] = srv.socketPath
	}
	for k, v := range extraEnv {
		envMap[k] = v
	}

	app := &App{
		Stdin:   strings.NewReader(""),
		Stdout:  &stdout,
		Stderr:  &stderr,
		Env:     func(k string) string { return envMap[k] },
		Version: "1.2.3",
		Commit:  "abc1234",
		BuiltAt: "2026-12-07T00:00:00Z",
	}
	return app, &stdout, &stderr
}

func TestVersionAndHelp(t *testing.T) {
	app, stdout, stderr := newTestApp(t, nil, nil)

	code := app.Run(context.Background(), []string{"version"})
	if code != ExitOK {
		t.Fatalf("version exit = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "weft 1.2.3") || !strings.Contains(stdout.String(), APIRevision) {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}

	stdout.Reset()
	code = app.Run(context.Background(), []string{"version", "--json"})
	if code != ExitOK {
		t.Fatalf("version --json exit = %d", code)
	}
	var ver map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &ver); err != nil {
		t.Fatalf("unmarshal version json: %v\n%s", err, stdout.String())
	}
	if ver["version"] != "1.2.3" || ver["api_revision"] != APIRevision {
		t.Fatalf("unexpected version json: %+v", ver)
	}

	stdout.Reset()
	code = app.Run(context.Background(), []string{"help"})
	if code != ExitOK || !strings.Contains(stdout.String(), "Common Commands:") || !strings.Contains(stdout.String(), "Global Flags:") {
		t.Fatalf("help output unexpected (code=%d): %s", code, stdout.String())
	}

	stdout.Reset()
	code = app.Run(context.Background(), []string{"split", "--help"})
	if code != ExitOK || !strings.Contains(stdout.String(), "Usage: weft split") {
		t.Fatalf("split --help unexpected (code=%d): %s", code, stdout.String())
	}
}

func TestErrorExitCodesAndJSONErrors(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	if code := app.Run(context.Background(), []string{"nonexistent-cmd"}); code != ExitUsage {
		t.Fatalf("unknown cmd exit = %d, want %d", code, ExitUsage)
	}

	stderr.Reset()
	if code := app.Run(context.Background(), []string{"ls", "--bogus-flag"}); code != ExitUsage {
		t.Fatalf("unknown flag exit = %d, want %d", code, ExitUsage)
	}

	stdout.Reset()
	stderr.Reset()
	code := app.Run(context.Background(), []string{"--json", "api", "call", "does.not.exist"})
	if code != ExitError {
		t.Fatalf("rpc error exit = %d, want %d", code, ExitError)
	}
	var errPayload map[string]map[string]any
	if err := json.Unmarshal(stderr.Bytes(), &errPayload); err != nil {
		t.Fatalf("expected JSON error on stderr, got: %q (%v)", stderr.String(), err)
	}
	if errPayload["error"]["code"] != protocol.ErrCodeUnsupported {
		t.Fatalf("unexpected JSON error code: %+v", errPayload)
	}
}

func TestWhoAmIAndSessionLifecycle(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, map[string]string{
		"WEFT_BLOCK": "block:11111111-aaaa-bbbb-cccc-000000000001",
	})

	// whoami --json
	if code := app.Run(context.Background(), []string{"whoami", "--json"}); code != ExitOK {
		t.Fatalf("whoami exit=%d stderr=%s", code, stderr.String())
	}
	var who whoamiReport
	if err := json.Unmarshal(stdout.Bytes(), &who); err != nil {
		t.Fatalf("unmarshal whoami: %v", err)
	}
	if who.PID != 4242 || who.InstanceID != "inst-42" || who.BlockID != "block:11111111-aaaa-bbbb-cccc-000000000001" {
		t.Fatalf("unexpected whoami report: %+v", who)
	}

	// ls --json
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"ls", "--json"}); code != ExitOK {
		t.Fatalf("ls exit=%d stderr=%s", code, stderr.String())
	}
	var sessions []protocol.SessionSummary
	if err := json.Unmarshal(stdout.Bytes(), &sessions); err != nil || len(sessions) != 1 || sessions[0].Label != "dev" {
		t.Fatalf("unexpected ls json: %s (err=%v)", stdout.String(), err)
	}

	// new session with command after "--" (flag after "--" must NOT be eaten by weft)
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"new", "api", "--dir", "/tmp", "--json", "--", "go", "test", "-v"}); code != ExitOK {
		t.Fatalf("new exit=%d stderr=%s", code, stderr.String())
	}
	var created protocol.SessionView
	if err := json.Unmarshal(stdout.Bytes(), &created); err != nil || created.Label != "api" {
		t.Fatalf("unexpected new json: %s (err=%v)", stdout.String(), err)
	}

	// Verify command args passed intact
	srv.mu.Lock()
	last := srv.calls[len(srv.calls)-1]
	srv.mu.Unlock()
	cmdList, _ := last.Params["command"].([]any)
	if len(cmdList) != 3 || cmdList[2] != "-v" {
		t.Fatalf("expected passthrough command [go test -v], got %+v", last.Params["command"])
	}

	// kill newly created session by label
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"kill", "api", "--json"}); code != ExitOK {
		t.Fatalf("kill exit=%d stderr=%s", code, stderr.String())
	}
}

func TestTerminalCommandsAndSplitLayout(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	// split
	if code := app.Run(context.Background(), []string{"split", "--split=below", "-b", "editor", "--dir", "/tmp", "--json"}); code != ExitOK {
		t.Fatalf("split exit=%d stderr=%s", code, stderr.String())
	}
	var blk protocol.BlockView
	if err := json.Unmarshal(stdout.Bytes(), &blk); err != nil || blk.BlockID == "" {
		t.Fatalf("unexpected split json: %s (err=%v)", stdout.String(), err)
	}

	// send with --newline and --paste
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"send", "-b", "editor", "--newline", "--paste", "echo", "hi"}); code != ExitOK {
		t.Fatalf("send exit=%d stderr=%s", code, stderr.String())
	}
	srv.mu.Lock()
	gotWrite := string(srv.writes["block:11111111-aaaa-bbbb-cccc-000000000001"])
	srv.mu.Unlock()
	if gotWrite != "\x1b[200~echo hi\x1b[201~\n" {
		t.Fatalf("unexpected send payload: %q", gotWrite)
	}

	// send-key
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"send-key", "-b", "logs", "ctrl+c", "enter", "--json"}); code != ExitOK {
		t.Fatalf("send-key exit=%d stderr=%s", code, stderr.String())
	}
	srv.mu.Lock()
	gotKeys := srv.sentKeys["block:22222222-aaaa-bbbb-cccc-000000000002"]
	srv.mu.Unlock()
	if len(gotKeys) != 2 || gotKeys[0] != "ctrl+c" || gotKeys[1] != "enter" {
		t.Fatalf("unexpected sent keys: %+v", gotKeys)
	}

	// capture with --trim and --format html
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"capture", "-b", "editor", "--trim"}); code != ExitOK {
		t.Fatalf("capture exit=%d stderr=%s", code, stderr.String())
	}
	if stdout.String() != "hello from pane 1\nline 2\n" {
		t.Fatalf("unexpected trimmed capture: %q", stdout.String())
	}

	stdout.Reset()
	if code := app.Run(context.Background(), []string{"capture", "-b", "editor", "--format", "html", "--json"}); code != ExitOK {
		t.Fatalf("capture html --json exit=%d stderr=%s", code, stderr.String())
	}
	var capRes client.TerminalFormatResult
	if err := json.Unmarshal(stdout.Bytes(), &capRes); err != nil || !strings.Contains(capRes.Content, "<pre>") {
		t.Fatalf("unexpected capture html json: %s", stdout.String())
	}

	// zoom --on / --off / --toggle
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"zoom", "editor", "--on"}); code != ExitOK {
		t.Fatalf("zoom --on exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "zoomed block:11111111") {
		t.Fatalf("unexpected zoom --on output: %q", stdout.String())
	}
	// Calling --on again is idempotent (stays zoomed)
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"zoom", "editor", "--on"}); code != ExitOK {
		t.Fatalf("zoom --on repeat exit=%d", code)
	}
	if !strings.Contains(stdout.String(), "zoomed block:11111111") {
		t.Fatalf("expected idempotent zoom --on, got: %q", stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"zoom", "editor", "--off"}); code != ExitOK {
		t.Fatalf("zoom --off exit=%d", code)
	}
	if !strings.Contains(stdout.String(), "unzoomed") {
		t.Fatalf("unexpected zoom --off output: %q", stdout.String())
	}

	// resize, focus, move, swap
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"resize", "-b", "editor", "--direction", "right", "--amount", "10", "--json"}); code != ExitOK {
		t.Fatalf("resize exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"focus", "--direction", "right"}); code != ExitOK {
		t.Fatalf("focus exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"move", "editor", "--beside", "logs", "--split=above"}); code != ExitOK {
		t.Fatalf("move exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"swap", "editor", "logs"}); code != ExitOK {
		t.Fatalf("swap exit=%d stderr=%s", code, stderr.String())
	}
}

func TestRunWaitAndDoLua(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	// run --wait with exit code 0
	if code := app.Run(context.Background(), []string{"run", "--wait", "--json", "--", "echo", "ok"}); code != ExitOK {
		t.Fatalf("run --wait exit=%d stderr=%s", code, stderr.String())
	}
	var runRes map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &runRes); err != nil || runRes["exited"] != true || runRes["exit_code"] != float64(0) {
		t.Fatalf("unexpected run --wait json: %s", stdout.String())
	}

	// run --wait with non-zero exit code 7
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(context.Background(), []string{"run", "--wait", "--json", "--", "exit-7"}); code != 7 {
		t.Fatalf("run --wait exit-7 code = %d, want 7 (stderr=%s)", code, stderr.String())
	}

	// do --lua calling weft.call and weft.client.queue
	stdout.Reset()
	stderr.Reset()
	code := app.Run(context.Background(), []string{
		"do", "--lua",
		`local s = weft.call("session.list"); weft.client.queue("ui.sidebar.toggle", {open = true})`,
		"--json",
	})
	if code != ExitOK {
		t.Fatalf("do --lua exit=%d stderr=%s", code, stderr.String())
	}
	var luaRes map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &luaRes); err != nil || luaRes["ok"] != true || luaRes["queued"] != float64(1) {
		t.Fatalf("unexpected do --lua result: %s", stdout.String())
	}
}

func TestConfigKeymapActionsAPIAndHosts(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	cfgPath := app.Env("WEFT_CONFIG")
	luaCfg := `
weft.mode("repeat", { exclusive = true, blocked = { "escape" } })
weft.bind("ctrl+a r", "mode.enter", { mode = "repeat" })
weft.bind("repeat/h", "pane.resize", { direction = "left" })
weft.action({
  name = "custom.greet",
  description = "Say hello",
  run = function(ctx, args) end
})
`
	if err := os.WriteFile(cfgPath, []byte(luaCfg), 0o644); err != nil {
		t.Fatalf("write init.lua: %v", err)
	}

	// config check
	if code := app.Run(context.Background(), []string{"config", "check", cfgPath}); code != ExitOK {
		t.Fatalf("config check exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Status:   ok") || !strings.Contains(stdout.String(), "Actions:  1") {
		t.Fatalf("unexpected config check output:\n%s", stdout.String())
	}

	// config check invalid lua -> exit 1
	badCfg := filepath.Join(t.TempDir(), "bad.lua")
	_ = os.WriteFile(badCfg, []byte("weft.bind("), 0o644)
	if code := app.Run(context.Background(), []string{"config", "check", badCfg}); code != ExitError {
		t.Fatalf("bad config check exit = %d, want %d", code, ExitError)
	}

	// keymap human table
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"keymap"}); code != ExitOK {
		t.Fatalf("keymap exit=%d stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"Config:", "Generation:", "SHA-256:", "Modes:", "repeat", "Bindings:", "mode.enter", "pane.resize"} {
		if !strings.Contains(out, want) {
			t.Fatalf("keymap output missing %q:\n%s", want, out)
		}
	}

	// keymap --json
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"keymap", "--json"}); code != ExitOK {
		t.Fatalf("keymap --json exit=%d", code)
	}
	var km map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &km); err != nil || km["exists"] != true || km["hash"] == "" {
		t.Fatalf("unexpected keymap json: %s", stdout.String())
	}

	// actions --json (should include builtin + lua custom.greet + block.new:terminal)
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"actions", "--json"}); code != ExitOK {
		t.Fatalf("actions exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "custom.greet") || !strings.Contains(stdout.String(), "block.new:terminal") {
		t.Fatalf("actions missing expected entries:\n%s", stdout.String())
	}

	// api list, describe, call
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"api", "list", "--json"}); code != ExitOK {
		t.Fatalf("api list exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "session.list") {
		t.Fatalf("api list output missing session.list: %s", stdout.String())
	}

	stdout.Reset()
	if code := app.Run(context.Background(), []string{"api", "describe", "session.list"}); code != ExitOK {
		t.Fatalf("api describe exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "List active sessions") {
		t.Fatalf("api describe unexpected: %s", stdout.String())
	}

	stdout.Reset()
	if code := app.Run(context.Background(), []string{"api", "call", "custom.echo", "count=42", "ok=true", "name=weft", "--json"}); code != ExitOK {
		t.Fatalf("api call exit=%d stderr=%s", code, stderr.String())
	}
	var echoed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &echoed); err != nil || echoed["count"] != float64(42) || echoed["ok"] != true || echoed["name"] != "weft" {
		t.Fatalf("unexpected api call result: %s", stdout.String())
	}

	// hosts add / ls / -S lookup / remove
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"hosts", "add", "localbox", "unix://" + srv.socketPath}); code != ExitOK {
		t.Fatalf("hosts add exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"hosts", "ls", "--json"}); code != ExitOK {
		t.Fatalf("hosts ls exit=%d", code)
	}
	if !strings.Contains(stdout.String(), "localbox") {
		t.Fatalf("hosts ls missing localbox: %s", stdout.String())
	}
	// Connect via -S localbox
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"-S", "localbox", "whoami", "--json"}); code != ExitOK {
		t.Fatalf("-S localbox whoami exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(t.Context(), []string{"hosts", "edit", "localbox", "--label", "testbox", "--endpoint", "unix://" + srv.socketPath}); code != ExitOK {
		t.Fatalf("hosts edit: %s", stderr.String())
	}
	stdout.Reset()
	if code := app.Run(t.Context(), []string{"hosts", "check", "testbox", "--json"}); code != ExitOK || !strings.Contains(stdout.String(), "reachable") {
		t.Fatalf("hosts check: %s %s", stderr.String(), stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"hosts", "remove", "testbox"}); code != ExitOK {
		t.Fatalf("hosts remove exit=%d stderr=%s", code, stderr.String())
	}
}

func TestCompletionSkillTerminfoAndServerHooks(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	// completion bash/zsh/fish
	for _, sh := range []string{"bash", "zsh", "fish"} {
		stdout.Reset()
		if code := app.Run(context.Background(), []string{"completion", sh}); code != ExitOK {
			t.Fatalf("completion %s exit=%d stderr=%s", sh, code, stderr.String())
		}
		if len(stdout.String()) < 100 {
			t.Fatalf("completion %s output too short", sh)
		}
	}

	// skill show, __internal skill, skill setup, skill remove
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"skill", "show"}); code != ExitOK || !strings.Contains(stdout.String(), "Weft CLI Guide") {
		t.Fatalf("skill show unexpected (code=%d): %s", code, stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"__internal", "skill"}); code != ExitOK || !strings.Contains(stdout.String(), "Weft CLI Guide") {
		t.Fatalf("__internal skill unexpected (code=%d)", code)
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"skill", "setup", "--json"}); code != ExitOK {
		t.Fatalf("skill setup exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(t.Context(), []string{"skill", "status", "--json"}); code != ExitOK || !strings.Contains(stdout.String(), "current") {
		t.Fatalf("skill status: %s %s", stderr.String(), stdout.String())
	}
	skillPath := filepath.Join(app.Env("WEFT_SKILL_DIR"), "SKILL.md")
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("expected skill file at %s: %v", skillPath, err)
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"skill", "remove"}); code != ExitOK {
		t.Fatalf("skill remove exit=%d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(skillPath); !os.IsNotExist(err) {
		t.Fatalf("expected skill file to be removed")
	}

	for _, cmd := range []string{"skill", "terminfo"} {
		stdout.Reset()
		if code := app.Run(t.Context(), []string{cmd, "status", "--json"}); code != ExitOK || !json.Valid(stdout.Bytes()) {
			t.Fatalf("%s status: %s %s", cmd, stderr.String(), stdout.String())
		}
	}
	// terminfo show
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"terminfo", "show", "--json"}); code != ExitOK || !strings.Contains(stdout.String(), "xterm-256color") {
		t.Fatalf("terminfo show unexpected (code=%d): %s", code, stdout.String())
	}

	// server status, logs, stop --if-idle (busy), stop
	logFile := filepath.Join(t.TempDir(), "server.log")
	_ = os.WriteFile(logFile, []byte("line1\nline2\nline3\n"), 0o644)
	app.ServerHooks.LogsPath = func(string) string { return logFile }

	stdout.Reset()
	if code := app.Run(context.Background(), []string{"server", "status", "--json"}); code != ExitOK {
		t.Fatalf("server status exit=%d stderr=%s", code, stderr.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"server", "logs", "-n", "2"}); code != ExitOK || stdout.String() != "line2\nline3\n" {
		t.Fatalf("server logs unexpected (code=%d): %q", code, stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"server", "stop", "--if-idle", "--json"}); code != ExitOK || !strings.Contains(stdout.String(), `"reason": "busy"`) {
		t.Fatalf("server stop --if-idle expected busy, got (code=%d): %s", code, stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"server", "stop", "--json"}); code != ExitOK || !strings.Contains(stdout.String(), `"stopped": true`) {
		t.Fatalf("server stop unexpected (code=%d): %s", code, stdout.String())
	}
}

func TestAutostartHookOnMissingSocket(t *testing.T) {
	srv := newFakeWeftServer(t)
	missingSock := filepath.Join(filepath.Dir(srv.socketPath), "autostart.sock")

	app, stdout, stderr := newTestApp(t, nil, map[string]string{
		"WEFT_SOCKET": missingSock,
	})

	startCalled := false
	app.ServerHooks.StartDaemon = func(_ context.Context, opts ServerRunOptions) (ServerStartInfo, error) {
		startCalled = true
		// Symlink missingSock to our running fake server so the retry dial succeeds.
		if err := os.Symlink(srv.socketPath, opts.SocketPath); err != nil {
			return ServerStartInfo{}, err
		}
		return ServerStartInfo{PID: 4242, SocketPath: opts.SocketPath, Started: true}, nil
	}

	if code := app.Run(context.Background(), []string{"ls", "--json"}); code != ExitOK {
		t.Fatalf("autostart ls exit=%d stderr=%s", code, stderr.String())
	}
	if !startCalled {
		t.Fatalf("expected StartDaemon hook to be invoked")
	}
	if !strings.Contains(stdout.String(), "dev") {
		t.Fatalf("unexpected ls output after autostart: %s", stdout.String())
	}
}

func TestCopyAndForwardAndEvents(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	// Register host alias for cp
	if code := app.Run(context.Background(), []string{"hosts", "add", "rem", "unix://" + srv.socketPath}); code != ExitOK {
		t.Fatalf("hosts add exit=%d stderr=%s", code, stderr.String())
	}

	// cp download: rem:/hello.txt -> local file
	dlPath := filepath.Join(t.TempDir(), "downloaded.txt")
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"cp", "rem:/hello.txt", dlPath, "--json"}); code != ExitOK {
		t.Fatalf("cp download exit=%d stderr=%s", code, stderr.String())
	}
	got, err := os.ReadFile(dlPath)
	if err != nil || string(got) != "remote file content\n" {
		t.Fatalf("downloaded file mismatch: %q (err=%v)", string(got), err)
	}

	// cp upload: local file -> rem:/dest.txt
	ulPath := filepath.Join(t.TempDir(), "upload.txt")
	_ = os.WriteFile(ulPath, []byte("uploaded payload"), 0o644)
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"cp", ulPath, "rem:/dest.txt", "--json"}); code != ExitOK {
		t.Fatalf("cp upload exit=%d stderr=%s", code, stderr.String())
	}
	srv.mu.Lock()
	uploaded := string(srv.writes["upload:upload.txt"])
	srv.mu.Unlock()
	if uploaded != "uploaded payload" {
		t.Fatalf("uploaded payload mismatch: %q", uploaded)
	}

	// block stream
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"block", "stream", "editor"}); code != ExitOK {
		t.Fatalf("block stream exit=%d stderr=%s", code, stderr.String())
	}
	if stdout.String() != "streamed mirror bytes\n" {
		t.Fatalf("unexpected block stream output: %q", stdout.String())
	}

	// forward -L to a local echo TCP server
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Pick a free local port for the forward listener.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe port: %v", err)
	}
	localAddr := probeLn.Addr().String()
	_ = probeLn.Close()

	fwdCtx, fwdCancel := context.WithCancel(context.Background())
	fwdDone := make(chan int, 1)
	stdout.Reset()
	stderr.Reset()
	go func() {
		fwdDone <- app.Run(fwdCtx, []string{"forward", "-L", localAddr + ":" + echoLn.Addr().String()})
	}()

	// Wait briefly until forwarder binds localAddr.
	var fwdConn net.Conn
	for i := 0; i < 30; i++ {
		fwdConn, err = net.DialTimeout("tcp", localAddr, 100*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		fwdCancel()
		t.Fatalf("failed to connect to forwarded port %s: %v (stderr=%s)", localAddr, err, stderr.String())
	}
	_, _ = fwdConn.Write([]byte("ping-through-weft"))
	if tc, ok := fwdConn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	echoed, _ := io.ReadAll(fwdConn)
	_ = fwdConn.Close()
	fwdCancel()
	if code := <-fwdDone; code != ExitOK {
		t.Fatalf("forward exit = %d, stderr=%s", code, stderr.String())
	}
	if string(echoed) != "ping-through-weft" {
		t.Fatalf("forward echoed %q, want %q", string(echoed), "ping-through-weft")
	}

	// events --json with --type filter
	evCtx, evCancel := context.WithCancel(context.Background())
	evApp, evOut, evErr := newTestApp(t, srv, nil)
	evDone := make(chan int, 1)
	go func() {
		evDone <- evApp.Run(evCtx, []string{"events", "--type", "block.exited", "--json"})
	}()

	time.Sleep(60 * time.Millisecond)
	srv.broadcastEvent(protocol.Event{Seq: 1, Type: "ignored.event", SessionID: "session:aaaa1111-0000-0000-0000-000000000001"})
	srv.broadcastEvent(protocol.Event{Seq: 2, Type: "block.exited", BlockID: "block:11111111-aaaa-bbbb-cccc-000000000001", Data: json.RawMessage(`{"exit_code":0}`)})
	time.Sleep(60 * time.Millisecond)
	evCancel()
	if code := <-evDone; code != ExitOK {
		t.Fatalf("events exit=%d stderr=%s", code, evErr.String())
	}
	lines := strings.Split(strings.TrimSpace(evOut.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"block.exited"`) {
		t.Fatalf("expected 1 filtered NDJSON event, got: %q", evOut.String())
	}
}

func TestDialFuncOverNetPipe(t *testing.T) {
	// Verify App works seamlessly over pure in-memory net.Pipe() via DialFunc as well.
	cConn, sConn := net.Pipe()
	defer sConn.Close()

	go func() {
		br := bufio.NewReader(sConn)
		for {
			msg, err := protocol.ReadMessage(br)
			if err != nil {
				return
			}
			if msg.Method == client.MethodSessionList {
				resp, _ := protocol.NewResponse(msg.ID, map[string]any{
					"sessions": []protocol.SessionSummary{
						{SessionID: "session:pipe-1", Label: "in-memory", WindowCount: 1, BlockCount: 1},
					},
				})
				_ = protocol.WriteMessage(sConn, resp)
			} else {
				resp := protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeUnsupported, "nope", nil))
				_ = protocol.WriteMessage(sConn, resp)
			}
		}
	}()

	app, stdout, stderr := newTestApp(t, nil, nil)
	app.DialFunc = func(_ context.Context, _ string, opts client.DialOptions) (*client.Client, error) {
		return client.NewFromTransport(client.NewNDJSONTransport(cConn), opts), nil
	}

	if code := app.Run(context.Background(), []string{"ls", "--json"}); code != ExitOK {
		t.Fatalf("net.Pipe ls exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "in-memory") {
		t.Fatalf("unexpected net.Pipe ls output: %s", stdout.String())
	}
}

func TestLayoutCommandValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := App{Stdout: &stdout, Stderr: &stderr, Env: func(string) string { return "" }}
	unusedSock := filepath.Join(t.TempDir(), "unused.sock")
	for _, args := range [][]string{
		{"tab", "move", "--index", "0"},
		{"tab", "move", "main", "0"},
		{"tab", "move", "--to-session", "other"},
		{"session", "move", "dev", "0"},
		{"tab", "move", "--before", "2", "--index", "1"},
		{"tab", "move", "--to", "first", "--to", "second"},
		{"session", "move", "--after", "dev", "--before", "other"},
		{"app", "fullscreen", "--on", "--off"},
		{"app", "maximize", "unexpected"},
		{"app", "close", "--toggle"},
		{"tab", "next", "other"},
		{"tab", "focus", "--next", "--prev"},
		{"tab", "focus", "a", "b"},
	} {
		stderr.Reset()
		if code := app.Run(t.Context(), append([]string{"--socket", unusedSock, "--no-autostart"}, args...)); code != ExitUsage {
			t.Errorf("%v exit=%d: %s", args, code, stderr.String())
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := app.Run(t.Context(), []string{"rename", "--help"}); code != ExitOK || !strings.Contains(stdout.String(), "Usage: weft rename") {
		t.Errorf("rename --help exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestClientListIDs(t *testing.T) {
	app, out, stderr := newTestApp(t, newFakeWeftServer(t), nil)
	for _, short := range []bool{false, true} {
		args := []string{"client", "ls", "-q"}
		want := "client:aaaa1111-0000-0000-0000-000000000001"
		if short {
			args = append(args, "--short")
			want = shortID(want)
		}
		out.Reset()
		if code := app.Run(t.Context(), args); code != ExitOK || strings.TrimSpace(out.String()) != want {
			t.Fatalf("%v returned %q: %s", args, out.String(), stderr.String())
		}
	}
}

func TestResourceSubcommands(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	cmds := [][]string{
		{"session", "inspect", "dev", "--json"},
		{"session", "rename", "dev", "dev2", "--json"},
		{"session", "move", "dev2", "--index", "1", "--json"},
		{"window", "ls", "--json"},
		{"window", "new", "tests", "-c", t.TempDir(), "--env", "VAR=a=b", "--focus", "--json"},
		{"window", "inspect", "tests", "--json"},
		{"window", "focus", "main", "--json"},
		{"tab", "rename", "main", "code", "--json"},
		{"rename", "tab", "code", "main", "--json"},
		{"window", "rename", "main", "primary", "--json"},
		{"window", "move", "primary", "--index", "1", "--json"},
		{"window", "close", "tests", "--json"},
		{"block", "ls", "--json"},
		{"block", "inspect", "editor", "--json"},
		{"block", "types", "--json"},
		{"block", "new", "--creator", "terminal", "--label", "extra", "--json"},
		{"block", "call", "editor", "terminal.pwd", "--json"},
		{"block", "rename", "editor", "vim", "--json"},
		{"block", "close", "extra", "--json"},
		{"client", "ls", "--json"},
		{"client", "inspect", "desktop-gui", "--json"},
		{"client", "rename", "desktop-gui", "macbook", "--json"},
		{"open", "-C", "macbook", "https://example.com", "--json"},
	}

	for _, args := range cmds {
		stdout.Reset()
		stderr.Reset()
		if code := app.Run(context.Background(), args); code != ExitOK {
			t.Fatalf("cmd %v failed (code=%d): stderr=%s", args, code, stderr.String())
		}
		var js any
		if err := json.Unmarshal(stdout.Bytes(), &js); err != nil {
			t.Fatalf("cmd %v did not emit valid JSON: %v\nstdout=%s", args, err, stdout.String())
		}
	}
}

func TestParseCopyEndpointWindowsSafety(t *testing.T) {
	cases := []struct {
		in       string
		isRemote bool
		host     string
		path     string
	}{
		{`C:\Users\alice\file.txt`, false, "", `C:\Users\alice\file.txt`},
		{`D:/work/out.log`, false, "", `D:/work/out.log`},
		{`prod:/var/log/app.log`, true, "prod", "/var/log/app.log"},
		{`ssh://ops@prod:/var/log/app.log`, true, "ssh://ops@prod", "/var/log/app.log"},
		{`./local.txt`, false, "", `./local.txt`},
	}
	for _, tc := range cases {
		got := parseCopyEndpoint(tc.in)
		if got.isRemote != tc.isRemote || got.host != tc.host || got.path != tc.path {
			t.Fatalf("parseCopyEndpoint(%q) = %+v, want remote=%v host=%q path=%q",
				tc.in, got, tc.isRemote, tc.host, tc.path)
		}
	}
}

func TestWaitCommand(t *testing.T) {
	srv := newFakeWeftServer(t)
	app, stdout, stderr := newTestApp(t, srv, nil)

	done := make(chan int, 1)
	go func() {
		done <- app.Run(context.Background(), []string{"wait", "-b", "editor", "--timeout", "2s", "--json"})
	}()

	time.Sleep(60 * time.Millisecond)
	srv.broadcastEvent(protocol.Event{
		Seq:       10,
		Type:      "block.exited",
		SessionID: "session:aaaa1111-0000-0000-0000-000000000001",
		BlockID:   "block:11111111-aaaa-bbbb-cccc-000000000001",
		Data:      json.RawMessage(`{"exit_code":0}`),
	})

	if code := <-done; code != ExitOK {
		t.Fatalf("wait exit=%d stderr=%s", code, stderr.String())
	}
	var res map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil || res["exited"] != true {
		t.Fatalf("unexpected wait json: %s", stdout.String())
	}
}
