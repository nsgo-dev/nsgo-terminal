package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/osc"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func TestIdentifyFromCommandAndTitle(t *testing.T) {
	cmdCases := []struct {
		cmd  string
		want Kind
	}{
		{"claude --resume abc", KindClaude},
		{"ANTHROPIC_API_KEY=x npx @anthropic-ai/claude-code", KindClaude},
		{"codex --model o3", KindCodex},
		{"npx -y @openai/codex@latest", KindCodex},
		{"gemini", KindGemini},
		{"opencode .", KindOpenCode},
		{"uvx aider --model sonnet", KindAider},
		{"goose session start", KindGoose},
		{"amp", KindAmp},
		{"cursor-agent", KindCursor},
		{"go test ./...", KindUnknown},
	}
	for _, tc := range cmdCases {
		got, ok := IdentifyFromCommand(tc.cmd)
		if tc.want == KindUnknown {
			if ok {
				t.Fatalf("IdentifyFromCommand(%q) = %q, want no match", tc.cmd, got.Kind)
			}
			continue
		}
		if !ok || got.Kind != tc.want {
			t.Fatalf("IdentifyFromCommand(%q) = (%q, %v), want %q", tc.cmd, got.Kind, ok, tc.want)
		}
	}

	titleCases := []struct {
		title string
		want  Kind
	}{
		{"⠋ Claude Code", KindClaude},
		{"✳ Claude Code", KindClaude},
		{"codex — ~/repo", KindCodex},
		{"✦ Gemini", KindGemini},
		{"opencode", KindOpenCode},
		{"aider: main.go", KindAider},
	}
	for _, tc := range titleCases {
		got, ok := IdentifyFromTitle(tc.title)
		if !ok || got.Kind != tc.want {
			t.Fatalf("IdentifyFromTitle(%q) = (%q, %v), want %q", tc.title, got.Kind, ok, tc.want)
		}
	}
}

func TestDetectorClaudeCodeLifecycle(t *testing.T) {
	var events []protocol.ProgramStatus
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	d := NewDetector(func(st protocol.ProgramStatus) {
		events = append(events, st)
	})
	d.nowFunc = func() time.Time { return now }

	// 1. User launches Claude Code (OSC 133;C).
	d.FeedCommandMark(MarkOutputStart, "claude", 0, false)
	if len(events) != 1 || events[0].State != protocol.ProgramStateWorking || events[0].ID != "claude" {
		t.Fatalf("step 1: got %+v", events)
	}

	// 2. Rapid title spinner frames do not spam duplicate working events.
	d.FeedTitle("⠋ Claude Code")
	d.FeedTitle("⠙ Claude Code")
	d.FeedTitle("⠹ Claude Code")
	if len(events) != 1 {
		t.Fatalf("expected spinner frames to debounce, got %d events", len(events))
	}

	// 3. Claude requests tool permission in raw ANSI-styled PTY output -> Blocked.
	d.FeedOutput([]byte("\x1b[1;33mDo you want to proceed?\x1b[0m\r\n1. Yes, allow once\r\n"))
	if len(events) != 2 || events[1].State != protocol.ProgramStateBlocked {
		t.Fatalf("step 3 blocked: got %+v", events)
	}

	// 4. User hits Enter to approve -> Working again.
	d.FeedInput([]byte("\r"))
	if len(events) != 3 || events[2].State != protocol.ProgramStateWorking {
		t.Fatalf("step 4 resume working: got %+v", events)
	}

	// 5. Claude finishes turn (steady '✳' title) -> Done.
	d.FeedTitle("✳ Claude Code")
	if len(events) != 4 || events[3].State != protocol.ProgramStateDone {
		t.Fatalf("step 5 done: got %+v", events)
	}

	// 6. Explicit OSC 7501 hook takes precedence over heuristics during grace window.
	d.FeedExplicitStatus(protocol.ProgramStatus{State: protocol.ProgramStateBlocked, Message: "Hook approval"})
	if len(events) != 5 || events[4].State != protocol.ProgramStateBlocked || events[4].Message != "Hook approval" {
		t.Fatalf("step 6 explicit hook: got %+v", events)
	}
	d.FeedTitle("⠋ Claude Code") // Ignored while explicit grace is active.
	if len(events) != 5 {
		t.Fatalf("heuristic should yield during explicit grace window, got %+v", events)
	}

	// 7. Process exits cleanly (OSC 133;D) -> Done & agent cleared.
	now = now.Add(20 * time.Second)
	d.FeedCommandMark(MarkCommandEnd, "claude", 0, true)
	if _, ok := d.ActiveAgent(); ok {
		t.Fatal("expected active agent cleared after command exit")
	}
}

