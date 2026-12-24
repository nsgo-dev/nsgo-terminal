package server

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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Options configures a Weft Server daemon instance.
type Options struct {
	SocketPath string
	TCPAddr         string
	WSAddr          string
	TLSCert         string
	TLSKey          string
	Token           string
	ConfigPath      string
	StateDir        string
	RestoreSessions bool
	ExitEmpty       bool
	Version    string
	Commit     string
	BuiltAt    string
}

// Server is the persistent multi-transport Weft terminal multiplexer daemon.
type Server struct {
	opts      Options
	stateDir  string
	startedAt time.Time
	cfgMgr    *config.Manager

	ctx          context.Context
	cancel       context.CancelFunc
	startOnce    sync.Once
	shutdownOnce sync.Once
	doneCh       chan struct{}
	wg           sync.WaitGroup

	unixLn  net.Listener
	tcpLn   net.Listener
	wsLn    net.Listener
	httpSrv *http.Server

	socketPath string
	tcpAddr    string
	wsAddr     string
	ownsSocket bool

	eventSeq atomic.Uint64

	pairing *pairingManager

	mu              sync.RWMutex
	running         bool
	sessions        map[string]*sessionState
	sessionOrder    []string
	blocks          map[string]*blockEntry
	clients         map[string]*clientConn
	deviceDataConns map[string]map[io.Closer]struct{}
	hosts           map[string]protocol.HostConfig
	tickets         map[string]*streamTicket
	tunnels         map[string]*tunnelListener
	pendingReplies  map[string]*pendingClientReply
	agentInbox      map[string][]protocol.AgentMessage
	agentMsgSeq     uint64
}

// New constructs a Weft Server with the provided options. Call Start or Serve to listen.
func New(opts Options) (*Server, error) {
	if opts.Version == "" {
		opts.Version = "dev"
	}

	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" && opts.SocketPath != "" {
		stateDir = filepath.Dir(opts.SocketPath)
	}

	cfgMgr := config.NewManager(opts.ConfigPath)
	if _, err := cfgMgr.Reload(); err != nil {
		// Fall back to default built-in config if user config fails to parse at startup,
		// so the server remains reachable for `config check` / `config reload`.
		cfgMgr, _, _ = config.LoadString("", opts.ConfigPath)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		opts:            opts,
		stateDir:        stateDir,
		cfgMgr:          cfgMgr,
		pairing:         newPairingManager(stateDir),
		ctx:             ctx,
		cancel:          cancel,
		doneCh:          make(chan struct{}),
		sessions:        make(map[string]*sessionState),
		blocks:          make(map[string]*blockEntry),
		clients:         make(map[string]*clientConn),
		deviceDataConns: make(map[string]map[io.Closer]struct{}),
		hosts:           make(map[string]protocol.HostConfig),
		tickets:         make(map[string]*streamTicket),
		tunnels:         make(map[string]*tunnelListener),
		pendingReplies:  make(map[string]*pendingClientReply),
		agentInbox:      make(map[string][]protocol.AgentMessage),
	}
	s.loadHosts()
	if opts.RestoreSessions {
		s.restoreWorkspaceSnapshot()
	}
	return s, nil
}

