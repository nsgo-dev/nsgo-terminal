package state

import (
	"bytes"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func refExtractQuickSelectItems(text string, limit int) []QuickSelectItem {
	reURL := regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	reUUID := regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	reIPv4 := regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`)
	rePath := regexp.MustCompile(`(?:~|/|\./|\.\./)[A-Za-z0-9._/@+\-]+(?::\d+(?::\d+)?)?`)
	if limit <= 0 || limit > len(hintAlphabet) {
		limit = len(hintAlphabet)
	}
	seen := make(map[string]bool, limit)
	out := make([]QuickSelectItem, 0, limit)
	add := func(kind, tok string) {
		tok = strings.TrimRight(strings.TrimSpace(tok), ".,;:!?")
		if len(tok) < 3 || seen[tok] || len(out) >= limit {
			return
		}
		seen[tok] = true
		idx := len(out)
		out = append(out, QuickSelectItem{Kind: kind, Text: tok, Hint: hintAlphabet[idx : idx+1]})
	}
	for end := len(text); end >= 0 && len(out) < limit; {
		nl := strings.LastIndexByte(text[:end], '\n')
		line := text[nl+1 : end]
		if strings.TrimSpace(line) != "" {
			hasURL := strings.Contains(line, "://")
			if hasURL {
				for _, idx := range reURL.FindAllStringIndex(line, -1) {
					add("url", line[idx[0]:idx[1]])
				}
			}
			if len(line) >= 36 && strings.IndexByte(line, '-') >= 0 {
				for _, idx := range reUUID.FindAllStringIndex(line, -1) {
					add("uuid", line[idx[0]:idx[1]])
				}
			}
			if strings.IndexByte(line, '/') >= 0 || strings.IndexByte(line, '~') >= 0 {
				for _, idx := range rePath.FindAllStringIndex(line, -1) {
					start, stop := idx[0], idx[1]
					if start > 0 && isWordByte(line[start-1]) {
						continue
					}
					m := line[start:stop]
					if m == "/" || m == "./" || m == "../" || strings.HasPrefix(m, "//") {
						continue
					}
					if strings.HasPrefix(m, "/") && strings.IndexByte(m[1:], '/') < 0 && strings.IndexByte(m[1:], '.') < 0 {
						continue
					}
					if hasURL && containsURLPath(line, m) {
						continue
					}
					add("path", m)
				}
			}
			if len(line) >= 7 && strings.IndexByte(line, '.') >= 0 {
				for _, idx := range reIPv4.FindAllStringIndex(line, -1) {
					add("ip", line[idx[0]:idx[1]])
				}
			}
			if len(line) >= 7 && len(out) < limit {
				scanSHAs(line, add)
			}
		}
		if nl < 0 {
			break
		}
		end = nl
	}
	return out
}

func TestExtractQuickSelectItemsParity(t *testing.T) {
	text := strings.Join([]string{
		"plain log darwin/arm64 text/plain /arm64 ./ ../ //comment a/b/c",
		"edge paths .../foo/bar a./foo a../foo ./ ../ ~ ~/ ~/a/b ~user/file.go ./~ /foo~bar",
		"edge shas 12345a 123456a 12345678 abcdef1234567890abcdef1234567890abcdef12 abcdef1234567890abcdef1234567890abcdef123 abc1234g gabc1234",
		"listening on 127.0.0.1:8080 and 10.0.0.1 (v1.2.3.4.5 not ip: 1.2.3.4abc)",
		"open https://example.com/docs/guide?a=1#top, or http://localhost:3000/api!",
		"edit ./pkg/server/terminal_block.go:42:10 and ~/notes.md and ../README.md",
		"trace id 550e8400-e29b-41d4-a716-446655440000 commit deadbeef1234567",
		"another /var/log/app.log with 192.168.1.50:443 and 12345678",
	}, "\n")

	got := ExtractQuickSelectItems(text, 35)
	want := refExtractQuickSelectItems(text, 35)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractQuickSelectItems mismatch:\n got=%+v\nwant=%+v", got, want)
	}

	// Multi-chunk parity test (>12 KiB) including a single >5 KiB line and boundary tokens.
	var big strings.Builder
	big.WriteString("head https://first.example.com/a\n")
	for i := 0; i < 80; i++ {
		big.WriteString("2026-12-26T12:00:00Z INFO plain log line without special triggers here number ok\n")
	}
	big.WriteString(strings.Repeat("x", 5000) + " /var/log/longline.log " + strings.Repeat("y", 200) + "\n")
	for i := 0; i < 60; i++ {
		big.WriteString("2026-12-26T12:00:00Z INFO another plain line without triggers ok\n")
	}
	big.WriteString("tail 10.20.30.40:9090 deadbeef0123 550e8400-e29b-41d4-a716-446655440000\n\n")
	bigText := big.String()
	gotBig := ExtractQuickSelectItems(bigText, 24)
	wantBig := refExtractQuickSelectItems(bigText, 24)
	if !reflect.DeepEqual(gotBig, wantBig) {
		t.Fatalf("ExtractQuickSelectItems multi-chunk mismatch:\n got=%+v\nwant=%+v", gotBig, wantBig)
	}
}

func TestFormatDroppedPaths(t *testing.T) {
	got := FormatDroppedPaths([]string{
		"file:///Users/dev/project/src/main.go",
		"file:///Users/dev/My%20Docs/a%20b.md",
		"file:///C:/Users/dev/app.go",
		"file://fileserver/share/report.pdf",
		"/tmp/it's here.log",
		"   ",
	})
	want := `/Users/dev/project/src/main.go '/Users/dev/My Docs/a b.md' C:/Users/dev/app.go //fileserver/share/report.pdf '/tmp/it'\''s here.log'`
	if got != want {
		t.Fatalf("FormatDroppedPaths = %q, want %q", got, want)
	}
}

type benchRepeatingConn struct {
	chunk []byte
}

func (c *benchRepeatingConn) Read(p []byte) (int, error) {
	return copy(p, c.chunk), nil
}

func (c *benchRepeatingConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *benchRepeatingConn) Close() error                { return nil }

func BenchmarkTapConnRead4KB(b *testing.B) {
	inner := &benchRepeatingConn{chunk: bytes.Repeat([]byte("a"), 4096)}
	tc := &tapConn{
		inner:    inner,
		onOutput: func([]byte) {},
	}
	dst := make([]byte, 4096)
	b.SetBytes(4096)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := tc.Read(dst)
		if err != nil || n != 4096 {
			b.Fatalf("Read = (%d, %v)", n, err)
		}
	}
}

func BenchmarkTapConnRead32KB(b *testing.B) {
	inner := &benchRepeatingConn{chunk: bytes.Repeat([]byte("a"), 32*1024)}
	tc := &tapConn{
		inner:    inner,
		onOutput: func([]byte) {},
	}
	dst := make([]byte, 32*1024)
	b.SetBytes(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := tc.Read(dst)
		if err != nil || n != 32*1024 {
			b.Fatalf("Read = (%d, %v)", n, err)
		}
	}
}

func BenchmarkFormatDroppedPaths(b *testing.B) {
	uris := []string{
		"file:///Users/dev/project/src/main.go",
		"file:///Users/dev/project/My%20Docs/notes%20final.md",
		"/tmp/simple/path.txt",
		"/tmp/path with spaces/it's here.log",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if out := FormatDroppedPaths(uris); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
