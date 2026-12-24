package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

func startTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	dir := t.TempDir()
	if opts.SocketPath == "" {
		// macOS limits Unix domain socket paths to 104 bytes (sun_path),
		// which long t.TempDir() test names can exceed.
		sockDir, err := os.MkdirTemp("", "weft-sock-*")
		if err != nil {
			t.Fatalf("MkdirTemp sockDir: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		opts.SocketPath = filepath.Join(sockDir, "s.sock")
	}
	if opts.StateDir == "" {
		opts.StateDir = dir
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = filepath.Join(dir, "init.lua")
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return srv
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestServerUnixAndMirrorTerminalE2E(t *testing.T) {
	srv := startTestServer(t, Options{
		Version: "1.2.3-test",
		Commit:  "abc123",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "test-gui", Kind: "gui"},
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("client.Dial unix: %v", err)
	}
	defer c.Close()

	// Verify status, version, whoami.
	st, err := c.ServerStatus(ctx)
	if err != nil || !st.Running || st.SocketPath != srv.SocketPath() {
		t.Fatalf("ServerStatus: %+v err=%v", st, err)
	}
	ver, err := c.ServerVersion(ctx)
	if err != nil || ver.Version != "1.2.3-test" {
		t.Fatalf("ServerVersion: %+v err=%v", ver, err)
	}

	// Bootstrap creating an initial real PTY shell.
	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		Label:           "main",
		CreateIfMissing: true,
		Command:         []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if boot.Session == nil || len(boot.Session.Windows) != 1 {
		t.Fatalf("unexpected bootstrap session: %+v", boot.Session)
	}
	sessID := boot.Session.SessionID
	blkID := boot.Session.Windows[0].FocusedBlockID
	if blkID == "" {
		t.Fatalf("expected initial focused block ID")
	}

	// Open real MirrorConn and wire it directly into NSGo base/terminal.New!
	mc, err := c.OpenMirror(ctx, blkID)
	if err != nil {
		t.Fatalf("OpenMirror: %v", err)
	}
	defer mc.Close()

	clientTerm, err := terminal.New(terminal.Options{
		Conn:         mc,
		ResizeByConn: true,
	})
	if err != nil {
		t.Fatalf("client terminal.New: %v", err)
	}
	defer clientTerm.Close()

	// Write a command and verify env vars + output appear cell-for-cell in clientTerm!
	if err := c.TerminalWrite(ctx, sessID, blkID, []byte("echo WEFT_OK:$WEFT_BLOCK:$WEFT_SESSION\r")); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}

	expected := "WEFT_OK:" + blkID + ":" + sessID
	waitUntil(t, 5*time.Second, "mirror terminal output", func() bool {
		return strings.Contains(clientTerm.Text(), expected)
	})

	// Also verify TerminalFormat in plain, ansi, html.
	plain, err := c.TerminalFormat(ctx, sessID, blkID, client.TerminalFormatParams{Format: "plain", Trim: true})
	if err != nil || !strings.Contains(plain.Content, expected) {
		t.Fatalf("TerminalFormat plain: %+v err=%v", plain, err)
	}
	ansiRes, err := c.TerminalFormat(ctx, sessID, blkID, client.TerminalFormatParams{Format: "ansi"})
	if err != nil || !strings.Contains(ansiRes.Content, "WEFT_OK:"+blkID) || !strings.Contains(ansiRes.Content, "\x1b[") {
		t.Fatalf("TerminalFormat ansi: %+v err=%v", ansiRes, err)
	}
	htmlRes, err := c.TerminalFormat(ctx, sessID, blkID, client.TerminalFormatParams{Format: "html"})
	if err != nil || !strings.Contains(htmlRes.Content, "<pre") || !strings.Contains(htmlRes.Content, expected) {
		t.Fatalf("TerminalFormat html: %+v err=%v", htmlRes, err)
	}

	// Verify resize, size, send_key, clear, reset.
	if err := c.TerminalResize(ctx, sessID, blkID, 100, 30, 8, 16); err != nil {
		t.Fatalf("TerminalResize: %v", err)
	}
	sz, err := c.TerminalSize(ctx, sessID, blkID)
	if err != nil || sz.Cols != 100 || sz.Rows != 30 {
		t.Fatalf("TerminalSize: %+v err=%v", sz, err)
	}
	if err := c.TerminalSendKey(ctx, sessID, blkID, "enter"); err != nil {
		t.Fatalf("TerminalSendKey: %v", err)
	}
	if err := c.TerminalClear(ctx, sessID, blkID); err != nil {
		t.Fatalf("TerminalClear: %v", err)
	}
	if err := c.TerminalReset(ctx, sessID, blkID); err != nil {
		t.Fatalf("TerminalReset: %v", err)
	}
}

func TestServerWebSocketAndTCPTokenAuth(t *testing.T) {
	srv := startTestServer(t, Options{
		TCPAddr: "127.0.0.1:0",
		WSAddr:  "127.0.0.1:0",
		Token:   "secret-token-42",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. WebSocket without token should fail.
	if _, err := client.Dial(ctx, "ws://"+srv.WSAddr(), client.DialOptions{Timeout: 2 * time.Second}); err == nil {
		t.Fatalf("expected unauthorized WebSocket dial without token to fail")
	}

	// 2. WebSocket with valid token works for RPC + binary Mirror stream!
	wsClient, err := client.Dial(ctx, "ws://"+srv.WSAddr(), client.DialOptions{
		Token:   "secret-token-42",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("WebSocket Dial with token: %v", err)
	}
	defer wsClient.Close()

	sess, err := wsClient.CreateSession(ctx, client.CreateSessionParams{
		Label:   "ws-sess",
		Command: []string{"/bin/sh", "-c", "echo WS_STREAM_OK; sleep 2"},
	})
	if err != nil {
		t.Fatalf("WS CreateSession: %v", err)
	}
	blkID := sess.Windows[0].FocusedBlockID

	mc, err := wsClient.OpenMirror(ctx, blkID)
	if err != nil {
		t.Fatalf("WS OpenMirror: %v", err)
	}
	defer mc.Close()

	term, err := terminal.New(terminal.Options{Conn: mc, ResizeByConn: true})
	if err != nil {
		t.Fatalf("terminal.New on WS mirror: %v", err)
	}
	defer term.Close()

	waitUntil(t, 5*time.Second, "WS mirror output", func() bool {
		return strings.Contains(term.Text(), "WS_STREAM_OK")
	})

	// 3. TCP with wrong token fails on Bootstrap; valid token succeeds.
	badTCP, err := client.Dial(ctx, "tcp://"+srv.TCPAddr(), client.DialOptions{
		Token:   "wrong-token",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("TCP dial: %v", err)
	}
	defer badTCP.Close()
	if _, err := badTCP.Bootstrap(ctx, client.BootstrapParams{}); err == nil {
		t.Fatalf("expected TCP bootstrap with wrong token to fail")
	}

	goodTCP, err := client.Dial(ctx, "tcp://"+srv.TCPAddr(), client.DialOptions{
		Token:   "secret-token-42",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("TCP dial good: %v", err)
	}
	defer goodTCP.Close()
	if _, err := goodTCP.Bootstrap(ctx, client.BootstrapParams{}); err != nil {
		t.Fatalf("TCP bootstrap with valid token failed: %v", err)
	}
}

func TestServerOSCEventsClientPerformHostsAndExtraBlocks(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Client 1 with OnClientPerform handler.
	c1, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "gui-1", Kind: "gui"},
		OnClientPerform: func(req client.ClientPerformRequest) (any, error) {
			return map[string]any{"handled": req.Action, "url": req.Args["url"]}, nil
		},
	})
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	defer c1.Close()
	boot1, err := c1.Bootstrap(ctx, client.BootstrapParams{CreateIfMissing: true, Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatalf("c1 bootstrap: %v", err)
	}
	sessID := boot1.Session.SessionID
	blkID := boot1.Session.Windows[0].FocusedBlockID

	evCh, unsub := c1.SubscribeEvents()
	defer unsub()

	// Feed OSC 7501 status, OSC 7577 resume record, and OSC 777 notification via block.event.
	_, err = c1.RawCall(ctx, "block.event", sessID, map[string]any{
		"block_id": blkID,
		"event":    "osc",
		"data": map[string]any{
			"data": "\x1b]7501;working;building\x07\x1b]7577;cmd=go test;dir=/tmp\x07\x1b]777;notify;Build;Finished\x07",
		},
	})
	if err != nil {
		t.Fatalf("block.event osc: %v", err)
	}

	gotStatus, gotNotif := false, false
	deadline := time.After(3 * time.Second)
	for !(gotStatus && gotNotif) {
		select {
		case ev := <-evCh:
			if ev.Type == "block.status_changed" {
				gotStatus = true
			}
			if ev.Type == "block.notification" {
				gotNotif = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for OSC events (status=%v notif=%v)", gotStatus, gotNotif)
		}
	}

	ps, err := c1.TerminalProgramStatus(ctx, sessID, blkID)
	if err != nil || ps.State != protocol.ProgramStateWorking || ps.Message != "building" {
		t.Fatalf("TerminalProgramStatus: %+v err=%v", ps, err)
	}
	recs, err := c1.TerminalResumeRecords(ctx, sessID, blkID)
	if err != nil || len(recs) != 1 || recs[0].Dir != "/tmp" {
		t.Fatalf("TerminalResumeRecords: %+v err=%v", recs, err)
	}

	// Client 2 calls ClientPerform targeting Client 1.
	c2, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "cli-2", Kind: "cli"},
	})
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer c2.Close()

	rawPerf, err := c2.ClientPerform(ctx, boot1.ClientID, sessID, "client.url.open", map[string]any{"url": "https://example.com"})
	if err != nil {
		t.Fatalf("ClientPerform: %v", err)
	}
	var perfRes map[string]any
	if err := json.Unmarshal(rawPerf, &perfRes); err != nil || perfRes["handled"] != "client.url.open" {
		t.Fatalf("unexpected ClientPerform result: %s", string(rawPerf))
	}

	// Onboarding block create + methods.
	onb, err := c1.NewBlock(ctx, sessID, client.NewBlockParams{
		Creator: CreatorOnboarding,
		Label:   "welcome",
	})
	if err != nil || onb.Flavor != "onboarding" {
		t.Fatalf("NewBlock onboarding: %+v err=%v", onb, err)
	}
	rawStep, err := c1.RawCall(ctx, "block.method", sessID, map[string]any{
		"block_id": onb.BlockID,
		"method":   "weft.onboarding.set_step",
		"params":   map[string]any{"step": "done"},
	})
	if err != nil || !strings.Contains(string(rawStep), `"completed":true`) {
		t.Fatalf("onboarding set_step: %s err=%v", string(rawStep), err)
	}

	// Hosts persistence.
	saved, err := c1.PutHost(ctx, protocol.HostConfig{
		Name:    "prod",
		Kind:    "ssh",
		Address: "ssh://ops@prod.example.com",
	})
	if err != nil || saved.HostID == "" {
		t.Fatalf("PutHost: %+v err=%v", saved, err)
	}
	hosts, err := c1.ListHosts(ctx)
	if err != nil || len(hosts) != 1 || hosts[0].Name != "prod" {
		t.Fatalf("ListHosts: %+v err=%v", hosts, err)
	}
	if err := c1.RemoveHost(ctx, saved.HostID); err != nil {
		t.Fatalf("RemoveHost: %v", err)
	}

	// API introspection & help.all.
	docs, err := c1.APIList(ctx)
	if err != nil || len(docs) < 40 {
		t.Fatalf("APIList returned %d docs, err=%v", len(docs), err)
	}
	doc, err := c1.APIDescribe(ctx, "session.create")
	if err != nil || doc.Name != "session.create" {
		t.Fatalf("APIDescribe: %+v err=%v", doc, err)
	}
}

func TestServerServeStdio(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	done := make(chan error, 1)
	go func() {
		done <- srv.ServeStdio(ctx, c2sR, s2cW)
	}()

	tr := client.NewNDJSONTransport(&pipePairRWC{r: s2cR, w: c2sW})
	c := client.NewFromTransport(tr, client.DialOptions{Timeout: 3 * time.Second})
	defer func() {
		_ = c.Close()
		_ = c2sR.Close()
		_ = s2cW.Close()
		<-done
	}()

	st, err := c.ServerStatus(ctx)
	if err != nil || !st.Running {
		t.Fatalf("ServeStdio ServerStatus: %+v err=%v", st, err)
	}
}

type pipePairRWC struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *pipePairRWC) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipePairRWC) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipePairRWC) Close() error {
	_ = p.w.Close()
	return p.r.Close()
}