// Start binds all configured listeners (Unix, TCP, WebSocket) and launches accept loops.
// It returns immediately once listeners are ready.
func (s *Server) Start(ctx context.Context) error {
	var startErr error
	s.startOnce.Do(func() {
		s.startedAt = time.Now().UTC()

		if s.opts.SocketPath != "" {
			ln, err := listenUnixSafe(s.opts.SocketPath)
			if err != nil {
				startErr = err
				return
			}
			s.unixLn = ln
			s.socketPath = s.opts.SocketPath
			s.ownsSocket = true
		}

		if s.opts.TCPAddr != "" {
			ln, err := net.Listen("tcp", s.opts.TCPAddr)
			if err != nil {
				s.closeListeners()
				startErr = fmt.Errorf("listen tcp %s: %w", s.opts.TCPAddr, err)
				return
			}
			s.tcpLn = ln
			s.tcpAddr = ln.Addr().String()
		}

		if s.opts.WSAddr != "" {
			ln, err := net.Listen("tcp", s.opts.WSAddr)
			if err != nil {
				s.closeListeners()
				startErr = fmt.Errorf("listen ws %s: %w", s.opts.WSAddr, err)
				return
			}
			s.wsLn = ln
			s.wsAddr = ln.Addr().String()
			s.httpSrv = &http.Server{
				Handler:           s.httpHandler(),
				ReadHeaderTimeout: 10 * time.Second,
			}
		}

		s.mu.Lock()
		s.running = true
		s.mu.Unlock()

		if s.unixLn != nil {
			s.wg.Add(1)
			go s.acceptLoop(s.unixLn, "unix")
		}
		if s.tcpLn != nil {
			s.wg.Add(1)
			go s.acceptLoop(s.tcpLn, "tcp")
		}
		if s.wsLn != nil && s.httpSrv != nil {
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				if s.opts.TLSCert != "" && s.opts.TLSKey != "" {
					_ = s.httpSrv.ServeTLS(s.wsLn, s.opts.TLSCert, s.opts.TLSKey)
					return
				}
				_ = s.httpSrv.Serve(s.wsLn)
			}()
		}

		// Background ticket expiration sweeper.
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-ticker.C:
					s.gcExpiredTickets()
					if s.pairing != nil && s.pairing.gcExpired() {
						s.publishEvent(protocol.Event{Type: protocol.EventPairingClosed})
					}
				}
			}
		}()

		if ctx != nil {
			go func() {
				select {
				case <-ctx.Done():
					_ = s.Shutdown(context.Background())
				case <-s.doneCh:
				}
			}()
		}
	})
	return startErr
}

// Serve starts the server and blocks until shutdown completes.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Start(ctx); err != nil {
		return err
	}
	<-s.doneCh
	return nil
}

// Shutdown gracefully stops listeners, active streams, tunnels, and terminal blocks.
func (s *Server) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() {
		if s.opts.RestoreSessions {
			s.saveWorkspaceSnapshot()
		}
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()

		s.cancel()

		if s.httpSrv != nil {
			shCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.httpSrv.Shutdown(shCtx)
			cancel()
		}
		s.closeListeners()

		// Snapshot and close all tunnels, tickets, blocks, and client channels.
		s.mu.Lock()
		tunnels := make([]*tunnelListener, 0, len(s.tunnels))
		for id, tl := range s.tunnels {
			tunnels = append(tunnels, tl)
			delete(s.tunnels, id)
		}
		tickets := make([]*streamTicket, 0, len(s.tickets))
		for id, t := range s.tickets {
			tickets = append(tickets, t)
			delete(s.tickets, id)
		}
		blocks := make([]*blockEntry, 0, len(s.blocks))
		for id, b := range s.blocks {
			blocks = append(blocks, b)
			delete(s.blocks, id)
		}
		s.mu.Unlock()

		for _, tl := range tunnels {
			_ = tl.ln.Close()
		}
		for _, t := range tickets {
			if t.netConn != nil {
				_ = t.netConn.Close()
			}
		}
		for _, b := range blocks {
			if b.runtime != nil {
				_ = b.runtime.Close()
			}
		}

		waitDone := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(waitDone)
		}()

		if ctx == nil {
			ctx = context.Background()
		}
		select {
		case <-waitDone:
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}

		if s.cfgMgr != nil {
			s.cfgMgr.Close()
		}
		if s.ownsSocket && s.socketPath != "" {
			_ = os.Remove(s.socketPath)
		}
		close(s.doneCh)
	})
	return nil
}

func (s *Server) closeListeners() {
	if s.unixLn != nil {
		_ = s.unixLn.Close()
	}
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
	}
	if s.wsLn != nil {
		_ = s.wsLn.Close()
	}
}

func (s *Server) SocketPath() string { return s.socketPath }
func (s *Server) TCPAddr() string    { return s.tcpAddr }
func (s *Server) WSAddr() string     { return s.wsAddr }

func (s *Server) serverVersion() protocol.ServerVersion {
	return protocol.ServerVersion{
		Version:   s.opts.Version,
		Commit:    s.opts.Commit,
		BuildDate: s.opts.BuiltAt,
		Protocol:  "weft.v1",
		GoVersion: runtime.Version(),
	}
}

