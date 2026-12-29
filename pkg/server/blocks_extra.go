package server

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

func builtinBlockCreators() []protocol.BlockCreatorInfo {
	return []protocol.BlockCreatorInfo{
		{
			Name:        CreatorTerminal,
			Flavor:      "terminal",
			Description: "Interactive PTY terminal block backed by libghostty-vt",
			BuiltIn:     true,
		},
		{
			Name:        CreatorFS,
			Flavor:      "fs",
			Description: "Filesystem browsing and tar streaming transfer block",
			BuiltIn:     true,
		},
		{
			Name:        CreatorFSFull,
			Flavor:      "fs",
			Description: "Filesystem browsing and tar streaming transfer block (canonical alias)",
			BuiltIn:     true,
		},
		{
			Name:        CreatorTunnel,
			Flavor:      "tunnel",
			Description: "TCP and Unix socket port-forwarding tunnel block",
			BuiltIn:     true,
		},
		{
			Name:        CreatorOnboarding,
			Flavor:      "onboarding",
			Description: "Interactive onboarding workflow state block",
			BuiltIn:     true,
		},
		{
			Name:        CreatorOnboard2,
			Flavor:      "onboarding",
			Description: "Interactive onboarding workflow state block (canonical alias)",
			BuiltIn:     true,
		},
		{
			Name:        CreatorBrowser,
			Flavor:      "browser",
			Description: "Built-in native WebView browser pane for localhost previews and docs",
			BuiltIn:     true,
		},
		{
			Name:        CreatorMarkdown,
			Flavor:      "markdown",
			Description: "Built-in live Markdown document preview pane",
			BuiltIn:     true,
		},
		{
			Name:        CreatorDiff,
			Flavor:      "diff",
			Description: "Built-in Git diff / patch viewer pane",
			BuiltIn:     true,
		},
		{
			Name:        CreatorFile,
			Flavor:      "file",
			Description: "Built-in read-only file and source viewer pane",
			BuiltIn:     true,
		},
	}
}

// --- FS Block ---

type FSBlock struct {
	rootDir string
}

func NewFSBlock(rootDir string) *FSBlock {
	dir := strings.TrimSpace(rootDir)
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = home
		}
	}
	return &FSBlock{rootDir: dir}
}

func (b *FSBlock) Flavor() string      { return "fs" }
func (b *FSBlock) CreatorName() string { return CreatorFSFull }

func (b *FSBlock) FillView(view *protocol.BlockView) {
	view.CreatorName = CreatorFSFull
	view.Flavor = "fs"
	view.Pwd = b.rootDir
}

func (b *FSBlock) HandleMethod(_ context.Context, srv *Server, _ string, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.fs.")
	m = strings.TrimPrefix(m, "fs.")
	switch m {
	case "list_dir":
		p := resolveBlockPath(stringArg(params, "path"), b.rootDir)
		return listDirResult(p)
	case "download_begin":
		p := resolveBlockPath(stringArg(params, "path"), b.rootDir)
		return srv.beginFSDownload(p, boolArg(params, "recursive"))
	case "upload_begin":
		p := resolveBlockPath(stringArg(params, "path"), b.rootDir)
		return srv.beginFSUpload(p, boolArg(params, "recursive"))
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown fs method %q", method), nil)
	}
}

func (b *FSBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *FSBlock) Close() error { return nil }

type dirEntryInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

func listDirResult(path string) (any, error) {
	if path == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing path", nil)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, err.Error(), nil)
		}
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	out := make([]dirEntryInfo, 0, len(entries))
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, dirEntryInfo{
			Name:    e.Name(),
			Path:    filepath.Join(path, e.Name()),
			IsDir:   e.IsDir(),
			Size:    fi.Size(),
			Mode:    fi.Mode().String(),
			ModTime: fi.ModTime().UTC(),
		})
	}
	return map[string]any{"path": path, "entries": out}, nil
}

func (s *Server) beginFSDownload(rawPath string, recursive bool) (any, error) {
	p := resolveBlockPath(rawPath, "")
	if p == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "path is required", nil)
	}
	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, err.Error(), nil)
		}
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	if info.IsDir() && !recursive {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("%q is a directory (set recursive=true)", p), nil)
	}

	ticket := s.registerTicket(&streamTicket{
		protocol: protocol.ProtocolDataBytesV1,
		kind:     ticketKindDownload,
		fsPath:   p,
		fsRec:    recursive,
	})
	return map[string]any{"ticket": ticket, "protocol": protocol.ProtocolDataBytesV1}, nil
}