func TestCodexNativeStatusSurvivesRedraws(t *testing.T) {
	now := time.Now()
	d := NewDetector(nil)
	d.nowFunc = func() time.Time { return now }
	p := osc.NewParser(osc.Callbacks{OnStatus: d.FeedExplicitStatus, OnTitle: d.FeedTitle})
	feed := func(output string) {
		p.Feed([]byte(output))
		d.FeedOutput([]byte(output))
	}
	check := func(state string) {
		t.Helper()
		if st := d.Status(); st.State != state || st.ID != "codex" || st.Label != "Codex" {
			t.Fatalf("want Codex %s, got %+v", state, st)
		}
	}
	feed("OpenAI Codex\r\nWorking (4s • Esc to interrupt)\r\n\x1b]0;⠋ Review | project\x07")
	check("working")
	feed("\x1b]7501;state=done:app=codex\x1b\\\x1b]0;Review | project\x07")
	check("done")
	now = now.Add(time.Minute)
	d.FeedNotification(protocol.TerminalNotification{Title: "Codex", Body: "Needs attention"})
	d.FeedOSC9Progress(protocol.ProgramStatus{State: "working"})
	feed("\x1b[0m")
	check("done")
	feed("\x1b]7501;state=idle:app=codex\x1b\\")
	check("idle")
	d.FeedInput([]byte("\r"))
	feed("\x1b]7501;state=working:app=codex\x1b\\")
	now = now.Add(time.Minute)
	d.FeedBell()
	feed("› Type your message\r\n")
	check("working")
	feed("\x1b]7501;state=blocked:app=codex:kind=question\x1b\\")
	d.FeedInput([]byte("y"))
	check("blocked")
	feed("\x1b]7501;state=error:app=codex\x1b\\")
	d.FeedTitle("⠋ Review | project")
	check("error")
	feed("\x1b]7501;state=clear\x1b\\")
	if st := d.Status(); st.State != "idle" {
		t.Fatalf("clear: %+v", st)
	}
	d.FeedTitle("⠙ Claude Code")
	if st := d.Status(); st.State != "working" || st.ID != "claude" {
		t.Fatalf("other agent after Codex exit: %+v", st)
	}
}

func TestCodexNativePrecedenceOverLegacyHookAndDialogClear(t *testing.T) {
	now := time.Now()
	d := NewDetector(nil)
	d.nowFunc = func() time.Time { return now }
	p := osc.NewParser(osc.Callbacks{OnStatus: d.FeedExplicitStatus, OnTitle: d.FeedTitle})
	feed := func(output string) {
		p.Feed([]byte(output))
		d.FeedOutput([]byte(output))
	}

	// Pre-native banner + working text followed by native done.
	feed("OpenAI Codex\r\nWorking (4s • Esc to interrupt)\r\n")
	feed("\x1b]7501;state=done:app=Codex\x1b\\")

	// Legacy `weft status done --agent codex '<json>'` notify hook arrives asynchronously:
	// must not drop native Codex mode or overwrite message with hook JSON.
	d.FeedExplicitStatus(protocol.ProgramStatus{
		State:   protocol.ProgramStateDone,
		ID:      "codex",
		Label:   "Codex",
		Message: `{"type":"agent-turn-complete"}`,
	})
	now = now.Add(time.Minute)
	feed("\x1b[0m")
	if st := d.Status(); st.State != protocol.ProgramStateDone || st.App != "codex" || st.Message != "" {
		t.Fatalf("legacy hook broke native done status: %+v", st)
	}

	// Late legacy notify hook arriving after next turn started must not revert working to done.
	feed("\x1b]7501;state=working:app=codex\x1b\\")
	d.FeedExplicitStatus(protocol.ProgramStatus{
		State: protocol.ProgramStateDone,
		ID:    "codex",
		Label: "Codex",
	})
	if st := d.Status(); st.State != protocol.ProgramStateWorking || st.App != "codex" {
		t.Fatalf("late legacy hook overwrote working: %+v", st)
	}

	// Dialog-scoped clear clears only the matching dialog without exiting native Codex mode.
	feed("\x1b]7501;state=blocked:app=codex:kind=permission:id=dialog-1\x1b\\")
	if st := d.Status(); st.State != protocol.ProgramStateBlocked || st.ID != "dialog-1" || st.Label != "Codex" {
		t.Fatalf("blocked dialog: %+v", st)
	}
	feed("\x1b]7501;state=clear:id=dialog-2\x1b\\")
	if st := d.Status(); st.State != protocol.ProgramStateBlocked || st.ID != "dialog-1" {
		t.Fatalf("mismatched dialog clear should be ignored: %+v", st)
	}
	feed("\x1b]7501;state=clear:id=dialog-1\x1b\\")
	if st := d.Status(); st.State != protocol.ProgramStateIdle || st.App != "codex" || st.ID != "codex" || st.Label != "Codex" {
		t.Fatalf("matching dialog clear should keep native Codex idle: %+v", st)
	}
	// Redraws after dialog clear still must not override native Codex.
	feed("Working (4s • Esc to interrupt)\r\n")
	if st := d.Status(); st.State != protocol.ProgramStateIdle || st.App != "codex" {
		t.Fatalf("redraw after dialog clear should not override native Codex: %+v", st)
	}

	// Shell reclaiming window title exits native Codex even from idle.
	d.FeedTitle("zsh — ~/repo")
	if st := d.Status(); st.State != protocol.ProgramStateIdle || st.App != "" {
		t.Fatalf("shell title should clear native Codex: %+v", st)
	}
	if _, ok := d.ActiveAgent(); ok {
		t.Fatal("expected activeAgent cleared after shell title")
	}
}

