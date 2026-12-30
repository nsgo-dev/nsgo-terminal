package server

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func refSliceLines(text string, rows int, scrollback bool, maxLines int, trim bool) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if trim {
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " \t")
		}
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	} else if !scrollback && maxLines == 0 && rows > 0 && len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	return strings.Join(lines, "\n")
}

func TestSliceLinesParity(t *testing.T) {
	inputs := []string{
		"",
		"\n",
		"\r\n",
		"   \t\r\n  \n",
		"single",
		"single   \t",
		"a\r",
		"a\r \r\n",
		"a\r\nb\r\nc\r\n",
		"a  \r\nb\t\r\n   \r\n\r\n",
		"line1\nline2  \n\nline4\t\n  \n",
		"line1\r\nline2\rbar\r\nline3   \t\r\n\t \r\n",
	}
	for _, in := range inputs {
		for _, rows := range []int{0, 1, 2, 5} {
			for _, scrollback := range []bool{false, true} {
				for _, maxLines := range []int{0, 1, 2, 4} {
					for _, trim := range []bool{false, true} {
						got := sliceLines(in, rows, scrollback, maxLines, trim)
						want := refSliceLines(in, rows, scrollback, maxLines, trim)
						if got != want {
							t.Fatalf("sliceLines(%q, rows=%d, sb=%v, max=%d, trim=%v) = %q, want %q",
								in, rows, scrollback, maxLines, trim, got, want)
						}
					}
				}
			}
		}
	}
}

func refScrollbackTail(raw string, maxLines, maxBytes int) string {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := strings.Join(lines, "\n")
	if maxBytes > 0 && len(out) > maxBytes {
		out = out[len(out)-maxBytes:]
	}
	return out
}

func TestScrollbackTailParity(t *testing.T) {
	inputs := []string{
		"",
		"   \r\n\t\n",
		"hello",
		"line1\r\nline2\r\nline3\r\n\r\n  \r\n",
		"a\nb\nc\nd\ne\nf\n",
		"short\r\nlonger line here 1234567890\r\nend line   \r\n   ",
	}
	for _, in := range inputs {
		for _, ml := range []int{0, 1, 2, 5} {
			for _, mb := range []int{0, 5, 12, 100} {
				got := scrollbackTailFromText(in, ml, mb)
				want := refScrollbackTail(in, ml, mb)
				if got != want {
					t.Fatalf("scrollbackTailFromText(%q, %d, %d) = %q, want %q", in, ml, mb, got, want)
				}
			}
		}
	}
}

func TestSearchTerminalTextParity(t *testing.T) {
	text := "Alpha line 1\r\nERROR: boom  \r\ninfo: ok\nerror: second\n中文测试 Café\n"
	matches, total, err := searchTerminalText(text, "ERROR", false, false, 1)
	if err != nil {
		t.Fatalf("search ascii fold: %v", err)
	}
	if total != 2 || len(matches) != 1 || matches[0]["line"] != 2 || matches[0]["text"] != "ERROR: boom" {
		t.Fatalf("unexpected ascii fold search: total=%d matches=%+v", total, matches)
	}

	matches, total, err = searchTerminalText(text, "ERROR", false, true, 10)
	if err != nil || total != 1 || len(matches) != 1 || matches[0]["line"] != 2 {
		t.Fatalf("unexpected case-sensitive search: total=%d matches=%+v err=%v", total, matches, err)
	}

	matches, total, err = searchTerminalText(text, "café", false, false, 10)
	if err != nil || total != 1 || len(matches) != 1 || matches[0]["line"] != 5 {
		t.Fatalf("unexpected unicode fold search: total=%d matches=%+v err=%v", total, matches, err)
	}

	matches, total, err = searchTerminalText(text, `error:\s+\w+`, true, false, 10)
	if err != nil || total != 2 || len(matches) != 2 {
		t.Fatalf("unexpected regex search: total=%d matches=%+v err=%v", total, matches, err)
	}
}

func TestEncodeKeyFallbackParity(t *testing.T) {
	cases := []struct {
		in   string
		want []byte
	}{
		{"", nil},
		{"+", []byte("+")},
		{"enter", []byte("\r")},
		{"ctrl+c", []byte{0x03}},
		{"ctrl+alt+c", []byte{0x1b, 0x03}},
		{"alt+x", []byte{0x1b, 'x'}},
		{"shift+tab", []byte("\x1b[Z")},
		{"ctrl+backspace", []byte{0x08}},
		{"backspace", []byte{0x7f}},
		{"ctrl+space", []byte{0x00}},
		{"up", []byte("\x1b[A")},
		{"shift+up", []byte("\x1b[1;2A")},
		{"ctrl+alt+left", []byte("\x1b[1;7D")},
		{"delete", []byte("\x1b[3~")},
		{"ctrl+delete", []byte("\x1b[3;5~")},
		{"f1", []byte("\x1bOP")},
		{"shift+f1", []byte("\x1b[1;2P")},
		{"f5", []byte("\x1b[15~")},
		{"alt+f12", []byte("\x1b[24;3~")},
		{"ctrl++", []byte("+")},
		{"shift+a", []byte("A")},
		{"CTRL+SHIFT+UP", []byte("\x1b[1;6A")},
		{"Alt+X", []byte{0x1b, 'X'}},
		{"Shift+Tab", []byte("\x1b[Z")},
		{"中", []byte("中")},
		{"unknown-long-key", nil},
	}
	for _, tc := range cases {
		got := encodeKeyFallback(tc.in)
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("encodeKeyFallback(%q) = %x, want %x", tc.in, got, tc.want)
		}
	}
}