func (s *Server) beginFSUpload(rawPath string, recursive bool) (any, error) {
	p := resolveBlockPath(rawPath, "")
	if p == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "path is required", nil)
	}
	ticket := s.registerTicket(&streamTicket{
		protocol: protocol.ProtocolDataBytesV1,
		kind:     ticketKindUpload,
		fsPath:   p,
		fsRec:    recursive,
	})
	return map[string]any{"ticket": ticket, "protocol": protocol.ProtocolDataBytesV1}, nil
}

func serveFSDownload(conn client.DataConn, srcPath string, recursive bool) error {
	bs := client.NewByteStream(conn)
	defer bs.Close()

	info, err := os.Stat(srcPath)
	if err != nil {
		_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
		return err
	}
	if info.IsDir() && !recursive {
		msg := fmt.Sprintf("%q is a directory (recursive required)", srcPath)
		_ = conn.WriteFrame(protocol.FrameError, []byte(msg))
		return errors.New(msg)
	}

	tw := tar.NewWriter(bs)
	writeEntry := func(diskPath, tarName string, fi os.FileInfo) error {
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(tarName)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if fi.IsDir() {
			return nil
		}
		f, err := os.Open(diskPath)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		_ = f.Close()
		return copyErr
	}

	if !info.IsDir() {
		if err := writeEntry(srcPath, filepath.Base(srcPath), info); err != nil {
			_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
			return err
		}
	} else {
		base := filepath.Clean(srcPath)
		walkErr := filepath.Walk(base, func(p string, fi os.FileInfo, wErr error) error {
			if wErr != nil {
				return wErr
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			if rel == "." {
				return nil
			}
			if !fi.Mode().IsRegular() && !fi.IsDir() {
				return nil
			}
			return writeEntry(p, rel, fi)
		})
		if walkErr != nil {
			_ = conn.WriteFrame(protocol.FrameError, []byte(walkErr.Error()))
			return walkErr
		}
	}

	if err := tw.Close(); err != nil {
		_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
		return err
	}
	return bs.SendEOF()
}

func serveFSUpload(conn client.DataConn, dstPath string, recursive bool) error {
	bs := client.NewByteStream(conn)
	defer bs.Close()

	dstInfo, statErr := os.Stat(dstPath)
	dstIsDir := statErr == nil && dstInfo.IsDir()
	cleanDst := filepath.Clean(dstPath)

	tr := tar.NewReader(bs)
	files := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
			return err
		}

		cleanName := filepath.Clean(filepath.FromSlash(hdr.Name))
		if cleanName == "." || cleanName == "" {
			continue
		}
		if filepath.IsAbs(cleanName) || strings.HasPrefix(cleanName, "..") {
			msg := fmt.Sprintf("unsafe tar path %q", hdr.Name)
			_ = conn.WriteFrame(protocol.FrameError, []byte(msg))
			return errors.New(msg)
		}

		var outPath string
		if !recursive && !dstIsDir && (hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA) && files == 0 && !strings.Contains(cleanName, string(filepath.Separator)) {
			outPath = cleanDst
		} else {
			outPath = filepath.Join(cleanDst, cleanName)
			rel, relErr := filepath.Rel(cleanDst, outPath)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				msg := fmt.Sprintf("unsafe tar destination %q", hdr.Name)
				_ = conn.WriteFrame(protocol.FrameError, []byte(msg))
				return errors.New(msg)
			}
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(outPath, os.FileMode(hdr.Mode)&0o777|0o700); err != nil {
				_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				_ = conn.WriteFrame(protocol.FrameError, []byte(err.Error()))
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				_ = conn.WriteFrame(protocol.FrameError, []byte(copyErr.Error()))
				return copyErr
			}
			if closeErr != nil {
				_ = conn.WriteFrame(protocol.FrameError, []byte(closeErr.Error()))
				return closeErr
			}
			files++
		}
	}

	// Drain the client's trailing FrameEOF so the server does not close the
	// socket while the client is still writing FrameEOF after tar.Writer.Close().
	_, _ = io.Copy(io.Discard, bs)

	_ = conn.WriteFrame(protocol.FrameOK, nil)
	return bs.SendEOF()
}

// --- Tunnel Block & Server Port Forwarding ---

type TunnelBlock struct{}

func NewTunnelBlock() *TunnelBlock { return &TunnelBlock{} }

func (b *TunnelBlock) Flavor() string      { return "tunnel" }
func (b *TunnelBlock) CreatorName() string { return CreatorTunnel }

