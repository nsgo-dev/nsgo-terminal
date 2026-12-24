package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func TestParseAddressAndDefaultSocketPath(t *testing.T) {
	cases := []struct {
		in     string
		scheme TransportScheme
		host   string
		path   string
		user   string
		port   string
	}{
		{"unix:///tmp/weft.sock", SchemeUnix, "", "/tmp/weft.sock", "", ""},
		{"/tmp/weft.sock", SchemeUnix, "", "/tmp/weft.sock", "", ""},
		{"tcp://127.0.0.1:9000", SchemeTCP, "127.0.0.1:9000", "", "", ""},
		{"127.0.0.1:9000", SchemeTCP, "127.0.0.1:9000", "", "", ""},
		{"[::1]:9000", SchemeTCP, "[::1]:9000", "", "", ""},
		{"ws://127.0.0.1:8080/ws/rpc", SchemeWS, "127.0.0.1:8080", "", "", ""},
		{"wss://weft.example.com/app", SchemeWSS, "weft.example.com", "", "", ""},
		{"ssh://alice@devbox:2222", SchemeSSH, "devbox", "", "alice", "2222"},
		{"ssh://devbox", SchemeSSH, "devbox", "", "", ""},
	}
	for _, tc := range cases {
		got, err := ParseAddress(tc.in)
		if err != nil {
			t.Fatalf("ParseAddress(%q) unexpected error: %v", tc.in, err)
		}
		if got.Scheme != tc.scheme || got.Host != tc.host || got.Path != tc.path || got.User != tc.user || got.Port != tc.port {
			t.Fatalf("ParseAddress(%q) = %+v, want scheme=%q host=%q path=%q user=%q port=%q",
				tc.in, got, tc.scheme, tc.host, tc.path, tc.user, tc.port)
		}
	}

	for _, bad := range []string{"", "ftp://example.com", "not-an-address", "tcp://missing-port", "ssh://"} {
		if _, err := ParseAddress(bad); err == nil {
			t.Fatalf("ParseAddress(%q) expected error, got nil", bad)
		}
	}

	// DefaultSocketPath honors WEFT_SOCKET and defaults to <UserCacheDir>/weft/server.sock.
	t.Setenv("WEFT_SOCKET", "")
	def := DefaultSocketPath()
	if !strings.HasSuffix(def, filepath.Join("weft", "server.sock")) {
		t.Fatalf("DefaultSocketPath() = %q, want suffix weft/server.sock", def)
	}

	custom := filepath.Join(t.TempDir(), "custom.sock")
	t.Setenv("WEFT_SOCKET", custom)
	if got := DefaultSocketPath(); got != custom {
		t.Fatalf("DefaultSocketPath() with WEFT_SOCKET = %q, want %q", got, custom)
	}
}

