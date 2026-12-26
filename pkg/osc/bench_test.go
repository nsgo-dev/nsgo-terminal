package osc

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func makePlain256KB() []byte {
	line := []byte("2026-12-26T12:00:00Z INFO worker/pool.go:142 processed batch items=256 elapsed=1.42ms status=ok\r\n")
	return bytes.Repeat(line, (256*1024)/len(line)+1)[:256*1024]
}

func makeANSI256KB() []byte {
	line := []byte("\x1b[38;5;244m2026-12-26\x1b[0m \x1b[1;32mINFO\x1b[0m \x1b[36mworker/pool.go:142\x1b[0m processed batch \x1b[33mitems=256\x1b[0m elapsed=1.42ms\r\n")
	return bytes.Repeat(line, (256*1024)/len(line)+1)[:256*1024]
}

func makeMixedOSC256KB() []byte {
	var b bytes.Buffer
	ansiLine := []byte("\x1b[38;5;244m[build]\x1b[0m compiling \x1b]8;;file:///workspace/pkg/osc/parser.go\x07parser.go\x1b]8;;\x07 ok\r\n")
	for b.Len() < 256*1024 {
		b.WriteString("\x1b]133;A\x07\x1b]7;file://host/workspace/project\x07\x1b]0;zsh — ~/project\x07\x1b]133;B\x07")
		b.WriteString("\x1b]133;C;cmdline=go test ./...\x07")
		for range 40 {
			b.Write(ansiLine)
		}
		b.WriteString("\x1b]9;4;1;50\x07\x1b]7501;state=working;message=Running tests;progress=50%\x1b\\")
		b.WriteString("\x1b]133;D;0\x07")
	}
	return b.Bytes()[:256*1024]
}

func TestFeedChunkBoundaryAndMaxBuffer(t *testing.T) {
	var titles []string
	p := NewParser(Callbacks{
		OnTitle: func(title string) { titles = append(titles, title) },
	})

	// Exact MaxBufferSize payload ("0;" + body) must be accepted.
	exactBody := string(bytes.Repeat([]byte("a"), MaxBufferSize-2))
	p.Feed([]byte("\x1b]0;" + exactBody + "\x07"))
	// MaxBufferSize + 1 payload must be discarded.
	overBody := string(bytes.Repeat([]byte("b"), MaxBufferSize-1))
	p.Feed([]byte("\x1b]0;" + overBody + "\x07"))
	// Consecutive ESCs before ']' must still parse cleanly.
	p.Feed([]byte("\x1b\x1b]2;after-esc\x1b\\"))
	// Unhandled OSC 8 and OSC 133 must be skipped cleanly without interfering with OSC 0.
	p.Feed([]byte("\x1b]8;;https://example.com\x07link\x1b]8;;\x07\x1b]133;A\x07\x1b]0;ok\x07"))

	if len(titles) != 3 || titles[0] != exactBody || titles[1] != "after-esc" || titles[2] != "ok" {
		t.Fatalf("unexpected titles len=%d (t1=%q t2=%q)", len(titles), func() string {
			if len(titles) > 1 {
				return titles[1]
			}
			return ""
		}(), func() string {
			if len(titles) > 2 {
				return titles[2]
			}
			return ""
		}())
	}
}

func BenchmarkFeedPlain256KB(b *testing.B) {
	data := makePlain256KB()
	p := NewParser(Callbacks{
		OnStatus:       func(protocol.ProgramStatus) {},
		OnProgress:     func(protocol.ProgramStatus) {},
		OnNotification: func(protocol.TerminalNotification) {},
		OnDir:          func(string) {},
		OnTitle:        func(string) {},
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Feed(data)
	}
}

func BenchmarkFeedANSI256KB(b *testing.B) {
	data := makeANSI256KB()
	p := NewParser(Callbacks{
		OnStatus:       func(protocol.ProgramStatus) {},
		OnProgress:     func(protocol.ProgramStatus) {},
		OnNotification: func(protocol.TerminalNotification) {},
		OnDir:          func(string) {},
		OnTitle:        func(string) {},
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Feed(data)
	}
}

func BenchmarkFeedMixedOSC256KB(b *testing.B) {
	data := makeMixedOSC256KB()
	p := NewParser(Callbacks{
		OnStatus:       func(protocol.ProgramStatus) {},
		OnProgress:     func(protocol.ProgramStatus) {},
		OnNotification: func(protocol.TerminalNotification) {},
		OnDir:          func(string) {},
		OnTitle:        func(string) {},
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Feed(data)
	}
}

func BenchmarkFeedOSC7501(b *testing.B) {
	data := []byte(
		"\x1b]7501;state=working;message=Running tests;progress=50%;id=claude;label=Claude\x07" +
			"\x1b]7501;state=blocked:app=codex:kind=permission:id=dialog-1\x1b\\" +
			"\x1b]7501;done\x07" +
			"\x1b]9;4;1;75\x07" +
			"\x1b]7502;pid=12345\x07" +
			"\x1b]26;agent=claude;state=processing;session=ses_1;progress=40;message=Building\x07",
	)
	p := NewParser(Callbacks{
		OnStatus:        func(protocol.ProgramStatus) {},
		OnProgress:      func(protocol.ProgramStatus) {},
		OnShellPID:      func(int) {},
		OnAgentProtocol: func(AgentProtocolEvent) {},
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Feed(data)
	}
}

func BenchmarkFeedOSC7Dir(b *testing.B) {
	data := []byte("\x1b]7;file://workstation.local/Users/dev/workspace/my%20project/src\x07\x1b]7;file:///tmp/plain/path\x1b\\")
	p := NewParser(Callbacks{
		OnDir: func(string) {},
	})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Feed(data)
	}
}