func (b *TunnelBlock) FillView(view *protocol.BlockView) {
	view.CreatorName = CreatorTunnel
	view.Flavor = "tunnel"
}

func (b *TunnelBlock) HandleMethod(_ context.Context, srv *Server, clientID, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.tunnel.")
	m = strings.TrimPrefix(m, "tunnel.")
	switch m {
	case "dial":
		return srv.handleTunnelDial(stringArg(params, "network"), stringArg(params, "address"))
	case "listen":
		return srv.handleTunnelListen(clientID, stringArg(params, "network"), stringArg(params, "address"))
	case "info":
		return srv.handleTunnelInfo(), nil
	case "close":
		return srv.handleTunnelClose(stringArg(params, "listener_id"))
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown tunnel method %q", method), nil)
	}
}

func (b *TunnelBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *TunnelBlock) Close() error { return nil }

func (s *Server) handleTunnelDial(network, address string) (any, error) {
	network = strings.TrimSpace(network)
	if network == "" {
		network = "tcp"
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "tunnel dial requires address", nil)
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(s.ctx, network, address)
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, fmt.Sprintf("dial %s %s: %v", network, address, err), nil)
	}

	ticket := s.registerTicket(&streamTicket{
		protocol: protocol.ProtocolDataBytesV1,
		kind:     ticketKindTunnel,
		netConn:  conn,
	})
	return map[string]any{
		"ticket":   ticket,
		"protocol": protocol.ProtocolDataBytesV1,
		"network":  network,
		"address":  address,
	}, nil
}

func (s *Server) handleTunnelListen(clientID, network, address string) (any, error) {
	network = strings.TrimSpace(network)
	if network == "" {
		network = "tcp"
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "tunnel listen requires address", nil)
	}
	if network == "unix" {
		_ = os.Remove(address)
	}

	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, fmt.Sprintf("listen %s %s: %v", network, address, err), nil)
	}

	listenerID := protocol.NewTicket()
	tl := &tunnelListener{
		id:        listenerID,
		clientID:  clientID,
		network:   network,
		address:   ln.Addr().String(),
		ln:        ln,
		createdAt: time.Now().UTC(),
	}

	s.mu.Lock()
	s.tunnels[listenerID] = tl
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			_ = ln.Close()
			s.mu.Lock()
			delete(s.tunnels, listenerID)
			s.mu.Unlock()
		}()

		for {
			accepted, err := ln.Accept()
			if err != nil {
				return
			}
			ticket := s.registerTicket(&streamTicket{
				protocol: protocol.ProtocolDataBytesV1,
				kind:     ticketKindTunnel,
				netConn:  accepted,
			})
			raw, _ := segjson.Marshal(map[string]any{
				"listener_id": listenerID,
				"ticket":      ticket,
				"remote_addr": accepted.RemoteAddr().String(),
			})
			s.publishEvent(protocol.Event{
				Type:     "weft.tunnel.accept",
				ClientID: clientID,
				Data:     raw,
			})
		}
	}()

	return map[string]any{
		"listener_id": listenerID,
		"network":     network,
		"address":     tl.address,
	}, nil
}

func (s *Server) handleTunnelInfo() any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]map[string]any, 0, len(s.tunnels))
	for _, tl := range s.tunnels {
		list = append(list, map[string]any{
			"listener_id": tl.id,
			"client_id":   tl.clientID,
			"network":     tl.network,
			"address":     tl.address,
			"created_at":  tl.createdAt,
		})
	}
	return map[string]any{"listeners": list}
}

func (s *Server) handleTunnelClose(listenerID string) (any, error) {
	s.mu.Lock()
	tl, ok := s.tunnels[listenerID]
	if ok {
		delete(s.tunnels, listenerID)
	}
	s.mu.Unlock()
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("tunnel listener %q not found", listenerID), nil)
	}
	_ = tl.ln.Close()
	return map[string]any{"closed": listenerID}, nil
}

func (s *Server) closeClientTunnels(clientID string) {
	if clientID == "" {
		return
	}
	s.mu.Lock()
	var toClose []*tunnelListener
	for id, tl := range s.tunnels {
		if tl.clientID == clientID {
			toClose = append(toClose, tl)
			delete(s.tunnels, id)
		}
	}
	s.mu.Unlock()
	for _, tl := range toClose {
		_ = tl.ln.Close()
	}
}

func serveTunnelBridge(dc client.DataConn, target net.Conn) error {
	bs := client.NewByteStream(dc)
	defer bs.Close()
	defer target.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(bs, target)
		_ = bs.SendEOF()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(target, bs)
		if tc, ok := target.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	return nil
}