// Status returns a live runtime snapshot of server listeners and resource counts.
func (s *Server) Status() protocol.ServerStatus {
	s.mu.RLock()
	running := s.running
	sessCount := len(s.sessions)
	blkCount := len(s.blocks)
	clientCount := len(s.clients)
	s.mu.RUnlock()

	var addrs []string
	if s.socketPath != "" {
		addrs = append(addrs, "unix://"+s.socketPath)
	}
	if s.tcpAddr != "" {
		addrs = append(addrs, "tcp://"+s.tcpAddr)
	}
	if s.wsAddr != "" {
		addrs = append(addrs, "ws://"+s.wsAddr)
	}

	var uptime int64
	if !s.startedAt.IsZero() {
		uptime = int64(time.Since(s.startedAt).Seconds())
		if uptime < 0 {
			uptime = 0
		}
	}
	return protocol.ServerStatus{
		Running:       running,
		PID:           os.Getpid(),
		SocketPath:    s.socketPath,
		ListenAddrs:   addrs,
		StartedAt:     s.startedAt,
		UptimeSeconds: uptime,
		SessionCount:  sessCount,
		ClientCount:   clientCount,
		BlockCount:    blkCount,
		Version:       s.serverVersion(),
	}
}

// ServeStdio serves a single Weft control or data stream over r and w (used for ssh:// stdio).
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	if ctx == nil {
		ctx = s.ctx
	}
	rwc := &stdioRWC{r: r, w: w}
	s.handleRawStream(ctx, rwc, "stdio", "stdio")
	return nil
}

type stdioRWC struct {
	r io.Reader
	w io.Writer
}

func (s *stdioRWC) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *stdioRWC) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *stdioRWC) Close() error                { return nil }

// --- Listener Setup & Accept Loop ---

func listenUnixSafe(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create socket dir: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		// Check if another active server is already listening on this socket.
		conn, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("unix socket %q is already in use", path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("remove stale socket %q: %w", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen unix %q: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	return ln, nil
}

func (s *Server) acceptLoop(ln net.Listener, transport string) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			remote := ""
			if c.RemoteAddr() != nil {
				remote = c.RemoteAddr().String()
			}
			s.handleRawStream(s.ctx, c, transport, remote)
		}(conn)
	}
}

// --- Raw Stream Connection Sniffing (Control NDJSON vs Data Handshake) ---

func (s *Server) handleRawStream(ctx context.Context, rwc io.ReadWriteCloser, transport, remoteAddr string) {
	br := bufio.NewReaderSize(rwc, 64*1024)

	// Read the first non-empty JSON line to distinguish data_connect handshakes from control RPC.
	line, err := readFirstJSONLine(br)
	if err != nil {
		return
	}

	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		return
	}

	if probe.Type == client.DataHandshakeType {
		var hs client.DataHandshake
		if err := json.Unmarshal(line, &hs); err != nil {
			return
		}
		dc := newBufferedDataConn(br, rwc)
		var deviceID string
		if transport == "tcp" {
			tok := strings.TrimSpace(hs.Token)
			if tok != "" {
				var ok bool
				deviceID, ok = s.validateAuthToken(tok)
				if !ok {
					_ = dc.WriteFrame(protocol.FrameError, []byte("invalid authentication token"))
					_ = dc.Close()
					return
				}
			} else if s.opts.Token != "" || !isLoopbackRemoteAddr(remoteAddr) {
				_ = dc.WriteFrame(protocol.FrameError, []byte("invalid authentication token"))
				_ = dc.Close()
				return
			}
		}
		untrack := s.trackDeviceDataConn(deviceID, dc)
		defer untrack()
		s.handleDataStream(ctx, dc, hs.Ticket, hs.Protocol)
		return
	}

	var firstMsg protocol.Message
	if err := json.Unmarshal(line, &firstMsg); err != nil {
		return
	}

	s.serveControlStream(ctx, &firstMsg, func() (*protocol.Message, error) {
		return protocol.ReadMessage(br)
	}, func(m *protocol.Message) error {
		return protocol.WriteMessage(rwc, m)
	}, func() {
		_ = rwc.Close()
	}, transport, remoteAddr, "")
}