func TestConcurrentRPCErrorAndEventsOverPipe(t *testing.T) {
	cConn, sConn := net.Pipe()
	defer sConn.Close()

	var serverWriteMu sync.Mutex
	sendServer := func(msg *protocol.Message) error {
		serverWriteMu.Lock()
		defer serverWriteMu.Unlock()
		return protocol.WriteMessage(sConn, msg)
	}

	replySeen := make(chan map[string]any, 1)

	// Mock server goroutine.
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		br := bufio.NewReader(sConn)
		for {
			msg, err := protocol.ReadMessage(br)
			if err != nil {
				return
			}
			if msg.Type != protocol.MessageTypeRequest {
				continue
			}

			// Handle each request concurrently to exercise out-of-order responses.
			go func(req *protocol.Message) {
				switch req.Method {
				case MethodServerVersion:
					resp, _ := protocol.NewResponse(req.ID, protocol.ServerVersion{
						Version:  "1.2.3",
						Protocol: "weft.v1",
					})
					_ = sendServer(resp)

				case MethodWhoAmI:
					resp, _ := protocol.NewResponse(req.ID, protocol.WhoAmI{
						ClientID: "client:test-1",
					})
					_ = sendServer(resp)

				case MethodSessionView:
					var params map[string]any
					_ = json.Unmarshal(req.Params, &params)
					if params["session_id"] == "missing" {
						_ = sendServer(protocol.NewErrorResponse(req.ID, protocol.NewRPCError(protocol.ErrCodeNotFound, "session not found", nil)))
						return
					}
					resp, _ := protocol.NewResponse(req.ID, protocol.SessionView{
						SessionID: req.SessionID,
						Label:     "main",
						Revision:  42,
					})
					_ = sendServer(resp)

				case "test.slow":
					time.Sleep(300 * time.Millisecond)
					resp, _ := protocol.NewResponse(req.ID, map[string]any{"ok": true})
					_ = sendServer(resp)

				case MethodClientReply:
					var params map[string]any
					_ = json.Unmarshal(req.Params, &params)
					replySeen <- params
					resp, _ := protocol.NewResponse(req.ID, map[string]any{"ok": true})
					_ = sendServer(resp)

				default:
					resp, _ := protocol.NewResponse(req.ID, map[string]any{"echo_method": req.Method})
					_ = sendServer(resp)
				}
			}(msg)
		}
	}()

	performCalled := make(chan ClientPerformRequest, 2)
	cli := NewFromTransport(NewNDJSONTransport(cConn), DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "unit-test", Platform: "darwin"},
		OnClientPerform: func(req ClientPerformRequest) (any, error) {
			performCalled <- req
			return map[string]any{"handled": req.Action}, nil
		},
	})
	defer cli.Close()

	// 1. Concurrent RPC fan-out (25 concurrent goroutines).
	const workers = 25
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if i%2 == 0 {
				ver, err := cli.ServerVersion(ctx)
				if err != nil {
					errs <- err
					return
				}
				if ver.Version != "1.2.3" {
					errs <- fmt.Errorf("got version %q, want 1.2.3", ver.Version)
				}
			} else {
				view, err := cli.ViewSession(ctx, fmt.Sprintf("session:%d", i))
				if err != nil {
					errs <- err
					return
				}
				if view.Revision != 42 {
					errs <- fmt.Errorf("got revision %d, want 42", view.Revision)
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RPC error: %v", err)
	}

	// 2. Structured RPC error handling.
	_, err := cli.ViewSession(context.Background(), "missing")
	var rpcErr *protocol.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != protocol.ErrCodeNotFound {
		t.Fatalf("expected *protocol.RPCError not_found, got %v", err)
	}

	// 3. Context cancellation / timeout on slow RPC.
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := cli.RawCall(timeoutCtx, "test.slow", "", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}

	// 4. Event fan-out to two subscribers + unsubscribe.
	evCh1, unsub1 := cli.SubscribeEvents()
	defer unsub1()
	evCh2, unsub2 := cli.SubscribeEvents()

	wantEv := &protocol.Event{
		Seq:       7,
		Type:      "block.updated",
		SessionID: "session:1",
		BlockID:   "block:1",
		Timestamp: time.Now().UTC().Truncate(time.Second),
	}
	if err := sendServer(protocol.NewEventMessage(wantEv)); err != nil {
		t.Fatalf("send event: %v", err)
	}

	for idx, ch := range []<-chan protocol.Event{evCh1, evCh2} {
		select {
		case got := <-ch:
			if got.Seq != wantEv.Seq || got.Type != wantEv.Type || got.BlockID != wantEv.BlockID {
				t.Fatalf("subscriber %d got %+v, want %+v", idx+1, got, wantEv)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("subscriber %d timed out waiting for event", idx+1)
		}
	}

	unsub2()
	if _, open := <-evCh2; open {
		t.Fatalf("expected unsubscribed channel to be closed")
	}

	// 5. Incoming client.perform event triggers OnClientPerform and sends client.reply.
	performPayload, _ := json.Marshal(ClientPerformRequest{
		RequestID: "perf-99",
		SessionID: "session:1",
		Action:    "copy_selection",
		Args:      map[string]any{"format": "plain"},
	})
	if err := sendServer(protocol.NewEventMessage(&protocol.Event{
		Seq:       8,
		Type:      MethodClientPerform,
		SessionID: "session:1",
		Data:      performPayload,
	})); err != nil {
		t.Fatalf("send client.perform event: %v", err)
	}

	select {
	case req := <-performCalled:
		if req.Action != "copy_selection" || req.RequestID != "perf-99" {
			t.Fatalf("unexpected perform request: %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for OnClientPerform callback")
	}

	select {
	case reply := <-replySeen:
		if reply["request_id"] != "perf-99" {
			t.Fatalf("unexpected client.reply payload: %+v", reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for client.reply")
	}

	_ = cli.Close()
	<-serverDone
}

func TestWebSocketRPCAndMirrorConn(t *testing.T) {
	const expectedToken = "secret-bearer-token"
	const expectedBlock = "block:ws-term-1"
	const expectedTicket = "ticket:ws-mirror-1"

	var (
		receivedInput  = make(chan []byte, 4)
		receivedResize = make(chan protocol.ResizePayload, 4)
		receivedEOF    = make(chan struct{}, 1)
		gotAuthHeader  string
		authMu         sync.Mutex
	)

	mux := http.NewServeMux()
	mux.HandleFunc(WSPathRPC, func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		gotAuthHeader = r.Header.Get("Authorization")
		authMu.Unlock()

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")

		ctx := r.Context()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var msg protocol.Message
			if err := json.Unmarshal(data, &msg); err != nil {
				return
			}
			var resp *protocol.Message
			switch msg.Method {
			case MethodServerStatus:
				resp, _ = protocol.NewResponse(msg.ID, protocol.ServerStatus{
					Running:      true,
					SessionCount: 2,
					BlockCount:   5,
				})
			case MethodDataConnect:
				var p struct {
					BlockID  string `json:"block_id"`
					Protocol string `json:"protocol"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				if p.BlockID != expectedBlock || p.Protocol != protocol.ProtocolTerminalMirrorV1 {
					resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "unexpected data.connect params", nil))
				} else {
					resp, _ = protocol.NewResponse(msg.ID, map[string]string{"ticket": expectedTicket})
				}
			default:
				resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeNotFound, "unknown method", nil))
			}
			raw, _ := json.Marshal(resp)
			if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
				return
			}
		}
	})

	mux.HandleFunc(WSPathData, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ticket") != expectedTicket {
			http.Error(w, "bad ticket", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("protocol") != protocol.ProtocolTerminalMirrorV1 {
			http.Error(w, "bad protocol", http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")

		dc := NewWebSocketDataConn(conn)

		// Send ping (should be answered with pong silently) + two VT data frames.
		_ = dc.WriteFrame(protocol.FramePing, []byte("hb"))
		_ = dc.WriteFrame(protocol.FrameData, []byte("\x1b[2Jhello "))
		_ = dc.WriteFrame(protocol.FrameData, []byte("world!"))

		// Read client frames (pong, input, resize, EOF).
		for {
			typ, payload, err := dc.ReadFrame()
			if err != nil {
				return
			}
			switch typ {
			case protocol.FrameInput:
				receivedInput <- payload
			case protocol.FrameResize:
				rp, err := protocol.ParseResizePayload(payload)
				if err == nil {
					receivedResize <- rp
				}
			case protocol.FrameEOF:
				select {
				case receivedEOF <- struct{}{}:
				default:
				}
				return
			}
		}
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cli, err := Dial(ctx, wsURL, DialOptions{
		Token:   expectedToken,
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial(%q) failed: %v", wsURL, err)
	}
	defer cli.Close()

	status, err := cli.ServerStatus(ctx)
	if err != nil {
		t.Fatalf("ServerStatus failed: %v", err)
	}
	if !status.Running || status.SessionCount != 2 || status.BlockCount != 5 {
		t.Fatalf("unexpected ServerStatus: %+v", status)
	}

	authMu.Lock()
	if gotAuthHeader != "Bearer "+expectedToken {
		authMu.Unlock()
		t.Fatalf("Authorization header = %q, want %q", gotAuthHeader, "Bearer "+expectedToken)
	}
	authMu.Unlock()

	mc, err := cli.OpenMirror(ctx, expectedBlock)
	if err != nil {
		t.Fatalf("OpenMirror failed: %v", err)
	}

	// Read with a tiny buffer (4 bytes at a time) to verify seamless buffering across frames.
	wantOut := "\x1b[2Jhello world!"
	var gotOut bytes.Buffer
	small := make([]byte, 4)
	for gotOut.Len() < len(wantOut) {
		n, err := mc.Read(small)
		if err != nil {
			t.Fatalf("MirrorConn.Read failed: %v", err)
		}
		gotOut.Write(small[:n])
	}
	if gotOut.String() != wantOut {
		t.Fatalf("MirrorConn.Read got %q, want %q", gotOut.String(), wantOut)
	}

	// Write input bytes -> FrameInput.
	if n, err := mc.Write([]byte("ls -la\r")); err != nil || n != 7 {
		t.Fatalf("MirrorConn.Write = (%d, %v), want (7, nil)", n, err)
	}
	select {
	case in := <-receivedInput:
		if string(in) != "ls -la\r" {
			t.Fatalf("server received input %q, want %q", string(in), "ls -la\r")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for FrameInput")
	}

	// ResizePixels & Resize -> FrameResize.
	if err := mc.ResizePixels(120, 40, 10, 20); err != nil {
		t.Fatalf("MirrorConn.ResizePixels failed: %v", err)
	}
	select {
	case rp := <-receivedResize:
		if rp.Cols != 120 || rp.Rows != 40 || rp.CellW != 10 || rp.CellH != 20 {
			t.Fatalf("unexpected ResizePayload: %+v", rp)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for FrameResize")
	}

	if err := mc.Resize(80, 24); err != nil {
		t.Fatalf("MirrorConn.Resize failed: %v", err)
	}
	select {
	case rp := <-receivedResize:
		if rp.Cols != 80 || rp.Rows != 24 || rp.CellW != 0 || rp.CellH != 0 {
			t.Fatalf("unexpected ResizePayload from Resize: %+v", rp)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for second FrameResize")
	}

	// Close -> FrameEOF.
	if err := mc.Close(); err != nil {
		t.Fatalf("MirrorConn.Close failed: %v", err)
	}
	select {
	case <-receivedEOF:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for FrameEOF")
	}
}

func TestUnixSocketDataHandshakeAndByteStream(t *testing.T) {
	// Keep Unix socket path short (<104 bytes on macOS sun_path limit).
	dir, err := os.MkdirTemp("", "weft-")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	// Dual-purpose Unix server: checks first line for DataHandshake vs JSON-RPC request.
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				firstLine, err := br.ReadBytes('\n')
				if err != nil {
					return
				}
				var peek struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal(bytes.TrimSpace(firstLine), &peek)

				if peek.Type == DataHandshakeType {
					var hs DataHandshake
					if err := json.Unmarshal(bytes.TrimSpace(firstLine), &hs); err != nil {
						return
					}
					if hs.Ticket != "ticket:bytes-1" || hs.Protocol != protocol.ProtocolDataBytesV1 {
						_ = protocol.WriteFrame(c, protocol.FrameError, []byte("invalid ticket"))
						return
					}
					// Echo all received FrameData frames back and finish with FrameEOF upon client FrameEOF.
					for {
						typ, payload, err := protocol.ReadFrame(br)
						if err != nil {
							return
						}
						switch typ {
						case protocol.FrameData:
							_ = protocol.WriteFrame(c, protocol.FrameData, bytes.ToUpper(payload))
						case protocol.FrameEOF:
							_ = protocol.WriteFrame(c, protocol.FrameEOF, nil)
							return
						}
					}
				}

				// Control RPC connection: handle first message and subsequent messages.
				handleRPC := func(msg *protocol.Message) {
					switch msg.Method {
					case MethodSessionList:
						resp, _ := protocol.NewResponse(msg.ID, []protocol.SessionSummary{
							{SessionID: "session:unix-1", Label: "work", WindowCount: 1},
						})
						_ = protocol.WriteMessage(c, resp)
					default:
						resp, _ := protocol.NewResponse(msg.ID, map[string]any{"ok": true})
						_ = protocol.WriteMessage(c, resp)
					}
				}
				var firstMsg protocol.Message
				if err := json.Unmarshal(bytes.TrimSpace(firstLine), &firstMsg); err == nil {
					handleRPC(&firstMsg)
				}
				for {
					msg, err := protocol.ReadMessage(br)
					if err != nil {
						return
					}
					handleRPC(msg)
				}
			}(conn)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cli, err := Dial(ctx, "unix://"+sockPath, DialOptions{})
	if err != nil {
		t.Fatalf("Dial unix failed: %v", err)
	}
	defer cli.Close()

	sessions, err := cli.ListSessions(ctx)
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(sessions) != 1 || sessions[0].SessionID != "session:unix-1" {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}

	bs, err := cli.OpenByteStream(ctx, "ticket:bytes-1")
	if err != nil {
		t.Fatalf("OpenByteStream failed: %v", err)
	}
	defer bs.Close()

	if _, err := bs.Write([]byte("hello weft")); err != nil {
		t.Fatalf("ByteStream.Write failed: %v", err)
	}
	if err := bs.SendEOF(); err != nil {
		t.Fatalf("ByteStream.SendEOF failed: %v", err)
	}

	echoed, err := io.ReadAll(bs)
	if err != nil {
		t.Fatalf("io.ReadAll(ByteStream) failed: %v", err)
	}
	if string(echoed) != "HELLO WEFT" {
		t.Fatalf("ByteStream echoed %q, want %q", string(echoed), "HELLO WEFT")
	}
}

func TestTCPDialAndMirrorErrorFrame(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				firstLine, err := br.ReadBytes('\n')
				if err != nil {
					return
				}
				var peek struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal(bytes.TrimSpace(firstLine), &peek)
				if peek.Type == DataHandshakeType {
					hs, err := ReadDataHandshake(bufio.NewReader(bytes.NewReader(firstLine)))
					if err != nil || hs.Ticket != "ticket:tcp-1" {
						_ = protocol.WriteFrame(c, protocol.FrameError, []byte("bad ticket"))
						return
					}
					_ = protocol.WriteFrame(c, protocol.FrameError, []byte("block exited"))
					return
				}
				var req protocol.Message
				if err := json.Unmarshal(bytes.TrimSpace(firstLine), &req); err != nil {
					return
				}
				if req.Method == MethodDataConnect {
					resp, _ := protocol.NewResponse(req.ID, map[string]string{"ticket": "ticket:tcp-1"})
					_ = protocol.WriteMessage(c, resp)
				}
			}(conn)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cli, err := Dial(ctx, "tcp://"+ln.Addr().String(), DialOptions{})
	if err != nil {
		t.Fatalf("Dial tcp failed: %v", err)
	}
	defer cli.Close()

	mc, err := cli.OpenMirror(ctx, "block:tcp-1")
	if err != nil {
		t.Fatalf("OpenMirror tcp failed: %v", err)
	}
	defer mc.Close()

	buf := make([]byte, 32)
	_, err = mc.Read(buf)
	var streamErr *StreamError
	if !errors.As(err, &streamErr) || streamErr.Message != "block exited" {
		t.Fatalf("expected StreamError(block exited), got %v", err)
	}
}

func TestTypedRPCHelpers(t *testing.T) {
	cConn, sConn := net.Pipe()
	defer sConn.Close()

	go func() {
		br := bufio.NewReader(sConn)
		for {
			msg, err := protocol.ReadMessage(br)
			if err != nil {
				return
			}
			var res any
			switch msg.Method {
			case MethodBootstrap:
				res = BootstrapResult{ClientID: "client:boot", Session: &protocol.SessionView{SessionID: "session:1"}}
			case MethodSessionCreate, MethodSessionAttach, MethodSessionRename, MethodSessionMove,
				MethodWindowFocus, MethodWindowFocusNext, MethodWindowFocusPrev, MethodWindowMove, MethodWindowTransfer,
				MethodBlockFocus, MethodPaneFocusDirection, MethodPaneFocusNext, MethodPaneFocusPrev, MethodPaneResize,
				MethodSplitBalance, MethodBlockZoom, MethodBlockSwap, MethodBlockMove, MethodUndoClose, MethodFocusHistoryReverse:
				res = protocol.SessionView{SessionID: "session:1", Label: "ok"}
			case MethodSessionAttachA:
				res = []protocol.SessionView{{SessionID: "session:1"}}
			case MethodWindowNew, MethodWindowRename, MethodBlockDetach:
				res = protocol.WindowView{WindowID: "window:1", Label: "w1"}
			case MethodSplitNew, MethodBlockNew, MethodBlockRename, MethodBlockDescribe:
				res = protocol.BlockView{BlockID: "block:1", Label: "b1"}
			case MethodBlockFloat, MethodLayerNew, MethodLayerResize, MethodLayerRaise, MethodLayerLower, MethodLayerSetState:
				res = protocol.LayerView{LayerID: "layer:1", Kind: protocol.LayerKindFloating}
			case MethodBlockList:
				res = map[string]any{"blocks": []protocol.BlockView{{BlockID: "block:1"}}}
			case MethodBlockTypes:
				res = []protocol.BlockCreatorInfo{{Name: "terminal", BuiltIn: true}}
			case MethodTerminalFormat:
				res = TerminalFormatResult{BlockID: "block:1", Format: "plain", Content: "$ echo hi\nhi\n"}
			case MethodTerminalSize:
				res = protocol.ResizePayload{Cols: 80, Rows: 24}
			case MethodTerminalModes:
				res = protocol.TerminalModes{AltScreen: true, BracketedPaste: true}
			case MethodTerminalPwd:
				res = map[string]string{"pwd": "/tmp"}
			case MethodTerminalTitle:
				res = map[string]string{"title": "zsh"}
			case MethodTerminalPorts:
				res = []protocol.PortInfo{{Port: 3000, Protocol: "tcp"}}
			case MethodTerminalProcess:
				res = []protocol.ProcessInfo{{PID: 1234, Name: "zsh"}}
			case MethodTerminalProgramStatus:
				res = protocol.ProgramStatus{State: protocol.ProgramStateWorking, Message: "building"}
			case MethodTerminalResumeRecords:
				res = []protocol.ResumeRecord{{Command: []string{"claude"}, Chosen: true}}
			case MethodClientList:
				res = []protocol.ClientRecord{{ClientID: "client:1"}}
			case MethodClientInspect, MethodClientSetLabel:
				res = protocol.ClientRecord{ClientID: "client:1"}
			case MethodClientKeymap:
				res = protocol.KeymapResponse{ActiveMode: "normal"}
			case MethodHostList:
				res = []protocol.HostConfig{{HostID: "host:1", Name: "dev"}}
			case MethodHostPut:
				res = protocol.HostConfig{HostID: "host:1", Name: "dev"}
			case MethodAPIList:
				res = []protocol.MethodDoc{{Name: MethodWhoAmI}}
			case MethodAPIDescribe:
				res = protocol.MethodDoc{Name: MethodWhoAmI, Summary: "caller identity"}
			default:
				res = map[string]any{"ok": true}
			}
			resp, _ := protocol.NewResponse(msg.ID, res)
			_ = protocol.WriteMessage(sConn, resp)
		}
	}()

	cli := NewFromTransport(NewNDJSONTransport(cConn), DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "test-cli", Kind: "cli"},
	})
	defer cli.Close()

	ctx := context.Background()
	if r, err := cli.Bootstrap(ctx, BootstrapParams{CreateIfMissing: true}); err != nil || r.ClientID != "client:boot" {
		t.Fatalf("Bootstrap: %+v, %v", r, err)
	}
	if _, err := cli.CreateSession(ctx, CreateSessionParams{Label: "dev"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := cli.DestroySession(ctx, "session:1"); err != nil {
		t.Fatalf("DestroySession: %v", err)
	}
	if _, err := cli.AttachSession(ctx, "session:1"); err != nil {
		t.Fatalf("AttachSession: %v", err)
	}
	if all, err := cli.AttachAll(ctx); err != nil || len(all) != 1 {
		t.Fatalf("AttachAll: %+v, %v", all, err)
	}
	if err := cli.DetachSession(ctx, "session:1"); err != nil {
		t.Fatalf("DetachSession: %v", err)
	}
	if _, err := cli.RenameSession(ctx, "session:1", "new"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	if _, err := cli.MoveSession(ctx, "session:1", 0); err != nil {
		t.Fatalf("MoveSession: %v", err)
	}
	if _, err := cli.NewWindow(ctx, "session:1", NewWindowParams{Label: "w"}); err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if err := cli.CloseWindow(ctx, "session:1", "window:1"); err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if _, err := cli.FocusWindow(ctx, "session:1", "window:1"); err != nil {
		t.Fatalf("FocusWindow: %v", err)
	}
	if _, err := cli.FocusNextWindow(ctx, "session:1"); err != nil {
		t.Fatalf("FocusNextWindow: %v", err)
	}
	if _, err := cli.FocusPrevWindow(ctx, "session:1"); err != nil {
		t.Fatalf("FocusPrevWindow: %v", err)
	}
	if _, err := cli.RenameWindow(ctx, "session:1", "window:1", "w2"); err != nil {
		t.Fatalf("RenameWindow: %v", err)
	}
	if _, err := cli.MoveWindow(ctx, "session:1", "window:1", 1); err != nil {
		t.Fatalf("MoveWindow: %v", err)
	}
	if _, err := cli.TransferWindow(ctx, "session:1", "window:1", "session:2"); err != nil {
		t.Fatalf("TransferWindow: %v", err)
	}
	if _, err := cli.NewSplit(ctx, "session:1", NewSplitParams{Axis: protocol.AxisHorizontal}); err != nil {
		t.Fatalf("NewSplit: %v", err)
	}
	if _, err := cli.NewBlock(ctx, "session:1", NewBlockParams{Creator: "terminal"}); err != nil {
		t.Fatalf("NewBlock: %v", err)
	}
	if err := cli.CloseBlock(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("CloseBlock: %v", err)
	}
	if _, err := cli.FocusBlock(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("FocusBlock: %v", err)
	}
	if _, err := cli.FocusDirection(ctx, "session:1", "right"); err != nil {
		t.Fatalf("FocusDirection: %v", err)
	}
	if _, err := cli.FocusNextPane(ctx, "session:1"); err != nil {
		t.Fatalf("FocusNextPane: %v", err)
	}
	if _, err := cli.FocusPrevPane(ctx, "session:1"); err != nil {
		t.Fatalf("FocusPrevPane: %v", err)
	}
	if _, err := cli.ResizePane(ctx, "session:1", ResizePaneParams{Direction: "right", Delta: 0.1}); err != nil {
		t.Fatalf("ResizePane: %v", err)
	}
	if _, err := cli.BalanceSplits(ctx, "session:1", "window:1"); err != nil {
		t.Fatalf("BalanceSplits: %v", err)
	}
	if _, err := cli.ZoomBlock(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("ZoomBlock: %v", err)
	}
	if _, err := cli.SwapBlocks(ctx, "session:1", "block:1", "block:2"); err != nil {
		t.Fatalf("SwapBlocks: %v", err)
	}
	if _, err := cli.MoveBlock(ctx, "session:1", MoveBlockParams{BlockID: "block:1", TargetBlockID: "block:2"}); err != nil {
		t.Fatalf("MoveBlock: %v", err)
	}
	if _, err := cli.DetachBlock(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("DetachBlock: %v", err)
	}
	if _, err := cli.FloatBlock(ctx, "session:1", FloatBlockParams{BlockID: "block:1"}); err != nil {
		t.Fatalf("FloatBlock: %v", err)
	}
	if _, err := cli.NewLayer(ctx, "session:1", NewLayerParams{Kind: protocol.LayerKindFloating}); err != nil {
		t.Fatalf("NewLayer: %v", err)
	}
	if _, err := cli.ResizeLayer(ctx, "session:1", "layer:1", [4]float64{0.1, 0.1, 0.8, 0.8}); err != nil {
		t.Fatalf("ResizeLayer: %v", err)
	}
	if _, err := cli.RaiseLayer(ctx, "session:1", "layer:1"); err != nil {
		t.Fatalf("RaiseLayer: %v", err)
	}
	if _, err := cli.LowerLayer(ctx, "session:1", "layer:1"); err != nil {
		t.Fatalf("LowerLayer: %v", err)
	}
	if _, err := cli.SetLayerState(ctx, "session:1", "layer:1", true); err != nil {
		t.Fatalf("SetLayerState: %v", err)
	}
	if err := cli.CloseLayer(ctx, "session:1", "layer:1"); err != nil {
		t.Fatalf("CloseLayer: %v", err)
	}
	if _, err := cli.RenameBlock(ctx, "session:1", "block:1", "shell"); err != nil {
		t.Fatalf("RenameBlock: %v", err)
	}
	if _, err := cli.DescribeBlock(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("DescribeBlock: %v", err)
	}
	if blocks, err := cli.ListBlocks(ctx, "session:1"); err != nil || len(blocks) != 1 {
		t.Fatalf("ListBlocks: %+v, %v", blocks, err)
	}
	if types, err := cli.BlockTypes(ctx); err != nil || len(types) != 1 {
		t.Fatalf("BlockTypes: %+v, %v", types, err)
	}
	if err := cli.TerminalWrite(ctx, "session:1", "block:1", []byte("echo hi\n")); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}
	if err := cli.TerminalSendKey(ctx, "session:1", "block:1", "ctrl+c"); err != nil {
		t.Fatalf("TerminalSendKey: %v", err)
	}
	if fmtRes, err := cli.TerminalFormat(ctx, "session:1", "block:1", TerminalFormatParams{Format: "plain", Lines: 20}); err != nil || !strings.Contains(fmtRes.Content, "echo hi") {
		t.Fatalf("TerminalFormat: %+v, %v", fmtRes, err)
	}
	if err := cli.TerminalClear(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("TerminalClear: %v", err)
	}
	if err := cli.TerminalReset(ctx, "session:1", "block:1"); err != nil {
		t.Fatalf("TerminalReset: %v", err)
	}
	if err := cli.TerminalResize(ctx, "session:1", "block:1", 100, 30, 8, 16); err != nil {
		t.Fatalf("TerminalResize: %v", err)
	}
	if sz, err := cli.TerminalSize(ctx, "session:1", "block:1"); err != nil || sz.Cols != 80 {
		t.Fatalf("TerminalSize: %+v, %v", sz, err)
	}
	if modes, err := cli.TerminalModes(ctx, "session:1", "block:1"); err != nil || !modes.AltScreen {
		t.Fatalf("TerminalModes: %+v, %v", modes, err)
	}
	if pwd, err := cli.TerminalPwd(ctx, "session:1", "block:1"); err != nil || pwd != "/tmp" {
		t.Fatalf("TerminalPwd: %q, %v", pwd, err)
	}
	if title, err := cli.TerminalTitle(ctx, "session:1", "block:1"); err != nil || title != "zsh" {
		t.Fatalf("TerminalTitle: %q, %v", title, err)
	}
	if ports, err := cli.TerminalPorts(ctx, "session:1", "block:1"); err != nil || len(ports) != 1 {
		t.Fatalf("TerminalPorts: %+v, %v", ports, err)
	}
	if procs, err := cli.TerminalProcess(ctx, "session:1", "block:1"); err != nil || len(procs) != 1 {
		t.Fatalf("TerminalProcess: %+v, %v", procs, err)
	}
	if st, err := cli.TerminalProgramStatus(ctx, "session:1", "block:1"); err != nil || st.State != protocol.ProgramStateWorking {
		t.Fatalf("TerminalProgramStatus: %+v, %v", st, err)
	}
	if recs, err := cli.TerminalResumeRecords(ctx, "session:1", "block:1"); err != nil || len(recs) != 1 {
		t.Fatalf("TerminalResumeRecords: %+v, %v", recs, err)
	}
	if clients, err := cli.ListClients(ctx); err != nil || len(clients) != 1 {
		t.Fatalf("ListClients: %+v, %v", clients, err)
	}
	if _, err := cli.InspectClient(ctx, "client:1"); err != nil {
		t.Fatalf("InspectClient: %v", err)
	}
	if _, err := cli.SetClientLabel(ctx, "client:1", "laptop"); err != nil {
		t.Fatalf("SetClientLabel: %v", err)
	}
	if _, err := cli.ClientAction(ctx, "session:1", "split", nil); err != nil {
		t.Fatalf("ClientAction: %v", err)
	}
	if _, err := cli.ClientPerform(ctx, "client:1", "session:1", "copy", nil); err != nil {
		t.Fatalf("ClientPerform: %v", err)
	}
	if km, err := cli.ClientKeymap(ctx, "session:1"); err != nil || km.ActiveMode != "normal" {
		t.Fatalf("ClientKeymap: %+v, %v", km, err)
	}
	if _, err := cli.UndoClose(ctx, "session:1"); err != nil {
		t.Fatalf("UndoClose: %v", err)
	}
	if _, err := cli.FocusHistoryReverse(ctx, "session:1"); err != nil {
		t.Fatalf("FocusHistoryReverse: %v", err)
	}
	if hosts, err := cli.ListHosts(ctx); err != nil || len(hosts) != 1 {
		t.Fatalf("ListHosts: %+v, %v", hosts, err)
	}
	if _, err := cli.PutHost(ctx, protocol.HostConfig{HostID: "host:1", Name: "dev"}); err != nil {
		t.Fatalf("PutHost: %v", err)
	}
	if err := cli.RemoveHost(ctx, "host:1"); err != nil {
		t.Fatalf("RemoveHost: %v", err)
	}
	if err := cli.ServerStop(ctx); err != nil {
		t.Fatalf("ServerStop: %v", err)
	}
	if err := cli.ConfigReload(ctx); err != nil {
		t.Fatalf("ConfigReload: %v", err)
	}
	if docs, err := cli.APIList(ctx); err != nil || len(docs) != 1 {
		t.Fatalf("APIList: %+v, %v", docs, err)
	}
	if doc, err := cli.APIDescribe(ctx, MethodWhoAmI); err != nil || doc.Name != MethodWhoAmI {
		t.Fatalf("APIDescribe: %+v, %v", doc, err)
	}
}
