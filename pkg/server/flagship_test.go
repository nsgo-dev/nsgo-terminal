package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func TestFlagshipExecPromptQueueAgentInboxRecipesAndNonTerminalBlocks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dir := t.TempDir()
	srv := startTestServer(t, Options{
		StateDir:        dir,
		RestoreSessions: true,
	})

	cli, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cli.Close()

	sv, err := cli.CreateSession(ctx, client.CreateSessionParams{
		Label:   "Flagship",
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	blkID := sv.Windows[0].FocusedBlockID

	// 1. Synchronous weft.terminal.exec returns exact output & exit code.
	rawExec, err := cli.RawCall(ctx, "weft.terminal.exec", sv.SessionID, map[string]any{
		"block_id":    blkID,
		"command":     "echo flagship-ok; exit 0",
		"timeout_sec": 10,
	})
	if err != nil {
		t.Fatalf("weft.terminal.exec: %v", err)
	}
	var execRes struct {
		Output   string `json:"output"`
		ExitCode int    `json:"exit_code"`
	}
	_ = json.Unmarshal(rawExec, &execRes)
	if execRes.ExitCode != 0 || !strings.Contains(execRes.Output, "flagship-ok") {
		t.Fatalf("unexpected exec result: %+v", execRes)
	}

	// Non-zero exit code preserved.
	rawFail, err := cli.RawCall(ctx, "weft.terminal.exec", sv.SessionID, map[string]any{
		"block_id": blkID,
		"command":  "(exit 7)",
	})
	if err != nil {
		t.Fatalf("weft.terminal.exec non-zero: %v", err)
	}
	_ = json.Unmarshal(rawFail, &execRes)
	if execRes.ExitCode != 7 {
		t.Fatalf("expected exit_code 7, got %+v", execRes)
	}

	// 2. Prompt Queue: while blocked, submitNow refuses and normal submit queues; transitions to done flush it.
	if err := cli.TerminalWrite(ctx, sv.SessionID, blkID, []byte("printf '\\033]26;agent=claude;state=awaiting;message=Approve?\\007'\r")); err != nil {
		t.Fatalf("emit OSC 26 awaiting: %v", err)
	}
	waitUntil(t, 4*time.Second, "OSC 26 blocked state", func() bool {
		raw, err := cli.RawCall(ctx, client.MethodTerminalProgramStatus, sv.SessionID, map[string]any{"block_id": blkID})
		if err != nil {
			return false
		}
		var st protocol.ProgramStatus
		_ = json.Unmarshal(raw, &st)
		return st.State == protocol.ProgramStateBlocked
	})

	// submitNow must be refused while blocked.
	if _, err := cli.RawCall(ctx, "weft.terminal.queue_prompt", sv.SessionID, map[string]any{
		"block_id": blkID,
		"text":     "echo should-not-run",
		"now":      true,
	}); err == nil {
		t.Fatalf("expected submitNow to fail while pane is blocked")
	}

	// Normal submit queues safely.
	rawQ, err := cli.RawCall(ctx, "weft.terminal.queue_prompt", sv.SessionID, map[string]any{
		"block_id": blkID,
		"text":     "echo QUEUED_FLUSHED_OK",
	})
	if err != nil {
		t.Fatalf("queue_prompt: %v", err)
	}
	if !strings.Contains(string(rawQ), `"queued"`) {
		t.Fatalf("expected queued status, got %s", rawQ)
	}

	// Transitioning to done auto-flushes the queued prompt into the pane.
	if err := cli.TerminalWrite(ctx, sv.SessionID, blkID, []byte("printf '\\033]26;agent=claude;state=done;message=Ready\\007'\r")); err != nil {
		t.Fatalf("emit OSC 26 done: %v", err)
	}
	waitUntil(t, 4*time.Second, "queued prompt flushed and executed", func() bool {
		res, err := cli.TerminalFormat(ctx, sv.SessionID, blkID, client.TerminalFormatParams{Format: "plain", Scrollback: true})
		return err == nil && strings.Contains(res.Content, "QUEUED_FLUSHED_OK")
	})

	// 3. Multi-agent messaging / inbox.
	if _, err := cli.RawCall(ctx, "agent.message", sv.SessionID, map[string]any{
		"target_id": blkID,
		"from":      "reviewer-agent",
		"text":      "Please check edge case in parser.go",
	}); err != nil {
		t.Fatalf("agent.message: %v", err)
	}
	rawInbox, err := cli.RawCall(ctx, "agent.inbox", "", map[string]any{
		"block_id":    blkID,
		"unread_only": true,
		"mark_read":   true,
	})
	if err != nil {
		t.Fatalf("agent.inbox: %v", err)
	}
	if !strings.Contains(string(rawInbox), "Please check edge case in parser.go") {
		t.Fatalf("expected message in inbox, got %s", rawInbox)
	}

	// 4. Built-in non-terminal panes: Browser, Markdown, Diff, File.
	browserBlk, err := cli.NewSplit(ctx, sv.SessionID, client.NewSplitParams{
		Direction: "right",
		Label:     "Preview",
		Flavor:    "browser",
		Args:      map[string]any{"url": "http://127.0.0.1:4321"},
	})
	if err != nil {
		t.Fatalf("spawn browser split: %v", err)
	}
	if browserBlk.Flavor != "browser" || browserBlk.URL != "http://127.0.0.1:4321" {
		t.Fatalf("unexpected browser block: %+v", browserBlk)
	}

	mdPath := filepath.Join(dir, "README.md")
	_ = os.WriteFile(mdPath, []byte("# Hello Weft\n\nBuilt-in preview.\n"), 0o644)
	mdBlk, err := cli.NewSplit(ctx, sv.SessionID, client.NewSplitParams{
		Direction: "below",
		Label:     "README.md",
		Flavor:    "markdown",
		Args:      map[string]any{"path": mdPath},
	})
	if err != nil {
		t.Fatalf("spawn markdown split: %v", err)
	}
	rawMD, err := cli.RawCall(ctx, "weft.markdown.read", sv.SessionID, map[string]any{"block_id": mdBlk.BlockID})
	if err != nil || !strings.Contains(string(rawMD), "Hello Weft") {
		t.Fatalf("weft.markdown.read failed: err=%v raw=%s", err, rawMD)
	}

	diffBlk, err := cli.NewSplit(ctx, sv.SessionID, client.NewSplitParams{
		Direction: "below",
		Label:     "Diff",
		Flavor:    "diff",
		Args:      map[string]any{"source": "unstaged", "patch": "@@ -1 +1 @@\n-old\n+new\n"},
	})
	if err != nil {
		t.Fatalf("spawn diff split: %v", err)
	}
	rawDiff, err := cli.RawCall(ctx, "weft.diff.read", sv.SessionID, map[string]any{"block_id": diffBlk.BlockID})
	if err != nil || !strings.Contains(string(rawDiff), "+new") {
		t.Fatalf("weft.diff.read failed: err=%v raw=%s", err, rawDiff)
	}

	// 5. Workspace Recipe save & open.
	if _, err := cli.RawCall(ctx, "recipe.save", sv.SessionID, map[string]any{
		"name":        "e2e-layout",
		"description": "Saved from E2E",
	}); err != nil {
		t.Fatalf("recipe.save: %v", err)
	}
	rawOpened, err := cli.RawCall(ctx, "recipe.open", sv.SessionID, map[string]any{
		"name":        "e2e-layout",
		"new_session": true,
	})
	if err != nil || !strings.Contains(string(rawOpened), `"e2e-layout"`) {
		t.Fatalf("recipe.open failed: err=%v raw=%s", err, rawOpened)
	}
}