func readFirstJSONLine(r *bufio.Reader) ([]byte, error) {
	for {
		var line []byte
		for {
			part, isPrefix, err := r.ReadLine()
			if err != nil {
				if errors.Is(err, io.EOF) && len(line) > 0 {
					break
				}
				return nil, err
			}
			if len(line)+len(part) > protocol.MaxMessageSize {
				return nil, protocol.ErrMessageTooLarge
			}
			line = append(line, part...)
			if !isPrefix {
				break
			}
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			return line, nil
		}
	}
}

// bufferedDataConn preserves unread bytes already in br after reading the handshake line.
type bufferedDataConn struct {
	br        *bufio.Reader
	rwc       io.ReadWriteCloser
	readMu    sync.Mutex
	writeMu   sync.Mutex
	closeOnce sync.Once
}

func newBufferedDataConn(br *bufio.Reader, rwc io.ReadWriteCloser) client.DataConn {
	return &bufferedDataConn{br: br, rwc: rwc}
}

func (d *bufferedDataConn) WriteFrame(typ byte, payload []byte) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	return protocol.WriteFrame(d.rwc, typ, payload)
}

func (d *bufferedDataConn) ReadFrame() (byte, []byte, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	return protocol.ReadFrame(d.br)
}

func (d *bufferedDataConn) Close() error {
	var err error
	d.closeOnce.Do(func() {
		err = d.rwc.Close()
	})
	return err
}

// --- HTTP / WebSocket Server ---

