package osc

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

var fixedTime = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

func newTestParser(cb Callbacks) *Parser {
	p := NewParser(cb)
	p.nowFunc = func() time.Time { return fixedTime }
	return p
}

func feedOneByteAtATime(p *Parser, data []byte) {
	for i := range data {
		p.Feed(data[i : i+1])
	}
}

func TestOSC7501CodexLifecycle(t *testing.T) {
	var got []protocol.ProgramStatus
	p := newTestParser(Callbacks{OnStatus: func(st protocol.ProgramStatus) { got = append(got, st) }})
	for _, state := range []string{"idle", "working", "blocked", "done", "error"} {
		feedOneByteAtATime(p, []byte("\x1b]7501;state="+state+":app=codex\x1b\\"))
	}
	feedOneByteAtATime(p, []byte("\x1b]7501;state=blocked:app=codex:kind=permission:id=dialog-1\x1b\\\x1b]7501;state=clear:id=dialog-1\x1b\\"))
	feedOneByteAtATime(p, []byte("\x1b]7501;state=working;message=remote:port=22\x07\x1b]7501;state=done,message=time:12:30\x07"))
	feedOneByteAtATime(p, []byte("\x1b]7501;state=blocked:app=codex:message=Allow, once; now\x1b\\\x1b]7501;app=codex:state=done\x1b\\\x1b]7501;STATE=working:app=Codex\x1b\\"))
	want := []string{"idle", "working", "blocked", "done", "error", "blocked", "idle", "working", "done", "blocked", "done", "working"}
	if len(got) != len(want) {
		t.Fatalf("got %d reports, want %d: %+v", len(got), len(want), got)
	}
	for i, state := range want {
		if got[i].State != state {
			t.Fatalf("report %d: got %+v, want %s", i, got[i], state)
		}
	}
	if got[5].App != "codex" || got[5].Message != "permission" || got[6].App != "" {
		t.Fatalf("lost Codex app or blocking reason: %+v", got[5:7])
	}
	if got[5].ID != "dialog-1" || got[6].ID != "dialog-1" || got[7].Message != "remote:port=22" || got[8].Message != "time:12:30" {
		t.Fatalf("lost dialog IDs or message delimiters: %+v", got[5:9])
	}
	if got[9].App != "codex" || got[9].Message != "Allow, once; now" || got[10].App != "codex" || got[11].App != "Codex" {
		t.Fatalf("colon-delimited edge cases mismatch: %+v", got[9:])
	}
}

func TestOSC7501AllFormats(t *testing.T) {
	var got []protocol.ProgramStatus
	p := newTestParser(Callbacks{
		OnStatus: func(s protocol.ProgramStatus) { got = append(got, s) },
	})

	stream := strings.Join([]string{
		// Key-value semicolon with BEL
		"\x1b]7501;state=working;message=Running tests;progress=0.5;id=agent-1;label=Claude\x07",
		// Key-value comma with ST
		"\x1b]7501;state=blocked,message=Need input,progress=75%,id=agent-2,label=Codex\x1b\\",
		// Shorthand state-only and state+message
		"\x1b]7501;working\x07",
		"\x1b]7501;blocked;Waiting for approval\x1b\\",
		"\x1b]7501;idle\x07",
		"\x1b]7501;done\x07",
		"\x1b]7501;error;Build failed\x07",
		"\x1b]7501;clear\x07",
		// JSON payload
		"\x1b]7501;{\"state\":\"working\",\"id\":\"j1\",\"label\":\"Agent\",\"message\":\"Compiling\",\"progress\":0.4}\x1b\\",
	}, "normal output \x1b[32mgreen\x1b[0m 中文\u201d ")

	// Feed 1 byte at a time to exercise every state transition across chunk boundaries.
	feedOneByteAtATime(p, []byte(stream))

	if len(got) != 9 {
		t.Fatalf("got %d status events, want 9: %+v", len(got), got)
	}

	if got[0].State != protocol.ProgramStateWorking || got[0].Message != "Running tests" ||
		got[0].ID != "agent-1" || got[0].Label != "Claude" ||
		got[0].Progress == nil || math.Abs(*got[0].Progress-0.5) > 1e-9 || !got[0].UpdatedAt.Equal(fixedTime) {
		t.Fatalf("event 0 mismatch: %+v", got[0])
	}
	if got[1].State != protocol.ProgramStateBlocked || got[1].Message != "Need input" ||
		got[1].ID != "agent-2" || got[1].Label != "Codex" ||
		got[1].Progress == nil || math.Abs(*got[1].Progress-0.75) > 1e-9 {
		t.Fatalf("event 1 mismatch: %+v", got[1])
	}
	if got[2].State != protocol.ProgramStateWorking || got[2].Message != "" {
		t.Fatalf("event 2 mismatch: %+v", got[2])
	}
	if got[3].State != protocol.ProgramStateBlocked || got[3].Message != "Waiting for approval" {
		t.Fatalf("event 3 mismatch: %+v", got[3])
	}
	if got[4].State != protocol.ProgramStateIdle {
		t.Fatalf("event 4 mismatch: %+v", got[4])
	}
	if got[5].State != protocol.ProgramStateDone {
		t.Fatalf("event 5 mismatch: %+v", got[5])
	}
	if got[6].State != protocol.ProgramStateError || got[6].Message != "Build failed" {
		t.Fatalf("event 6 mismatch: %+v", got[6])
	}
	if got[7].State != protocol.ProgramStateIdle {
		t.Fatalf("event 7 (clear) mismatch: %+v", got[7])
	}
	if got[8].State != protocol.ProgramStateWorking || got[8].ID != "j1" || got[8].Label != "Agent" ||
		got[8].Message != "Compiling" || got[8].Progress == nil || math.Abs(*got[8].Progress-0.4) > 1e-9 {
		t.Fatalf("event 8 (JSON) mismatch: %+v", got[8])
	}
}