func TestServerTunnelListenAndDial(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start a local echo TCP server.
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			conn, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()

	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	// Test weft.tunnel.dial.
	raw, err := c.RawCall(ctx, "weft.tunnel.dial", "", map[string]any{
		"network": "tcp",
		"address": echoLn.Addr().String(),
	})
	if err != nil {
		t.Fatalf("tunnel.dial: %v", err)
	}
	var dialResp struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(raw, &dialResp); err != nil || dialResp.Ticket == "" {
		t.Fatalf("invalid dial ticket: %s", string(raw))
	}
	bs, err := c.OpenByteStream(ctx, dialResp.Ticket)
	if err != nil {
		t.Fatalf("OpenByteStream: %v", err)
	}
	defer bs.Close()

	msg := "hello-weft-tunnel"
	if _, err := bs.Write([]byte(msg)); err != nil {
		t.Fatalf("write tunnel: %v", err)
	}
	_ = bs.SendEOF()
	got, err := io.ReadAll(bs)
	if err != nil || string(got) != msg {
		t.Fatalf("tunnel echo mismatch: got=%q err=%v", string(got), err)
	}
}

func TestMirrorResizeSyncAndOwnerReleaseOnDisconnect(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Client 1 opens a shell block and resizes it to 132x38.
	c1, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	sess, err := c1.CreateSession(ctx, client.CreateSessionParams{
		Label:   "resize-sync",
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	blkID := sess.Windows[0].FocusedBlockID

	openSynced := func(c *client.Client) (*client.MirrorConn, *terminal.Terminal) {
		mc, err := c.OpenMirror(ctx, blkID)
		if err != nil {
			t.Fatalf("OpenMirror: %v", err)
		}
		var (
			mu    sync.Mutex
			term  *terminal.Terminal
			ready = make(chan struct{})
		)
		mc.SetResizeHandler(func(cols, rows int) {
			<-ready
			mu.Lock()
			tm := term
			mu.Unlock()
			if tm != nil {
				tm.Resize(cols, rows)
			}
		})
		created, err := terminal.New(terminal.Options{Conn: mc, ResizeByConn: true})
		mu.Lock()
		term = created
		mu.Unlock()
		close(ready)
		if err != nil {
			t.Fatalf("terminal.New: %v", err)
		}
		return mc, created
	}

	mc1, term1 := openSynced(c1)
	if err := mc1.Resize(132, 38); err != nil {
		t.Fatalf("mc1.Resize: %v", err)
	}
	waitUntil(t, 5*time.Second, "client 1 VT grid resized to 132x38", func() bool {
		cols, rows := term1.Size()
		return cols == 132 && rows == 38
	})

	// Disconnect client 1 completely: server must release block ownership so client 2 can resize.
	_ = term1.Close()
	_ = mc1.Close()
	_ = c1.Close()

	c2, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer c2.Close()

	mc2, term2 := openSynced(c2)
	defer term2.Close()
	defer mc2.Close()

	// Client 2 first receives the server's current 132x38 size before requesting 110x34.
	waitUntil(t, 5*time.Second, "client 2 initial sync to 132x38", func() bool {
		cols, rows := term2.Size()
		return cols == 132 && rows == 38
	})

	if err := mc2.Resize(110, 34); err != nil {
		t.Fatalf("mc2.Resize: %v", err)
	}
	waitUntil(t, 5*time.Second, "client 2 takes ownership and resizes to 110x34", func() bool {
		cols, rows := term2.Size()
		return cols == 110 && rows == 34
	})
}

func TestMirrorPollIntervalBackoff(t *testing.T) {
	if got := mirrorPollInterval(0); got != 16*time.Millisecond {
		t.Fatalf("active streak 0: got %v, want 16ms", got)
	}
	if got := mirrorPollInterval(15); got != 16*time.Millisecond {
		t.Fatalf("active grace streak 15: got %v, want 16ms", got)
	}
	if got := mirrorPollInterval(20); got != 33*time.Millisecond {
		t.Fatalf("warm idle streak 20: got %v, want 33ms", got)
	}
	if got := mirrorPollInterval(40); got != 80*time.Millisecond {
		t.Fatalf("cool idle streak 40: got %v, want 80ms", got)
	}
	if got := mirrorPollInterval(60); got != 150*time.Millisecond {
		t.Fatalf("deep idle streak 60: got %v, want 150ms", got)
	}

	tm := time.NewTimer(time.Hour)
	defer tm.Stop()
	resetTimer(tm, 5*time.Millisecond)
	select {
	case <-tm.C:
	case <-time.After(time.Second):
		t.Fatal("resetTimer did not fire active timer")
	}
	resetTimer(tm, 5*time.Millisecond)
	select {
	case <-tm.C:
	case <-time.After(time.Second):
		t.Fatal("resetTimer did not fire after previous fire")
	}
}

func TestCodexTurnFinishesInLivePTY(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Keep the PTY alive across turns so neither shell prompts nor process exit can signal completion.
	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Command:         []string{"/bin/sh", "-c", `while read -r state; do printf '\033]7501;state=%s:app=codex\033\\' "$state"; done`},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessID := boot.Session.SessionID
	blkID := boot.Session.Windows[0].FocusedBlockID
	for _, state := range []string{"working", "blocked", "working", "done", "idle", "working", "error"} {
		if err := c.TerminalWrite(ctx, sessID, blkID, []byte(state+"\r")); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, "Codex "+state, func() bool {
			st, err := c.TerminalProgramStatus(ctx, sessID, blkID)
			return err == nil && st != nil && st.State == state && st.ID == "codex" && st.Label == "Codex"
		})
	}
}

func TestTerminalBlockRealPTYAgentAndOSCDetection(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Command:         []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	sessID := boot.Session.SessionID
	blkID := boot.Session.Windows[0].FocusedBlockID

	// 1. Zero-config Claude Code output straight from the real child PTY via Options.OnOutput.
	if err := c.TerminalWrite(ctx, sessID, blkID, []byte("printf 'Claude Code v2.1\\nThinking... (Esc to interrupt)\\n'\n")); err != nil {
		t.Fatalf("write claude working: %v", err)
	}
	waitUntil(t, 5*time.Second, "zero-config Claude Code working detection from real PTY", func() bool {
		st, err := c.TerminalProgramStatus(ctx, sessID, blkID)
		return err == nil && st != nil && st.State == protocol.ProgramStateWorking && st.ID == "claude" && st.Label == "Claude Code"
	})

	// 2. Approval prompt from the real child PTY transitions to blocked.
	if err := c.TerminalWrite(ctx, sessID, blkID, []byte("printf 'Do you want to proceed? (y/n)\\n'\n")); err != nil {
		t.Fatalf("write claude approval: %v", err)
	}
	waitUntil(t, 5*time.Second, "zero-config Claude Code approval blocked detection from real PTY", func() bool {
		st, err := c.TerminalProgramStatus(ctx, sessID, blkID)
		return err == nil && st != nil && st.State == protocol.ProgramStateBlocked && st.Label == "Claude Code"
	})

	// 3. Raw OSC 7501 printed directly by the child process inside the real PTY.
	if err := c.TerminalWrite(ctx, sessID, blkID, []byte(`printf '\033]7501;{"id":"claude","label":"Claude Code","state":"done","message":"All tests green"}\007'`+"\n")); err != nil {
		t.Fatalf("write raw OSC 7501: %v", err)
	}
	waitUntil(t, 5*time.Second, "raw OSC 7501 done status from real PTY", func() bool {
		st, err := c.TerminalProgramStatus(ctx, sessID, blkID)
		return err == nil && st != nil && st.State == protocol.ProgramStateDone && st.Message == "All tests green"
	})
}

func TestServerModesSearchClipboardAndSessionRestore(t *testing.T) {
	stateDir := t.TempDir()
	sockDir, err := os.MkdirTemp("", "weft-snap-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s.sock")

	srv1, err := New(Options{
		SocketPath:      sock,
		StateDir:        stateDir,
		ConfigPath:      filepath.Join(stateDir, "init.lua"),
		RestoreSessions: true,
	})
	if err != nil {
		t.Fatalf("New srv1: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv1.Start(ctx); err != nil {
		t.Fatalf("Start srv1: %v", err)
	}

	c1, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial srv1: %v", err)
	}
	boot, err := c1.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Label:           "Work",
		Command:         []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	sessID := boot.Session.SessionID
	blkID := boot.Session.Windows[0].FocusedBlockID

	// Test OSC 52 clipboard write + weft.terminal.clipboard_read + weft.terminal.search + modes.
	// Base64("weft-clip-ok") = "d2VmdC1jbGlwLW9r"
	if err := c1.TerminalWrite(ctx, sessID, blkID, []byte(`printf '\033]52;c;d2VmdC1jbGlwLW9r\007\033[?2004hWEFT_SEARCH_Needle_42\n'`+"\n")); err != nil {
		t.Fatalf("TerminalWrite: %v", err)
	}
	waitUntil(t, 5*time.Second, "OSC 52 clipboard populated", func() bool {
		raw, err := c1.RawCall(ctx, "weft.terminal.clipboard_read", sessID, map[string]any{"block_id": blkID})
		return err == nil && strings.Contains(string(raw), "weft-clip-ok")
	})
	waitUntil(t, 5*time.Second, "bracketed paste mode reported by weft.terminal.modes", func() bool {
		m, err := c1.TerminalModes(ctx, sessID, blkID)
		return err == nil && m != nil && m.BracketedPaste
	})
	rawSearch, err := c1.RawCall(ctx, "weft.terminal.search", sessID, map[string]any{
		"block_id":       blkID,
		"query":          `Needle_\d+`,
		"regex":          true,
		"case_sensitive": true,
	})
	if err != nil || !strings.Contains(string(rawSearch), "WEFT_SEARCH_Needle_42") {
		t.Fatalf("weft.terminal.search regex failed: raw=%s err=%v", string(rawSearch), err)
	}

	// Test expanded weft do canonical action (`client.tab.new`).
	if _, err := c1.ClientAction(ctx, sessID, "client.tab.new", map[string]any{"label": "Logs"}); err != nil {
		t.Fatalf("client.tab.new via ClientAction: %v", err)
	}
	_ = c1.Close()
	_ = srv1.Shutdown(ctx)

	// Start srv2 against the same stateDir with RestoreSessions=true and verify sessions/tabs restored.
	srv2, err := New(Options{
		SocketPath:      sock,
		StateDir:        stateDir,
		ConfigPath:      filepath.Join(stateDir, "init.lua"),
		RestoreSessions: true,
	})
	if err != nil {
		t.Fatalf("New srv2: %v", err)
	}
	if err := srv2.Start(ctx); err != nil {
		t.Fatalf("Start srv2: %v", err)
	}
	t.Cleanup(func() { _ = srv2.Shutdown(context.Background()) })

	c2, err := client.Dial(ctx, "unix://"+sock, client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial srv2: %v", err)
	}
	defer c2.Close()
	views, err := c2.AttachAll(ctx)
	if err != nil || len(views) != 1 || views[0].Label != "Work" || len(views[0].Windows) != 2 {
		t.Fatalf("expected restored Work session with 2 windows, got %+v err=%v", views, err)
	}
}

func TestServerPortHelperProcess(t *testing.T) {
	if os.Getenv("WEFT_SERVER_PORT_HELPER") != "1" {
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen failed: %v\n", err)
		os.Exit(2)
	}
	defer ln.Close()
	fmt.Printf("\x1b]7502;pid=%d\x07HELPER_PORT=%d\n", os.Getpid(), ln.Addr().(*net.TCPAddr).Port)
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func TestServerPortsScopedToTerminalBlockTree(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("POSIX process-tree port scoping test")
	}

	// Unrelated listener in the test process must NEVER appear in server.ports or terminal.ports.
	unrelatedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("unrelated listen: %v", err)
	}
	defer unrelatedLn.Close()
	unrelatedPort := unrelatedLn.Addr().(*net.TCPAddr).Port

	srv := startTestServer(t, Options{
		TCPAddr: "127.0.0.1:0",
		WSAddr:  "127.0.0.1:0",
	})
	_, tcpPortStr, _ := net.SplitHostPort(srv.TCPAddr())
	serverTCPPort, _ := strconv.Atoi(tcpPortStr)
	_, wsPortStr, _ := net.SplitHostPort(srv.WSAddr())
	serverWSPort, _ := strconv.Atoi(wsPortStr)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer c.Close()

	// Block 1 runs our Go test helper binary which opens an ephemeral TCP listener.
	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Label:           "PortsWork",
		Command:         []string{os.Args[0], "-test.run=^TestServerPortHelperProcess$"},
		Env:             map[string]string{"WEFT_SERVER_PORT_HELPER": "1"},
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	sessID := boot.Session.SessionID
	blk1 := boot.Session.Windows[0].FocusedBlockID

	// Block 2 runs an idle shell with no listening ports.
	win2, err := c.NewWindow(ctx, sessID, client.NewWindowParams{
		Label:   "IdleTab",
		Command: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	blk2 := win2.FocusedBlockID

	var helperPort int
	waitUntil(t, 6*time.Second, "helper block prints its ephemeral port", func() bool {
		out, err := c.TerminalFormat(ctx, sessID, blk1, client.TerminalFormatParams{Format: "plain"})
		if err != nil || out == nil {
			return false
		}
		for _, line := range strings.Split(out.Content, "\n") {
			if idx := strings.Index(line, "HELPER_PORT="); idx >= 0 {
				rest := strings.TrimSpace(line[idx+len("HELPER_PORT="):])
				if sp := strings.IndexAny(rest, " \t\r\n"); sp >= 0 {
					rest = rest[:sp]
				}
				if p, perr := strconv.Atoi(rest); perr == nil && p > 0 {
					helperPort = p
					return true
				}
			}
		}
		return false
	})

	// 1. server.ports returns ONLY helperPort attributed to blk1, never server TCP/WS or unrelatedPort.
	waitUntil(t, 5*time.Second, "server.ports discovers helperPort scoped to blk1", func() bool {
		ports, err := c.ServerPorts(ctx, "")
		if err != nil {
			return false
		}
		for _, pt := range ports {
			if pt.Port == unrelatedPort || pt.Port == serverTCPPort || pt.Port == serverWSPort {
				t.Fatalf("non-terminal port %d leaked into server.ports: %+v", pt.Port, ports)
			}
			if pt.Port == helperPort && pt.BlockID == blk1 {
				return len(ports) == 1
			}
		}
		return false
	})

	// 2. terminal.ports on blk1 returns ONLY helperPort.
	blk1Ports, err := c.TerminalPorts(ctx, sessID, blk1)
	if err != nil || len(blk1Ports) != 1 || blk1Ports[0].Port != helperPort || blk1Ports[0].BlockID != blk1 {
		t.Fatalf("expected blk1 terminal.ports=[%d], got %+v err=%v", helperPort, blk1Ports, err)
	}

	// 3. terminal.ports on idle blk2 returns empty (never leaks blk1 or host ports).
	blk2Ports, err := c.TerminalPorts(ctx, sessID, blk2)
	if err != nil || len(blk2Ports) != 0 {
		t.Fatalf("expected idle blk2 terminal.ports to be empty, got %+v err=%v", blk2Ports, err)
	}
}

func TestBlockClosePrunesEmptyWindow(t *testing.T) {
	srv := startTestServer(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer c.Close()

	boot, err := c.Bootstrap(ctx, client.BootstrapParams{
		CreateIfMissing: true,
		Label:           "Main",
		Command:         []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	sessID := boot.Session.SessionID
	win1ID := boot.Session.Windows[0].WindowID

	win2, err := c.NewWindow(ctx, sessID, client.NewWindowParams{
		Label:   "Temp",
		Command: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	blk2 := win2.FocusedBlockID

	// Closing the sole block in win2 must also prune win2 and restore focus to win1.
	if err := c.CloseBlock(ctx, sessID, blk2); err != nil {
		t.Fatalf("CloseBlock: %v", err)
	}
	sv, err := c.ViewSession(ctx, sessID)
	if err != nil {
		t.Fatalf("ViewSession: %v", err)
	}
	if len(sv.Windows) != 1 || sv.Windows[0].WindowID != win1ID || sv.ActiveWindowID != win1ID {
		t.Fatalf("expected empty win2 pruned and focus returned to win1 (%s), got %+v", win1ID, sv)
	}
}

func TestTerminalBlockReportsRefusedInput(t *testing.T) {
	b, err := NewTerminalBlock(TerminalBlockOptions{
		BlockID: "block:refused",
		Command: []string{"/bin/sh", "-c", "exec sleep 600"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := b.HandleMethod(ctx, nil, "", "write", map[string]any{"text": "ok"}); err != nil {
		t.Fatalf("write to a live terminal: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	// A closed terminal refuses input, and every input path reports it.
	if b.WriteInput([]byte("x")) || b.Paste("x") {
		t.Fatal("closed terminal accepted input")
	}
	for _, method := range []string{"write", "send_key"} {
		_, err := b.HandleMethod(ctx, nil, "", method, map[string]any{"text": "x", "key": "enter"})
		var rpcErr *protocol.RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != protocol.ErrCodeConflict {
			t.Fatalf("%s after close: got %v, want a %s error", method, err, protocol.ErrCodeConflict)
		}
	}
	if _, _, err := b.QueuePrompt("hello", "test", true); err == nil {
		t.Fatal("QueuePrompt after close reported success")
	}
}