// --- Onboarding Block ---

type OnboardingBlock struct {
	mu        sync.RWMutex
	step      string
	completed bool
	data      map[string]any
}

func NewOnboardingBlock(initialStep string) *OnboardingBlock {
	if initialStep == "" {
		initialStep = "welcome"
	}
	return &OnboardingBlock{
		step: initialStep,
		data: make(map[string]any),
	}
}

func (b *OnboardingBlock) Flavor() string      { return "onboarding" }
func (b *OnboardingBlock) CreatorName() string { return CreatorOnboard2 }

func (b *OnboardingBlock) FillView(view *protocol.BlockView) {
	b.mu.RLock()
	step := b.step
	b.mu.RUnlock()
	view.CreatorName = CreatorOnboard2
	view.Flavor = "onboarding"
	view.Title = "Onboarding: " + step
}

func (b *OnboardingBlock) HandleMethod(_ context.Context, _ *Server, _, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.onboarding.")
	m = strings.TrimPrefix(m, "onboarding.")
	switch m {
	case "state":
		b.mu.RLock()
		defer b.mu.RUnlock()
		return map[string]any{
			"step":      b.step,
			"completed": b.completed,
			"data":      b.data,
		}, nil
	case "set_step":
		step := stringArg(params, "step")
		if step == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing step", nil)
		}
		b.mu.Lock()
		b.step = step
		if v, ok := params["completed"]; ok {
			if bv, ok := v.(bool); ok {
				b.completed = bv
			}
		}
		if step == "done" || step == "complete" || step == "completed" {
			b.completed = true
		}
		if d := mapArg(params, "data"); d != nil {
			for k, v := range d {
				b.data[k] = v
			}
		}
		res := map[string]any{
			"step":      b.step,
			"completed": b.completed,
			"data":      b.data,
		}
		b.mu.Unlock()
		return res, nil
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown onboarding method %q", method), nil)
	}
}

func (b *OnboardingBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *OnboardingBlock) Close() error { return nil }

// --- Browser Block ---

type BrowserBlock struct {
	mu  sync.RWMutex
	url string
}

func NewBrowserBlock(url string) *BrowserBlock {
	u := strings.TrimSpace(url)
	if u == "" {
		u = "http://127.0.0.1:3000"
	}
	return &BrowserBlock{url: u}
}

func (b *BrowserBlock) Flavor() string      { return "browser" }
func (b *BrowserBlock) CreatorName() string { return CreatorBrowser }

func (b *BrowserBlock) FillView(view *protocol.BlockView) {
	b.mu.RLock()
	u := b.url
	b.mu.RUnlock()
	view.CreatorName = CreatorBrowser
	view.Flavor = "browser"
	view.URL = u
	view.Title = u
}

func (b *BrowserBlock) HandleMethod(_ context.Context, _ *Server, _, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.browser.")
	m = strings.TrimPrefix(m, "browser.")
	switch m {
	case "navigate", "goto", "open":
		u := strings.TrimSpace(stringArg(params, "url"))
		if u == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing url", nil)
		}
		b.mu.Lock()
		b.url = u
		b.mu.Unlock()
		return map[string]any{"url": u}, nil
	case "url", "get_url":
		b.mu.RLock()
		u := b.url
		b.mu.RUnlock()
		return map[string]any{"url": u}, nil
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown browser method %q", method), nil)
	}
}

func (b *BrowserBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *BrowserBlock) Close() error { return nil }

// --- Markdown & File Viewer Block ---

type DocumentBlock struct {
	mu       sync.RWMutex
	flavor   string
	creator  string
	filePath string
}

func NewMarkdownBlock(path string) *DocumentBlock {
	return &DocumentBlock{flavor: "markdown", creator: CreatorMarkdown, filePath: strings.TrimSpace(path)}
}

func NewFileBlock(path string) *DocumentBlock {
	return &DocumentBlock{flavor: "file", creator: CreatorFile, filePath: strings.TrimSpace(path)}
}

func (b *DocumentBlock) Flavor() string      { return b.flavor }
func (b *DocumentBlock) CreatorName() string { return b.creator }

func (b *DocumentBlock) FillView(view *protocol.BlockView) {
	b.mu.RLock()
	p := b.filePath
	b.mu.RUnlock()
	view.CreatorName = b.creator
	view.Flavor = b.flavor
	view.FilePath = p
	if p != "" {
		view.Title = filepath.Base(p)
		view.Pwd = filepath.Dir(p)
	}
}