func TestOSC7577ResumeRecords(t *testing.T) {
	var got []protocol.ResumeRecord
	p := newTestParser(Callbacks{
		OnResume: func(r protocol.ResumeRecord) { got = append(got, r) },
	})

	stream := "" +
		"\x1b]7577;{\"command\":[\"claude\",\"--resume\",\"abc\"],\"dir\":\"/Users/alice/proj\",\"env\":{\"TERM\":\"xterm-256color\"},\"chosen\":true,\"trusted\":true}\x07" +
		"\x1b]7577;command=vim \"my file.go\";dir=/tmp/work;env.FOO=bar;env=BAZ=qux;chosen=1;trusted=false\x1b\\"

	feedOneByteAtATime(p, []byte(stream))

	if len(got) != 2 {
		t.Fatalf("got %d resume records, want 2", len(got))
	}

	want0 := protocol.ResumeRecord{
		Command:   []string{"claude", "--resume", "abc"},
		Dir:       "/Users/alice/proj",
		Env:       map[string]string{"TERM": "xterm-256color"},
		Chosen:    true,
		Trusted:   true,
		UpdatedAt: fixedTime,
	}
	if !reflect.DeepEqual(got[0], want0) {
		t.Fatalf("resume 0 = %#v, want %#v", got[0], want0)
	}

	want1 := protocol.ResumeRecord{
		Command:   []string{"vim", "my file.go"},
		Dir:       "/tmp/work",
		Env:       map[string]string{"FOO": "bar", "BAZ": "qux"},
		Chosen:    true,
		Trusted:   false,
		UpdatedAt: fixedTime,
	}
	if !reflect.DeepEqual(got[1], want1) {
		t.Fatalf("resume 1 = %#v, want %#v", got[1], want1)
	}
}

func TestOSC9And777NotificationsAndProgress(t *testing.T) {
	var notifs []protocol.TerminalNotification
	var statuses []protocol.ProgramStatus

	p := newTestParser(Callbacks{
		OnNotification: func(n protocol.TerminalNotification) { notifs = append(notifs, n) },
		OnStatus:       func(s protocol.ProgramStatus) { statuses = append(statuses, s) },
	})

	stream := "" +
		"\x1b]9;Build finished!\x07" +
		"\x1b]9;4;1;50\x07" +
		"\x1b]9;4;3\x1b\\" +
		"\x1b]9;4;2;80\x07" +
		"\x1b]9;4;4;60\x07" +
		"\x1b]9;4;0\x07" +
		"\x1b]777;notify;Tests Passed;All 42 unit tests succeeded\x1b\\"

	feedOneByteAtATime(p, []byte(stream))

	if len(notifs) != 2 {
		t.Fatalf("got %d notifications, want 2: %+v", len(notifs), notifs)
	}
	if notifs[0].Title != "" || notifs[0].Body != "Build finished!" || !notifs[0].Timestamp.Equal(fixedTime) {
		t.Fatalf("notif 0 mismatch: %+v", notifs[0])
	}
	if notifs[1].Title != "Tests Passed" || notifs[1].Body != "All 42 unit tests succeeded" {
		t.Fatalf("notif 1 mismatch: %+v", notifs[1])
	}

	if len(statuses) != 5 {
		t.Fatalf("got %d progress statuses, want 5: %+v", len(statuses), statuses)
	}
	if statuses[0].State != protocol.ProgramStateWorking || statuses[0].Progress == nil || math.Abs(*statuses[0].Progress-0.5) > 1e-9 {
		t.Fatalf("progress 0 mismatch: %+v", statuses[0])
	}
	if statuses[1].State != protocol.ProgramStateWorking || statuses[1].Progress != nil {
		t.Fatalf("progress 1 (indeterminate) mismatch: %+v", statuses[1])
	}
	if statuses[2].State != protocol.ProgramStateError || statuses[2].Progress == nil || math.Abs(*statuses[2].Progress-0.8) > 1e-9 {
		t.Fatalf("progress 2 mismatch: %+v", statuses[2])
	}
	if statuses[3].State != protocol.ProgramStateBlocked || statuses[3].Progress == nil || math.Abs(*statuses[3].Progress-0.6) > 1e-9 {
		t.Fatalf("progress 3 mismatch: %+v", statuses[3])
	}
	if statuses[4].State != protocol.ProgramStateIdle {
		t.Fatalf("progress 4 mismatch: %+v", statuses[4])
	}
}