func TestDecodeParamsMapParity(t *testing.T) {
	cases := []string{
		`{"block_id":"block:1","cols":120,"rows":40}`,
		`{"flag":true,"other":false,"empty":null,"neg":-7,"zero":0}`,
		`{"nested":{"a":1},"arr":[1,2]}`,
		`{"escaped":"a\"b\nc","unicode":"中文"}`,
		`{"float":1.5,"sci":1e3}`,
		`{}`,
		`null`,
		`{"dup":"a","dup":"b"}`,
		`{"bad":01}`,
		`{"unterminated":`,
	}
	for _, raw := range cases {
		got, gotErr := decodeParamsMap(json.RawMessage(raw))
		var want map[string]any
		wantErr := json.Unmarshal([]byte(raw), &want)
		if (gotErr != nil) != (wantErr != nil) {
			t.Fatalf("decodeParamsMap(%q) err=%v, wantErr=%v", raw, gotErr, wantErr)
		}
		if wantErr == nil {
			if len(want) == 0 && len(got) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("decodeParamsMap(%q) = %#v, want %#v", raw, got, want)
			}
		}
	}
}

func TestSearchTerminalTextMultiMatchParity(t *testing.T) {
	text := makeBenchScrollback(600, true)
	for _, caseSens := range []bool{false, true} {
		for _, limit := range []int{1, 50} {
			for _, q := range []string{"error", "ERROR", "worker/pool.go:88", "nonexistent", "line\nbreak"} {
				got, gotTotal, err := searchTerminalText(text, q, false, caseSens, limit)
				if err != nil {
					t.Fatalf("search(%q, cs=%v, limit=%d): %v", q, caseSens, limit, err)
				}
				// Reference line-by-line scan.
				lines := strings.Split(text, "\n")
				var want []map[string]any
				wantTotal := 0
				for idx, ln := range lines {
					var ok bool
					if caseSens {
						ok = strings.Contains(ln, q)
					} else {
						ok = strings.Contains(strings.ToLower(ln), strings.ToLower(q))
					}
					if ok {
						wantTotal++
						if len(want) < limit {
							want = append(want, map[string]any{
								"line": idx + 1,
								"text": strings.TrimRight(ln, "\r "),
							})
						}
					}
				}
				if want == nil {
					want = []map[string]any{}
				}
				if gotTotal != wantTotal || !reflect.DeepEqual(got, want) {
					t.Fatalf("search(%q, cs=%v, limit=%d): got (%d, %v), want (%d, %v)", q, caseSens, limit, gotTotal, got, wantTotal, want)
				}
			}
		}
	}
}

func TestIndexFoldASCIIEdgeCases(t *testing.T) {
	longHay := strings.Repeat("abcde12345", 500) + "Target_Hit" + strings.Repeat("xyz", 500)
	hugeLower := strings.Repeat("abcdefghij", 2000) + "eRrOr" + strings.Repeat("klmnop", 100)
	hugeUpper := strings.Repeat("ABCDEFGHIJ", 2000) + "error" + strings.Repeat("KLMNOP", 100)
	cases := []struct {
		hay    string
		needle string
		want   int
	}{
		{"hello", "", 0},
		{"hi", "hello", -1},
		{"Hello World", "w", 6},
		{"Hello World", "h", 0},
		{"123:ERROR", ":error", 3},
		{"xxAByy", "ab", 2},
		{"xxError", "error", 2},
		{"rXrRR", "rr", 2},
		{"rXxRR", "rr", 3},
		{"aabbcc", "bb", 2},
		{"xRrr", "rrr", 1},
		{longHay, "target_hit", 5000},
		{longHay, "missing_token", -1},
		{hugeLower, "error", 20000},
		{hugeUpper, "error", 20000},
	}
	for _, tc := range cases {
		if got := indexFoldASCII(tc.hay, tc.needle); got != tc.want {
			t.Fatalf("indexFoldASCII(len=%d, %q) = %d, want %d", len(tc.hay), tc.needle, got, tc.want)
		}
	}
}