func (b *DocumentBlock) HandleMethod(_ context.Context, _ *Server, _, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.markdown.")
	m = strings.TrimPrefix(m, "weft.file.")
	switch m {
	case "read", "content":
		b.mu.RLock()
		p := b.filePath
		b.mu.RUnlock()
		if p == "" {
			return map[string]any{"path": "", "content": ""}, nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, err.Error(), nil)
		}
		if len(raw) > 512*1024 {
			raw = raw[:512*1024]
		}
		return map[string]any{"path": p, "content": string(raw)}, nil
	case "open":
		p := strings.TrimSpace(stringArg(params, "path", "file_path"))
		if p == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing path", nil)
		}
		b.mu.Lock()
		b.filePath = p
		b.mu.Unlock()
		return map[string]any{"path": p}, nil
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown document method %q", method), nil)
	}
}

func (b *DocumentBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *DocumentBlock) Close() error { return nil }

// --- Diff Viewer Block ---

type DiffBlock struct {
	mu     sync.RWMutex
	dir    string
	source string // "unstaged" | "staged" | "branch"
	patch  string
}

func NewDiffBlock(dir, source, patch string) *DiffBlock {
	src := strings.TrimSpace(source)
	if src == "" {
		src = "unstaged"
	}
	return &DiffBlock{dir: strings.TrimSpace(dir), source: src, patch: patch}
}

func (b *DiffBlock) Flavor() string      { return "diff" }
func (b *DiffBlock) CreatorName() string { return CreatorDiff }

func (b *DiffBlock) FillView(view *protocol.BlockView) {
	b.mu.RLock()
	dir, src := b.dir, b.source
	b.mu.RUnlock()
	view.CreatorName = CreatorDiff
	view.Flavor = "diff"
	view.Pwd = dir
	view.DiffSource = src
	view.Title = "Diff (" + src + ")"
}

func (b *DiffBlock) computeDiff(ctx context.Context) string {
	b.mu.RLock()
	dir, src, patch := b.dir, b.source, b.patch
	b.mu.RUnlock()
	if patch != "" {
		return patch
	}
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	args := []string{"--no-pager", "diff"}
	switch src {
	case "staged":
		args = append(args, "--cached")
	case "branch":
		args = append(args, "HEAD~1..HEAD")
	}
	cmd := exec.CommandContext(dctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return fmt.Sprintf("git diff failed: %v\n", err)
	}
	if len(out) == 0 {
		return "(working tree clean — no diff)"
	}
	if len(out) > 512*1024 {
		out = out[:512*1024]
	}
	return string(out)
}

func (b *DiffBlock) HandleMethod(ctx context.Context, _ *Server, _, method string, params map[string]any) (any, error) {
	m := strings.TrimPrefix(method, "weft.diff.")
	m = strings.TrimPrefix(m, "diff.")
	switch m {
	case "read", "content", "refresh":
		if src := strings.TrimSpace(stringArg(params, "source")); src != "" {
			b.mu.Lock()
			b.source = src
			b.mu.Unlock()
		}
		return map[string]any{"source": b.source, "diff": b.computeDiff(ctx)}, nil
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown diff method %q", method), nil)
	}
}

func (b *DiffBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b *DiffBlock) Close() error { return nil }

// hostBlock keeps the place of a pane that the app built on this server renders itself, so that the layout holding it is kept and shared like any other.
type hostBlock struct{ flavor, dir string }

func (b hostBlock) Flavor() string      { return b.flavor }
func (b hostBlock) CreatorName() string { return b.flavor }

func (b hostBlock) FillView(view *protocol.BlockView) {
	view.CreatorName = b.flavor
	view.Flavor = b.flavor
	view.Pwd = b.dir
}

func (b hostBlock) HandleMethod(_ context.Context, _ *Server, _, method string, _ map[string]any) (any, error) {
	return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown method %q", method), nil)
}

func (b hostBlock) HandleEvent(_ context.Context, _ *Server, _, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (b hostBlock) Close() error { return nil }

var (
	_ BlockRuntime = (*FSBlock)(nil)
	_ BlockRuntime = (*TunnelBlock)(nil)
	_ BlockRuntime = (*OnboardingBlock)(nil)
	_ BlockRuntime = (*BrowserBlock)(nil)
	_ BlockRuntime = (*DocumentBlock)(nil)
	_ BlockRuntime = (*DiffBlock)(nil)
	_ BlockRuntime = hostBlock{}
)