func TestDetectorCodexAndAiderZeroConfig(t *testing.T) {
	var last protocol.ProgramStatus
	d := NewDetector(func(st protocol.ProgramStatus) { last = st })

	// Codex banner in raw output + working + approval prompt.
	d.FeedOutput([]byte("\x1b[36mOpenAI Codex\x1b[0m v0.42\r\nWorking (12s • Esc to interrupt)\r\n"))
	if last.ID != "codex" || last.State != protocol.ProgramStateWorking {
		t.Fatalf("codex working: got %+v", last)
	}
	d.FeedOutput([]byte("Would you like to run `rm -rf build`?\r\n"))
	if last.State != protocol.ProgramStateBlocked {
		t.Fatalf("codex approval blocked: got %+v", last)
	}

	// Aider zero-config detection via command mark + edit completion.
	d2 := NewDetector(func(st protocol.ProgramStatus) { last = st })
	d2.FeedCommandMark(MarkOutputStart, "aider main.go", 0, false)
	d2.FeedOutput([]byte("Applied edit to main.go\r\n> \r\n"))
	if last.ID != "aider" || last.State != protocol.ProgramStateDone {
		t.Fatalf("aider done: got %+v", last)
	}
}

func TestInstallHooksIdempotent(t *testing.T) {
	tmp := t.TempDir()

	// Claude JSON merge preserves existing keys and is idempotent.
	claudePath := filepath.Join(tmp, "claude_settings.json")
	if err := os.WriteFile(claudePath, []byte(`{"theme":"dark","hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo hi"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res1, err := InstallHooks(KindClaude, InstallOptions{Path: claudePath, WeftBin: "weft"})
	if err != nil {
		t.Fatalf("InstallHooks claude 1: %v", err)
	}
	if !res1.Changed {
		t.Fatal("expected first install to report Changed=true")
	}
	if !strings.Contains(res1.Preview, `"theme": "dark"`) || !strings.Contains(res1.Preview, "echo hi") {
		t.Fatalf("existing settings/hooks must be preserved:\n%s", res1.Preview)
	}
	res2, err := InstallHooks(KindClaude, InstallOptions{Path: claudePath, WeftBin: "weft"})
	if err != nil {
		t.Fatalf("InstallHooks claude 2: %v", err)
	}
	if res2.Changed {
		t.Fatal("expected second install to be idempotent (Changed=false)")
	}

	// Codex TOML install preserves custom config and is idempotent.
	codexPath := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(codexPath, []byte("model = \"o3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cres1, err := InstallHooks(KindCodex, InstallOptions{Path: codexPath, WeftBin: "weft"})
	if err != nil || !cres1.Changed {
		t.Fatalf("InstallHooks codex 1: res=%+v err=%v", cres1, err)
	}
	cres2, err := InstallHooks(KindCodex, InstallOptions{Path: codexPath, WeftBin: "weft"})
	if err != nil || cres2.Changed {
		t.Fatalf("InstallHooks codex 2 should be idempotent: res=%+v err=%v", cres2, err)
	}

	// Gemini JSON dry-run does not create file.
	geminiPath := filepath.Join(tmp, "gemini_settings.json")
	gres, err := InstallHooks(KindGemini, InstallOptions{Path: geminiPath, DryRun: true})
	if err != nil || !gres.Changed || !gres.DryRun {
		t.Fatalf("InstallHooks gemini dry-run: res=%+v err=%v", gres, err)
	}
	if _, err := os.Stat(geminiPath); !os.IsNotExist(err) {
		t.Fatal("dry-run must not write file")
	}

	// InspectHooks & UninstallHooks preserve custom user hooks and settings.
	if st := InspectHooks(KindClaude, InstallOptions{Path: claudePath}); !st.Installed || !st.ConfigExists {
		t.Fatalf("expected claude hooks installed, got %+v", st)
	}
	if !strings.Contains(res1.Preview, "permission_prompt|elicitation_dialog") {
		t.Fatalf("expected claude Notification matcher in hook config:\n%s", res1.Preview)
	}
	uRes, err := UninstallHooks(KindClaude, InstallOptions{Path: claudePath})
	if err != nil || !uRes.Changed {
		t.Fatalf("UninstallHooks claude: res=%+v err=%v", uRes, err)
	}
	if !strings.Contains(uRes.Preview, "echo hi") || strings.Contains(uRes.Preview, "weft status") {
		t.Fatalf("uninstall should keep user hook and remove weft hooks:\n%s", uRes.Preview)
	}
	if st := InspectHooks(KindClaude, InstallOptions{Path: claudePath}); st.Installed {
		t.Fatalf("expected claude hooks uninstalled, got %+v", st)
	}

	cuRes, err := UninstallHooks(KindCodex, InstallOptions{Path: codexPath})
	if err != nil || !cuRes.Changed {
		t.Fatalf("UninstallHooks codex: res=%+v err=%v", cuRes, err)
	}
	if !strings.Contains(cuRes.Preview, `model = "o3"`) || strings.Contains(cuRes.Preview, "notify") {
		t.Fatalf("codex uninstall should preserve model setting and remove weft notify:\n%s", cuRes.Preview)
	}
}

func TestDFABannerAndCueParity(t *testing.T) {
	bannerCases := []struct {
		text string
		want Kind
	}{
		{"Welcome to Claude Code v1.2", KindClaude},
		{"OPENAI CODEX CLI", KindCodex},
		{"Google Gemini CLI", KindGemini},
		{"opencode v0.2 — press Ctrl+P for palette", KindOpenCode},
		{"opencode v0.2 without shortcut", KindUnknown},
		{"Aider v0.80.0 (https://aider.chat)", KindAider},
		{"Starting Goose session...", KindGoose},
		{"normal shell output without agent banner", KindUnknown},
	}
	for _, tc := range bannerCases {
		got, ok := IdentifyFromText(tc.text)
		if tc.want == KindUnknown {
			if ok {
				t.Fatalf("IdentifyFromText(%q) = %q, want no match", tc.text, got.Kind)
			}
		} else if !ok || got.Kind != tc.want {
			t.Fatalf("IdentifyFromText(%q) = (%q, %v), want %q", tc.text, got.Kind, ok, tc.want)
		}
	}

	cueCases := []struct {
		tail     string
		curState string
		kind     Kind
		want     string
	}{
		{"Do you want to proceed?\n1. Yes", protocol.ProgramStateWorking, KindClaude, protocol.ProgramStateBlocked},
		{"Press Enter to confirm", protocol.ProgramStateWorking, KindClaude, protocol.ProgramStateBlocked},
		{"Thinking… (esc to interrupt)", protocol.ProgramStateIdle, KindClaude, protocol.ProgramStateWorking},
		{"Generating...\nline 2", protocol.ProgramStateIdle, KindClaude, protocol.ProgramStateWorking},
		{"APIError: Rate limit exceeded", protocol.ProgramStateWorking, KindClaude, protocol.ProgramStateError},
		{"Total cost: $0.04\n❯ ", protocol.ProgramStateWorking, KindClaude, protocol.ProgramStateDone},
		{"Applied edit to foo.go\n> ", protocol.ProgramStateWorking, KindAider, protocol.ProgramStateDone},
		{"Blocked takes priority over Thinking…\nAllow once", protocol.ProgramStateWorking, KindClaude, protocol.ProgramStateBlocked},
		{"just normal log output", protocol.ProgramStateWorking, KindClaude, ""},
	}
	for _, tc := range cueCases {
		got, _ := classifyAgentOutputBytes(tc.kind, []byte(tc.tail), tc.curState)
		if got != tc.want {
			t.Fatalf("classifyAgentOutputBytes(%q) = %q, want %q", tc.tail, got, tc.want)
		}
	}
}

func TestDetectorNotificationAndChunkedUTF8Stripping(t *testing.T) {
	var events []protocol.ProgramStatus
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	d := NewDetector(func(st protocol.ProgramStatus) {
		events = append(events, st)
	})
	d.nowFunc = func() time.Time { return now }

	// Feed 1 byte at a time across CSI, OSC, and multibyte UTF-8 spinner/text.
	stream := []byte("\x1b]0;Claude Code\x07\x1b[1;36mOpenAI Codex\x1b[0m \x1b[33m•\x1b[0m Working (2s • Esc to interrupt)\r\n")
	for i := range stream {
		d.FeedOutput(stream[i : i+1])
	}
	if st := d.Status(); st.ID != "codex" || st.State != protocol.ProgramStateWorking {
		t.Fatalf("chunked UTF-8/ANSI stream status = %+v", st)
	}

	// Notification classification via Aho-Corasick.
	cases := []struct {
		body string
		want string
	}{
		{"Permission required to run command", protocol.ProgramStateBlocked},
		{"Build failure in pkg/server", protocol.ProgramStateError},
		{"Task finished successfully", protocol.ProgramStateDone},
	}
	for _, tc := range cases {
		d.FeedNotification(protocol.TerminalNotification{Title: "Codex", Body: tc.body})
		if got := d.Status().State; got != tc.want {
			t.Fatalf("FeedNotification(%q) state = %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestAppendStrippedBulkVsBytewiseParity(t *testing.T) {
	stream := []byte(
		"\x1b]0;Claude Code\x07" +
			"\x1b[38;2;120;180;255m终端性能测试\x1b[0m \x1b[?25l\x1b[1 q" +
			"\x1b]8;;file:///workspace/a.go\x1b\\a.go\x1b]8;;\x1b\\ ✓\r\n\r\n" +
			"\x1b[1;32mPASS\x1b[0m\tpkg/agent\r" +
			"quote \xe2\x80\x9chi\xe2\x80\x9d \x1b]7501;working\x07done\n",
	)
	dBulk := NewDetector(nil)
	dByte := NewDetector(nil)

	dBulk.appendStrippedLocked(stream)
	for i := range stream {
		dByte.appendStrippedLocked(stream[i : i+1])
	}
	if string(dBulk.recentBuf) != string(dByte.recentBuf) {
		t.Fatalf("stripped mismatch:\n bulk=%q\n byte=%q", dBulk.recentBuf, dByte.recentBuf)
	}
	if dBulk.ansiState != dByte.ansiState || dBulk.utf8Rem != dByte.utf8Rem {
		t.Fatalf("state mismatch: bulk=(%d,%d) byte=(%d,%d)", dBulk.ansiState, dBulk.utf8Rem, dByte.ansiState, dByte.utf8Rem)
	}
}

func TestFeedTitleCacheAndShellReclaimEdgeCases(t *testing.T) {
	d := NewDetector(nil)
	// Spinner rotation on the same title body must stay working with Claude.
	for _, title := range []string{"⠋ Claude Code", "⠙ Claude Code", "⠹ Claude Code"} {
		d.FeedTitle(title)
		if info, ok := d.ActiveAgent(); !ok || info.Kind != KindClaude {
			t.Fatalf("after %q: active=(%+v, %v), want claude", title, info, ok)
		}
		if st := d.Status(); st.State != protocol.ProgramStateWorking {
			t.Fatalf("after %q: state=%q, want working", title, st.State)
		}
	}
	// Steady '✳' marks completion.
	d.FeedTitle("✳ Claude Code")
	if st := d.Status(); st.State != protocol.ProgramStateDone {
		t.Fatalf("steady star title state=%q, want done", st.State)
	}
	// Leading spinner before "zsh" is NOT a shell title, but plain "zsh" immediately after
	// shares the same stripped body "zsh" and MUST reclaim back to idle.
	d.FeedTitle("⠋ zsh")
	if _, ok := d.ActiveAgent(); !ok {
		t.Fatal("expected spinner-prefixed zsh title not to clear active agent")
	}
	d.FeedTitle("zsh")
	if _, ok := d.ActiveAgent(); ok {
		t.Fatal("expected plain shell title 'zsh' to clear active agent")
	}
	if st := d.Status(); st.State != protocol.ProgramStateIdle {
		t.Fatalf("after shell reclaim: state=%q, want idle", st.State)
	}
	// Gemini star prefix with generic title body vs same body without star.
	d.FeedTitle("✦ workspace")
	if info, ok := d.ActiveAgent(); !ok || info.Kind != KindGemini {
		t.Fatalf("gemini star title: active=(%+v, %v), want gemini", info, ok)
	}
}