func (s *Server) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(client.WSPathRPC, s.handleWSRPC)
	mux.HandleFunc(client.WSPathData, s.handleWSData)
	mux.HandleFunc("/pair/request", s.handlePairRequest)
	mux.HandleFunc("/pair/poll", s.handlePairPoll)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Status())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func extractHTTPAuthToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if strings.HasPrefix(auth, "Bearer ") {
			return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (s *Server) checkHTTPAuth(r *http.Request) (string, bool) {
	tok := extractHTTPAuthToken(r)
	if tok != "" {
		return s.validateAuthToken(tok)
	}
	if s.opts.Token == "" && isLoopbackRemoteAddr(r.RemoteAddr) {
		return "", true
	}
	return "", false
}

func (s *Server) handleWSRPC(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := s.checkHTTPAuth(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer wsConn.Close(websocket.StatusNormalClosure, "")
	wsConn.SetReadLimit(protocol.MaxMessageSize)

	tr := client.NewWebSocketControlTransport(wsConn)
	defer tr.Close()

	s.serveControlStream(s.ctx, nil, func() (*protocol.Message, error) {
		return tr.RecvMessage(s.ctx)
	}, func(m *protocol.Message) error {
		return tr.SendMessage(s.ctx, m)
	}, func() {
		_ = tr.Close()
	}, "ws", r.RemoteAddr, deviceID)
}

func (s *Server) handleWSData(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := s.checkHTTPAuth(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ticket := r.URL.Query().Get("ticket")
	proto := r.URL.Query().Get("protocol")
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer wsConn.Close(websocket.StatusNormalClosure, "")
	dc := client.NewWebSocketDataConn(wsConn)
	defer dc.Close()

	untrack := s.trackDeviceDataConn(deviceID, dc)
	defer untrack()

	s.handleDataStream(s.ctx, dc, ticket, proto)
}

// --- Control Session Loop ---

func (s *Server) serveControlStream(
	ctx context.Context,
	firstMsg *protocol.Message,
	recv func() (*protocol.Message, error),
	send func(*protocol.Message) error,
	closeConn func(),
	transport, remoteAddr, deviceID string,
) {
	now := time.Now().UTC()
	var matcher *config.Matcher
	if snap := s.cfgMgr.Snapshot(); snap != nil {
		matcher = snap.NewMatcher()
	}

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()

	principal := &protocol.Principal{ID: "local", Name: "local", Kind: "user"}
	if deviceID != "" {
		devName := deviceID
		if s.pairing != nil {
			if n := s.pairing.deviceName(deviceID); n != "" {
				devName = n
			}
		}
		principal = &protocol.Principal{ID: deviceID, Name: devName, Kind: "device"}
	}

	cc := &clientConn{
		id:               protocol.NewClientID(),
		deviceID:         deviceID,
		attachedSessions: make(map[string]bool),
		principal:        principal,
		transport:        transport,
		remoteAddr:       remoteAddr,
		connectedAt:      now,
		lastSeenAt:       now,
		authed:           transport != "tcp" || (s.opts.Token == "" && isLoopbackRemoteAddr(remoteAddr)),
		sendCh:           make(chan *protocol.Message, 256),
		matcher:          matcher,
		cancel:           cancelConn,
	}

	s.mu.Lock()
	s.clients[cc.id] = cc
	s.mu.Unlock()

	// Close underlying connection when server shuts down so blocked Read unblocks immediately.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-connCtx.Done():
			closeConn()
		case <-stopWatch:
		}
	}()

	// Dedicated writer goroutine serializes all responses & pushed events.
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for {
			select {
			case <-connCtx.Done():
				return
			case msg, ok := <-cc.sendCh:
				if !ok {
					return
				}
				if err := send(msg); err != nil {
					cancelConn()
					return
				}
			}
		}
	}()

	defer func() {
		close(stopWatch)
		cancelConn()
		closeConn()
		<-writeDone

		s.mu.Lock()
		delete(s.clients, cc.id)
		var owned []*TerminalBlock
		for _, blk := range s.blocks {
			if tb, ok := blk.runtime.(*TerminalBlock); ok && tb.Owner() == cc.id {
				owned = append(owned, tb)
			}
		}
		s.mu.Unlock()
		for _, tb := range owned {
			tb.SetOwner("")
		}
		s.closeClientTunnels(cc.id)
	}()

	handleMsg := func(msg *protocol.Message) {
		if msg == nil {
			return
		}
		s.mu.Lock()
		cc.lastSeenAt = time.Now().UTC()
		s.mu.Unlock()

		switch msg.Type {
		case protocol.MessageTypeResponse:
			s.deliverClientReply(msg.ID, clientReplyPayload{
				result: msg.Result,
				err:    msg.Error,
			})
		case protocol.MessageTypeRequest:
			res, err := s.dispatchRPC(connCtx, cc, msg)
			var resp *protocol.Message
			if err != nil {
				resp = protocol.NewErrorResponse(msg.ID, toRPCError(err))
			} else {
				var buildErr error
				resp, buildErr = protocol.NewResponse(msg.ID, res)
				if buildErr != nil {
					resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeInternal, buildErr.Error(), nil))
				}
			}
			select {
			case cc.sendCh <- resp:
			case <-connCtx.Done():
			}
		}
	}

	if firstMsg != nil {
		handleMsg(firstMsg)
	}

	for {
		msg, err := recv()
		if err != nil {
			return
		}
		handleMsg(msg)
	}
}

// --- Data Stream Dispatcher ---

func (s *Server) handleDataStream(ctx context.Context, dc client.DataConn, ticketID, proto string) {
	defer dc.Close()

	t, err := s.consumeTicket(ticketID, proto)
	if err != nil {
		_ = dc.WriteFrame(protocol.FrameError, []byte(err.Error()))
		return
	}

	switch t.kind {
	case ticketKindMirror:
		s.mu.RLock()
		blk, ok := s.blocks[t.blockID]
		s.mu.RUnlock()
		if !ok || blk.runtime == nil {
			_ = dc.WriteFrame(protocol.FrameError, []byte("block not found"))
			return
		}
		tb, ok := blk.runtime.(*TerminalBlock)
		if !ok {
			_ = dc.WriteFrame(protocol.FrameError, []byte("block is not a terminal"))
			return
		}
		_ = tb.ServeMirror(ctx, dc, t.clientID)

	case ticketKindDownload:
		_ = serveFSDownload(dc, t.fsPath, t.fsRec)

	case ticketKindUpload:
		_ = serveFSUpload(dc, t.fsPath, t.fsRec)

	case ticketKindTunnel:
		if t.netConn == nil {
			_ = dc.WriteFrame(protocol.FrameError, []byte("tunnel target unavailable"))
			return
		}
		_ = serveTunnelBridge(dc, t.netConn)
	}
}
