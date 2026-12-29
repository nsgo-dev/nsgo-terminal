package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/agent"
	"github.com/nsgo-dev/nsgo-terminal/pkg/osc"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

type benchNopConn struct {
	closed chan struct{}
	once   sync.Once
}

func newBenchNopConn() *benchNopConn {
	return &benchNopConn{closed: make(chan struct{})}
}

func (c *benchNopConn) Read([]byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *benchNopConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *benchNopConn) Resize(int, int) error       { return nil }
func (c *benchNopConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func makeBenchScrollback(lines int, crlf bool) string {
	var b strings.Builder
	sep := "\n"
	if crlf {
		sep = "\r\n"
	}
	b.Grow(lines * 84)
	for i := 0; i < lines; i++ {
		if i%250 == 123 {
			b.WriteString("2026-12-27 10:00:00 ERROR worker/pool.go:88 failed to flush batch target=mirror   ")
		} else {
			b.WriteString("2026-12-27 10:00:00 INFO pkg/server/terminal_block.go:213 processed output chunk  ")
		}
		b.WriteString(sep)
	}
	return b.String()
}

func BenchmarkSliceLinesLargeScrollbackLF(b *testing.B) {
	text := makeBenchScrollback(10000, false)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := sliceLines(text, 40, false, 50, true)
		if len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkSliceLinesLargeScrollbackCRLF(b *testing.B) {
	text := makeBenchScrollback(10000, true)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := sliceLines(text, 40, false, 50, true)
		if len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkTerminalBlockSearchPlain(b *testing.B) {
	conn := newBenchNopConn()
	term, err := terminal.New(terminal.Options{Conn: conn, Scrollback: 2 << 20})
	if err != nil {
		b.Fatalf("terminal.New: %v", err)
	}
	defer term.Close()
	term.Resize(120, 40)

	// Populate ~2,000 lines of realistic log output into the terminal scrollback.
	payload := []byte(makeBenchScrollback(2000, true))
	term.Feed(payload)

	blk := &TerminalBlock{
		id:   "block:bench",
		term: term,
		cols: 120,
		rows: 40,
	}
	params := map[string]any{
		"query":          "error",
		"case_sensitive": false,
		"limit":          100,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := blk.HandleMethod(context.Background(), nil, "", "weft.terminal.search", params)
		if err != nil || res == nil {
			b.Fatalf("search failed: %v", err)
		}
	}
}

func BenchmarkScrollbackTail(b *testing.B) {
	conn := newBenchNopConn()
	term, err := terminal.New(terminal.Options{Conn: conn, Scrollback: 2 << 20})
	if err != nil {
		b.Fatalf("terminal.New: %v", err)
	}
	defer term.Close()
	term.Resize(120, 40)
	term.Feed([]byte(makeBenchScrollback(2000, true)))

	blk := &TerminalBlock{
		id:   "block:bench",
		term: term,
		cols: 120,
		rows: 40,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := blk.ScrollbackTail(150, 24*1024)
		if len(out) == 0 {
			b.Fatal("empty tail")
		}
	}
}

func BenchmarkPublishEventFanout(b *testing.B) {
	for _, nClients := range []int{1, 8, 32} {
		b.Run("clients_"+string(rune('0'+nClients/10))+string(rune('0'+nClients%10)), func(b *testing.B) {
			srv := &Server{
				clients: make(map[string]*clientConn, nClients),
			}
			for i := 0; i < nClients; i++ {
				id := protocol.NewClientID()
				srv.clients[id] = &clientConn{
					id:               id,
					sessionID:        "session:1",
					attachedSessions: map[string]bool{"session:1": true},
					sendCh:           make(chan *protocol.Message, 256),
				}
			}
			ev := protocol.Event{
				Type:      "block.status_changed",
				SessionID: "session:1",
				WindowID:  "window:1",
				BlockID:   "block:1",
				Data:      json.RawMessage(`{"state":"working"}`),
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				srv.publishEvent(ev)
				for _, cc := range srv.clients {
					select {
					case <-cc.sendCh:
					default:
					}
				}
			}
		})
	}
}

func BenchmarkDecodeParamsMap(b *testing.B) {
	small := json.RawMessage(`{"block_id":"block:1","cols":120,"rows":40}`)
	b.Run("small", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			m, err := decodeParamsMap(small)
			if err != nil || len(m) != 3 {
				b.Fatalf("decodeParamsMap: %v", err)
			}
		}
	})
	b.Run("empty", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if _, err := decodeParamsMap(nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkEncodeKeyFallback(b *testing.B) {
	keys := []string{"enter", "ctrl+c", "alt+x", "shift+up", "ctrl+alt+left", "f5", "a", "backspace"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if len(encodeKeyFallback(keys[i&7])) == 0 {
			b.Fatal("empty key seq")
		}
		i++
	}
}

func BenchmarkVTStreamPipeline(b *testing.B) {
	workloads := []struct {
		name string
		data []byte
	}{
		{
			name: "plain_ascii_64KB",
			data: bytes.Repeat([]byte("2026-12-27 INFO building module github.com/nsgo-dev/nsgo-terminal/pkg/server ok\r\n"), 820),
		},
		{
			name: "sgr_color_64KB",
			data: bytes.Repeat([]byte("\x1b[38;2;120;180;255m2026-12-27\x1b[0m \x1b[1;32mPASS\x1b[0m \x1b[33mpkg/server\x1b[0m (14.2ms)\r\n"), 950),
		},
		{
			name: "cursor_redraw_32KB",
			data: bytes.Repeat([]byte("\x1b[1;1H\x1b[2KHeader: Weft Terminal\x1b[10;1H\x1b[2KRow 10: status=ok\x1b[24;1H\x1b[2KFooter"), 400),
		},
		{
			name: "utf8_cjk_64KB",
			data: bytes.Repeat([]byte("终端性能测试：高吞吐中文与日文テキスト描画テスト 2026-12-27 ✓\r\n"), 900),
		},
	}

	for _, wl := range workloads {
		b.Run(wl.name, func(b *testing.B) {
			conn := newBenchNopConn()
			term, err := terminal.New(terminal.Options{Conn: conn, Scrollback: 1 << 20})
			if err != nil {
				b.Fatalf("terminal.New: %v", err)
			}
			defer term.Close()
			term.Resize(120, 40)

			mirror, err := term.NewMirror()
			if err != nil {
				b.Fatalf("NewMirror: %v", err)
			}
			defer mirror.Close()

			oscParser := osc.NewParser(osc.Callbacks{
				OnTitle:  func(string) {},
				OnDir:    func(string) {},
				OnStatus: func(protocol.ProgramStatus) {},
			})
			detector := agent.NewDetector(func(protocol.ProgramStatus) {})
			blk := &TerminalBlock{
				id:        "block:stream",
				term:      term,
				oscParser: oscParser,
				detector:  detector,
				wakers:    make(map[chan struct{}]struct{}),
			}

			// Warm initial snapshot.
			_, _ = mirror.Frame()

			b.SetBytes(int64(len(wl.data)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				// Feed in 4 KiB PTY-like chunks.
				for off := 0; off < len(wl.data); off += 4096 {
					end := min(off+4096, len(wl.data))
					chunk := wl.data[off:end]
					term.Feed(chunk)
					blk.FeedOSC(chunk)
					blk.detector.FeedOutput(chunk)
					blk.signalWakers()
				}
				_, _ = mirror.Frame()
			}
		})
	}
}

func BenchmarkSearchTerminalTextPlain(b *testing.B) {
	text := makeBenchScrollback(2000, true)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		matches, total, err := searchTerminalText(text, "error", false, false, 100)
		if err != nil || total == 0 || len(matches) == 0 {
			b.Fatalf("search failed: total=%d err=%v", total, err)
		}
	}
}

func BenchmarkPublishEventFanoutRegistered(b *testing.B) {
	for _, nClients := range []int{1, 8, 32} {
		b.Run("clients_"+string(rune('0'+nClients/10))+string(rune('0'+nClients%10)), func(b *testing.B) {
			srv := &Server{
				clients: make(map[string]*clientConn, nClients),
			}
			for i := 0; i < nClients; i++ {
				id := protocol.NewClientID()
				srv.registerClientLocked(&clientConn{
					id:               id,
					sessionID:        "session:1",
					attachedSessions: map[string]bool{"session:1": true},
					sendCh:           make(chan *protocol.Message, 256),
				})
			}
			ev := protocol.Event{
				Type:      "block.status_changed",
				SessionID: "session:1",
				WindowID:  "window:1",
				BlockID:   "block:1",
				Data:      json.RawMessage(`{"state":"working"}`),
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				srv.publishEvent(ev)
				for _, cc := range srv.clientList {
					select {
					case <-cc.sendCh:
					default:
					}
				}
			}
		})
	}
}