func TestOSC7DirAndOSC02Title(t *testing.T) {
	var dirs []string
	var titles []string
	p := newTestParser(Callbacks{
		OnDir:   func(d string) { dirs = append(dirs, d) },
		OnTitle: func(title string) { titles = append(titles, title) },
	})

	stream := "" +
		"\x1b]7;file://macbook.local/Users/alice/My%20Projects/%E6%B5%8B%E8%AF%95\x07" +
		"\x1b]7;file:///tmp/plain\x1b\\" +
		"\x1b]0;zsh — ~/proj\x07" +
		"\x1b]2;nvim main.go\x1b\\"

	feedOneByteAtATime(p, []byte(stream))

	wantDirs := []string{"/Users/alice/My Projects/测试", "/tmp/plain"}
	if !reflect.DeepEqual(dirs, wantDirs) {
		t.Fatalf("dirs = %v, want %v", dirs, wantDirs)
	}
	wantTitles := []string{"zsh — ~/proj", "nvim main.go"}
	if !reflect.DeepEqual(titles, wantTitles) {
		t.Fatalf("titles = %v, want %v", titles, wantTitles)
	}
}

func TestMalformedUnterminatedAndOversizedRecovery(t *testing.T) {
	var titles []string
	p := newTestParser(Callbacks{
		OnTitle: func(title string) { titles = append(titles, title) },
	})

	// 1. Unterminated OSC interrupted by CSI sequence, followed by valid OSC.
	p.Feed([]byte("\x1b]0;broken\x1b[31mred text\x1b]0;recovered-1\x07"))

	// 2. Unterminated OSC interrupted directly by a new OSC.
	p.Feed([]byte("\x1b]2;abandoned\x1b]2;recovered-2\x1b\\"))

	// 3. Aborted by CAN (0x18), followed by valid OSC.
	p.Feed([]byte("\x1b]0;cancelled\x18\x1b]0;recovered-3\x07"))

	// 4. Oversized OSC (> MaxBufferSize) is safely dropped without unbounded growth,
	//    and subsequent valid OSC sequences still parse normally.
	oversized := "\x1b]0;" + strings.Repeat("x", MaxBufferSize+1024) + "\x07"
	p.Feed([]byte(oversized))
	p.Feed([]byte("\x1b]2;after-oversized\x07"))

	// 5. UTF-8 text containing 0x9d byte (e.g. U+201D '”' = E2 80 9D) does NOT falsely start an OSC,
	//    and UTF-8 text containing 0x9c byte (e.g. U+201C '“' = E2 80 9C) inside an OSC title is preserved.
	p.Feed([]byte("quote: \xe2\x80\x9d0;not-an-osc\x07"))
	p.Feed([]byte("\x1b]0;after-utf8 \xe2\x80\x9chi\xe2\x80\x9d\x07"))

	want := []string{"recovered-1", "recovered-2", "recovered-3", "after-oversized", "after-utf8 \xe2\x80\x9chi\xe2\x80\x9d"}
	if !reflect.DeepEqual(titles, want) {
		t.Fatalf("titles = %v, want %v", titles, want)
	}
}

