package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/cli"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/server"
)

func runCLI(t *testing.T, ctx context.Context, envMap map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	app := &cli.App{
		Stdin:   strings.NewReader(""),
		Stdout:  &stdout,
		Stderr:  &stderr,
		Version: "1.0.0-e2e",
		Commit:  "deadbeef",
		BuiltAt: "2026-12-07",
		Env: func(k string) string {
			if v, ok := envMap[k]; ok {
				return v
			}
			return os.Getenv(k)
		},
		ServerHooks: cli.ServerHooks{
			RunForeground: runForeground,
			StartDaemon:   startDaemon,
			RunStdio:      runStdio,
			LogsPath:      logsPath,
		},
	}
	code := app.Run(ctx, args)
	return code, stdout.String(), stderr.String()
}

func TestCLIEndToEndWithRealPTY(t *testing.T) {
	tmp := t.TempDir()
	sock := filepath.Join(tmp, "server.sock")
	cfgPath := filepath.Join(tmp, "init.lua")
	hostsPath := filepath.Join(tmp, "hosts.list")

	if err := os.WriteFile(cfgPath, []byte(`weft.bind("ctrl+a c", "tab.create")`+"\n"), 0o600); err != nil {
		t.Fatalf("write init.lua: %v", err)
	}

	srv, err := server.New(server.Options{
		SocketPath: sock,
		ConfigPath: cfgPath,
		StateDir:   tmp,
		Version:    "1.0.0-e2e",
	})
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

	env := map[string]string{
		"WEFT_SOCKET":     sock,
		"WEFT_CONFIG":     cfgPath,
		"WEFT_HOSTS_FILE": hostsPath,
		"WEFT_SESSION":    "",
		"WEFT_WINDOW":     "",
		"WEFT_BLOCK":      "",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mustRun := func(args ...string) string {
		t.Helper()
		full := append([]string{"--socket", sock, "--no-autostart"}, args...)
		code, out, errOut := runCLI(t, ctx, env, full...)
		if code != 0 {
			t.Fatalf("weft %v failed (exit %d): stdout=%q stderr=%q", args, code, out, errOut)
		}
		return out
	}

	// 1. new + ls
	newOut := mustRun("--json", "new", "work", "--", "/bin/sh")
	var sess protocol.SessionView
	if err := json.Unmarshal([]byte(newOut), &sess); err != nil || sess.Label != "work" {
		t.Fatalf("new --json output: %s err=%v", newOut, err)
	}
	firstBlk := sess.Windows[0].FocusedBlockID

	lsOut := mustRun("--json", "ls")
	var summaries []protocol.SessionSummary
	if err := json.Unmarshal([]byte(lsOut), &summaries); err != nil || len(summaries) != 1 {
		t.Fatalf("ls --json: %s err=%v", lsOut, err)
	}

	// 2. run --wait (exit 0 and non-zero)
	runOK := mustRun("--json", "run", "--wait", "-s", sess.SessionID, "--", "/bin/sh", "-c", "exit 0")
	if !strings.Contains(runOK, `"exit_code": 0`) {
		t.Fatalf("run --wait exit 0: %s", runOK)
	}
	failCode, _, _ := runCLI(t, ctx, env, "--socket", sock, "--no-autostart", "run", "--wait", "-s", sess.SessionID, "--", "/bin/sh", "-c", "exit 7")
	if failCode != 7 {
		t.Fatalf("expected weft run --wait exit code 7, got %d", failCode)
	}

	// Focus back to first window.
	mustRun("window", "focus", "-s", sess.SessionID, sess.Windows[0].WindowID)

	// 3. split + send + send-key + capture
	splitOut := mustRun("--json", "split", "-s", sess.SessionID, "-b", firstBlk, "--split=right", "--", "/bin/sh")
	var secondBlk protocol.BlockView
	if err := json.Unmarshal([]byte(splitOut), &secondBlk); err != nil || secondBlk.BlockID == "" {
		t.Fatalf("split --json: %s err=%v", splitOut, err)
	}

	mustRun("send", "-s", sess.SessionID, "-b", secondBlk.BlockID, "echo CLI_E2E_OK")
	mustRun("send-key", "-s", sess.SessionID, "-b", secondBlk.BlockID, "enter")

	deadline := time.Now().Add(5 * time.Second)
	captured := ""
	for time.Now().Before(deadline) {
		captured = mustRun("capture", "-s", sess.SessionID, "-b", secondBlk.BlockID, "--trim")
		if strings.Contains(captured, "CLI_E2E_OK") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(captured, "CLI_E2E_OK") {
		t.Fatalf("expected CLI_E2E_OK in capture, got:\n%s", captured)
	}

	// 4. zoom, resize, balance (via do pane.balance), swap, float
	zoomOn := mustRun("zoom", "-s", sess.SessionID, secondBlk.BlockID, "--on")
	if !strings.Contains(zoomOn, "zoomed") {
		t.Fatalf("zoom --on: %s", zoomOn)
	}
	zoomOff := mustRun("zoom", "-s", sess.SessionID, secondBlk.BlockID, "--off")
	if !strings.Contains(zoomOff, "unzoomed") {
		t.Fatalf("zoom --off: %s", zoomOff)
	}

	mustRun("resize", "-s", sess.SessionID, "-b", secondBlk.BlockID, "--direction", "right", "--amount", "10")
	mustRun("do", "-s", sess.SessionID, "pane.balance")
	mustRun("swap", "-s", sess.SessionID, firstBlk, secondBlk.BlockID)

	// Create a third block and float it, then close and undo-close!
	thirdOut := mustRun("--json", "split", "-s", sess.SessionID, "-b", firstBlk, "--split=below", "--", "/bin/sh")
	var thirdBlk protocol.BlockView
	if err := json.Unmarshal([]byte(thirdOut), &thirdBlk); err != nil {
		t.Fatalf("split third: %s err=%v", thirdOut, err)
	}
	floatOut := mustRun("--json", "move", "-s", sess.SessionID, thirdBlk.BlockID, "--float")
	var floatedLayer protocol.LayerView
	if err := json.Unmarshal([]byte(floatOut), &floatedLayer); err != nil || floatedLayer.Kind != protocol.LayerKindFloating {
		t.Fatalf("move --float: %s err=%v", floatOut, err)
	}

	// Close third block, then restore via session undo-close!
	mustRun("block", "close", "-s", sess.SessionID, thirdBlk.BlockID)
	undoOut := mustRun("--json", "session", "undo-close", "-s", sess.SessionID)
	if !strings.Contains(undoOut, sess.SessionID) {
		t.Fatalf("undo-close output: %s", undoOut)
	}

	// 5. events (live NDJSON stream)
	evCtx, evCancel := context.WithCancel(ctx)
	evDone := make(chan string, 1)
	go func() {
		_, out, _ := runCLI(t, evCtx, env, "--socket", sock, "--no-autostart", "--json", "events", "-s", sess.SessionID)
		evDone <- out
	}()
	time.Sleep(150 * time.Millisecond)
	mustRun("session", "rename", sess.SessionID, "work-renamed")
	time.Sleep(150 * time.Millisecond)
	evCancel()
	evOut := <-evDone
	if !strings.Contains(evOut, `"type":"session.updated"`) {
		t.Fatalf("expected session.updated in events stream, got: %s", evOut)
	}

	// 6. cp upload & download tar round-trip (single file + recursive directory!)
	mustRun("hosts", "add", "localtest", "unix://"+sock)

	localFile := filepath.Join(tmp, "hello.txt")
	if err := os.WriteFile(localFile, []byte("weft-cp-payload-12345\n"), 0o644); err != nil {
		t.Fatalf("write localFile: %v", err)
	}
	remoteFile := filepath.Join(tmp, "remote-hello.txt")
	mustRun("cp", localFile, "localtest:"+remoteFile)
	uploadedBytes, err := os.ReadFile(remoteFile)
	if err != nil || string(uploadedBytes) != "weft-cp-payload-12345\n" {
		t.Fatalf("uploaded file mismatch: %q err=%v", string(uploadedBytes), err)
	}

	downloadedFile := filepath.Join(tmp, "downloaded-hello.txt")
	mustRun("cp", "localtest:"+remoteFile, downloadedFile)
	dlBytes, err := os.ReadFile(downloadedFile)
	if err != nil || string(dlBytes) != "weft-cp-payload-12345\n" {
		t.Fatalf("downloaded file mismatch: %q err=%v", string(dlBytes), err)
	}

	// Recursive dir cp round-trip.
	srcDir := filepath.Join(tmp, "src-dir")
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir src-dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "nested.txt"), []byte("nested-ok"), 0o644); err != nil {
		t.Fatalf("write nested: %v", err)
	}
	dstDir := filepath.Join(tmp, "dst-dir")
	mustRun("cp", "-r", srcDir, "localtest:"+dstDir)
	nestedBytes, err := os.ReadFile(filepath.Join(dstDir, "sub", "nested.txt"))
	if err != nil || string(nestedBytes) != "nested-ok" {
		t.Fatalf("recursive cp mismatch: %q err=%v", string(nestedBytes), err)
	}

	// 7. forward -L real local TCP tunnel!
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

	// Pick an ephemeral local bind port by opening and closing a listener.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe port: %v", err)
	}
	_, localPort, _ := net.SplitHostPort(probeLn.Addr().String())
	_ = probeLn.Close()

	fwdCtx, fwdCancel := context.WithCancel(ctx)
	fwdDone := make(chan int, 1)
	go func() {
		code, _, _ := runCLI(t, fwdCtx, env, "--socket", sock, "--no-autostart", "forward", "-L", localPort+":"+echoLn.Addr().String())
		fwdDone <- code
	}()

	var tunnelConn net.Conn
	fwdDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(fwdDeadline) {
		tunnelConn, err = net.DialTimeout("tcp", "127.0.0.1:"+localPort, 100*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if err != nil {
		fwdCancel()
		t.Fatalf("dial forwarded port %s: %v", localPort, err)
	}
	payload := "PING-FORWARD-E2E"
	if _, err := tunnelConn.Write([]byte(payload)); err != nil {
		t.Fatalf("write forwarded conn: %v", err)
	}
	if tc, ok := tunnelConn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	echoed, err := io.ReadAll(tunnelConn)
	_ = tunnelConn.Close()
	fwdCancel()
	<-fwdDone
	if err != nil || string(echoed) != payload {
		t.Fatalf("forwarded echo mismatch: got=%q err=%v", string(echoed), err)
	}

	// 8. config reload + keymap
	if err := os.WriteFile(cfgPath, []byte(`weft.bind("ctrl+a n", "tab.next")`+"\n"), 0o600); err != nil {
		t.Fatalf("update init.lua: %v", err)
	}
	reloadOut := mustRun("config", "reload")
	if !strings.Contains(reloadOut, "reloaded") {
		t.Fatalf("config reload: %s", reloadOut)
	}
	kmOut := mustRun("--json", "keymap")
	if !strings.Contains(kmOut, "tab.next") {
		t.Fatalf("keymap missing reloaded binding: %s", kmOut)
	}

	// 9. kill session
	killOut := mustRun("kill", sess.SessionID)
	if !strings.Contains(killOut, "killed") {
		t.Fatalf("kill: %s", killOut)
	}
	lsAfter := mustRun("--json", "ls")
	var afterSummaries []protocol.SessionSummary
	if err := json.Unmarshal([]byte(lsAfter), &afterSummaries); err != nil || len(afterSummaries) != 0 {
		t.Fatalf("expected 0 sessions after kill, got: %s", lsAfter)
	}
}