func TestBulkVsBytewiseCSIOscBurstParity(t *testing.T) {
	var b strings.Builder
	// Mix standard SGR, CSI with intermediate bytes (\x1b[1 q), private CSI (\x1b[?25l),
	// and >40 OSC events in a single Feed call to exercise the pooled overflow span buffer.
	for i := 0; i < 48; i++ {
		b.WriteString("\x1b[38;2;120;180;255m\x1b[?25l\x1b[1 qtext\x1b[0m")
		b.WriteString("\x1b]0;title-")
		b.WriteByte(byte('a' + (i % 26)))
		b.WriteString("\x07")
		b.WriteString("\x1b]9;4;1;50\x1b\\")
	}
	stream := []byte(b.String())

	var bulkTitles, byteTitles []string
	var bulkProgs, byteProgs []float64
	pBulk := newTestParser(Callbacks{
		OnTitle:    func(s string) { bulkTitles = append(bulkTitles, s) },
		OnProgress: func(st protocol.ProgramStatus) { bulkProgs = append(bulkProgs, *st.Progress) },
	})
	pByte := newTestParser(Callbacks{
		OnTitle:    func(s string) { byteTitles = append(byteTitles, s) },
		OnProgress: func(st protocol.ProgramStatus) { byteProgs = append(byteProgs, *st.Progress) },
	})

	pBulk.Feed(stream)
	feedOneByteAtATime(pByte, stream)

	if !reflect.DeepEqual(bulkTitles, byteTitles) || len(bulkTitles) != 48 {
		t.Fatalf("title mismatch: bulk=%d byte=%d", len(bulkTitles), len(byteTitles))
	}
	if !reflect.DeepEqual(bulkProgs, byteProgs) || len(bulkProgs) != 48 {
		t.Fatalf("progress mismatch: bulk=%d byte=%d", len(bulkProgs), len(byteProgs))
	}
}

func TestInlineGroundOSCFastPathParity(t *testing.T) {
	stream := []byte(
		"\x1b]8;;https://example.com/very/long/hyperlink/path\x07link\x1b]8;;\x07" +
			"\x1b]133;A\x07\x1b]10;rgb:ffff/ffff/ffff\x1b\\" +
			"\x1b]12345;five-digit-unknown\x07" +
			"\x1b]no-semicolon-at-all\x07" +
			"\x1b]0;first-title\x07" +
			"\x1b]7;file://host/tmp/my%20dir\x1b\\" +
			"\x1b]0;aborted-can\x18\x1b]2;after-can\x07" +
			"\x1b]0;aborted-sub\x1a\x1b]2;after-sub\x1b\\" +
			"\x1b]7577;cmd=go test ./...;dir=/tmp/repo;env.FOO=bar;chosen=true;trusted=1\x07" +
			"\x1b]7502;foo=1;pid=4321\x1b\\" +
			"\x1b]0;" + strings.Repeat("z", MaxBufferSize+16) + "\x07" +
			"\x1b]2;final-title\x1b\\",
	)

	type snapshot struct {
		titles  []string
		dirs    []string
		pids    []int
		resumes []protocol.ResumeRecord
	}
	run := func(chunkSize int) snapshot {
		var s snapshot
		p := newTestParser(Callbacks{
			OnTitle:    func(v string) { s.titles = append(s.titles, v) },
			OnDir:      func(v string) { s.dirs = append(s.dirs, v) },
			OnShellPID: func(v int) { s.pids = append(s.pids, v) },
			OnResume:   func(r protocol.ResumeRecord) { s.resumes = append(s.resumes, r) },
		})
		if chunkSize <= 0 {
			p.Feed(stream)
		} else {
			for i := 0; i < len(stream); i += chunkSize {
				p.Feed(stream[i:min(i+chunkSize, len(stream))])
			}
		}
		return s
	}

	bulk := run(0)
	for _, cs := range []int{1, 2, 3, 7, 19} {
		got := run(cs)
		if !reflect.DeepEqual(got, bulk) {
			t.Fatalf("chunkSize=%d mismatch:\n got=%+v\nbulk=%+v", cs, got, bulk)
		}
	}
	if len(bulk.titles) != 4 || bulk.titles[0] != "first-title" || bulk.titles[3] != "final-title" {
		t.Fatalf("unexpected titles: %v", bulk.titles)
	}
	if !reflect.DeepEqual(bulk.dirs, []string{"/tmp/my dir"}) {
		t.Fatalf("unexpected dirs: %v", bulk.dirs)
	}
	if !reflect.DeepEqual(bulk.pids, []int{4321}) {
		t.Fatalf("unexpected pids: %v", bulk.pids)
	}
	if len(bulk.resumes) != 1 || !reflect.DeepEqual(bulk.resumes[0].Command, []string{"go", "test", "./..."}) || bulk.resumes[0].Dir != "/tmp/repo" || bulk.resumes[0].Env["FOO"] != "bar" {
		t.Fatalf("unexpected resumes: %+v", bulk.resumes)
	}
}
