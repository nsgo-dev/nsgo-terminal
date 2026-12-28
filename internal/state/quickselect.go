package state

import (
	"math/bits"
	"strings"
)

// QuickSelectItem is an actionable token extracted from terminal scrollback (URL, file path, git SHA, IP, UUID).
type QuickSelectItem struct {
	Kind string // "url", "path", "sha", "ip", "uuid"
	Text string
	Hint string // single-key shortcut ("1".."9", "a".."z")
}

const hintAlphabet = "123456789abcdefghijklmnopqrstuvwxyz"

const (
	qsWord uint8 = 1 << iota
	qsHexLower
	qsHexAlpha
	qsHexAny
	qsPathBody
	qsDigit
)

var qsTable = func() [256]uint8 {
	var t [256]uint8
	for c := '0'; c <= '9'; c++ {
		t[c] |= qsWord | qsHexLower | qsHexAny | qsPathBody | qsDigit
	}
	for c := 'a'; c <= 'z'; c++ {
		t[c] |= qsWord | qsPathBody
		if c <= 'f' {
			t[c] |= qsHexLower | qsHexAlpha | qsHexAny
		}
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] |= qsWord | qsPathBody
		if c <= 'F' {
			t[c] |= qsHexAny
		}
	}
	t['_'] |= qsWord | qsPathBody
	for _, c := range []byte{'.', '/', '@', '+', '-'} {
		t[c] |= qsPathBody
	}
	return t
}()

func lastIndexNLString(s string) int {
	const (
		lo8 = 0x0101010101010101
		hi8 = 0x8080808080808080
		nl8 = 0x0a0a0a0a0a0a0a0a
	)
	i := len(s)
	for i >= 8 {
		i -= 8
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		x := w ^ nl8
		if z := (x - lo8) & ^x & hi8; z != 0 {
			return i + 7 - (bits.LeadingZeros64(z) >> 3)
		}
	}
	for i > 0 {
		i--
		if s[i] == '\n' {
			return i
		}
	}
	return -1
}

// ExtractQuickSelectItems scans terminal text from bottom (most recent) to top and returns
// unique, high-signal selectable tokens with single-key hints.
func ExtractQuickSelectItems(text string, limit int) []QuickSelectItem {
	if limit <= 0 || limit > len(hintAlphabet) {
		limit = len(hintAlphabet)
	}
	var seen map[string]bool
	var out []QuickSelectItem

	add := func(kind, tok string) {
		tok = strings.TrimRight(strings.TrimSpace(tok), ".,;:!?")
		if len(tok) < 3 || len(out) >= limit {
			return
		}
		if seen == nil {
			seen = make(map[string]bool, limit)
			out = make([]QuickSelectItem, 0, limit)
		} else if seen[tok] {
			return
		}
		seen[tok] = true
		idx := len(out)
		out = append(out, QuickSelectItem{
			Kind: kind,
			Text: tok,
			Hint: hintAlphabet[idx : idx+1],
		})
	}

	// Scan newest lines first without splitting the entire scrollback upfront.
	for end := len(text); end >= 0 && len(out) < limit; {
		nl := lastIndexNLString(text[:end])
		line := text[nl+1 : end]
		if len(line) >= 3 && hasNonSpace(line) {
			hasSlash := strings.IndexByte(line, '/') >= 0
			hasURL := hasSlash && strings.Contains(line, "://")
			if hasURL {
				scanURLs(line, add)
			}
			if len(line) >= 36 && strings.IndexByte(line[8:len(line)-27], '-') >= 0 {
				scanUUIDs(line, add)
			}
			if hasSlash || strings.IndexByte(line, '~') >= 0 {
				scanPaths(line, hasURL, add)
			}
			if len(line) >= 7 && strings.IndexByte(line[1:len(line)-5], '.') >= 0 {
				scanIPv4s(line, add)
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
	if out == nil {
		return []QuickSelectItem{}
	}
	return out
}

func hasNonSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n', '\v', '\f':
		default:
			return true
		}
	}
	return false
}

// scanURLs matches `https?://[^\s"'<>)\]]+` without regexp overhead.
func scanURLs(line string, add func(kind, tok string)) {
	for off := 0; off < len(line); {
		idx := strings.Index(line[off:], "://")
		if idx < 0 {
			return
		}
		schemeEnd := off + idx
		start := -1
		if schemeEnd >= 5 && line[schemeEnd-5:schemeEnd] == "https" {
			start = schemeEnd - 5
		} else if schemeEnd >= 4 && line[schemeEnd-4:schemeEnd] == "http" {
			start = schemeEnd - 4
		}
		if start < 0 {
			off = schemeEnd + 3
			continue
		}
		stop := schemeEnd + 3
		for stop < len(line) {
			b := line[stop]
			if b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r' ||
				b == '"' || b == '\'' || b == '<' || b == '>' || b == ')' || b == ']' {
				break
			}
			stop++
		}
		if stop > schemeEnd+3 {
			add("url", line[start:stop])
		}
		off = stop
	}
}

// scanUUIDs matches `\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`.
func scanUUIDs(line string, add func(kind, tok string)) {
	limit := len(line) - 27
	for pos := 8; pos < limit; {
		off := strings.IndexByte(line[pos:limit], '-')
		if off < 0 {
			return
		}
		dash := pos + off
		start := dash - 8
		stop := start + 36
		if line[start+13] == '-' && line[start+18] == '-' && line[start+23] == '-' &&
			(start == 0 || qsTable[line[start-1]]&qsWord == 0) &&
			(stop == len(line) || qsTable[line[stop]]&qsWord == 0) &&
			isHexRun(line[start:start+8]) &&
			isHexRun(line[start+9:start+13]) &&
			isHexRun(line[start+14:start+18]) &&
			isHexRun(line[start+19:start+23]) &&
			isHexRun(line[start+24:stop]) {
			add("uuid", line[start:stop])
			pos = stop + 8
			continue
		}
		pos = dash + 1
	}
}

func isHexRun(s string) bool {
	for i := 0; i < len(s); i++ {
		if qsTable[s[i]]&qsHexAny == 0 {
			return false
		}
	}
	return true
}

// scanPaths matches `(?:~|/|\./|\.\./)[A-Za-z0-9._/@+\-]+(?::\d+(?::\d+)?)?` with URL/word filtering.
func scanPaths(line string, hasURL bool, add func(kind, tok string)) {
	n := len(line)
	for i := 0; i < n; {
		b := line[i]
		prefixLen := 0
		if b == '~' || b == '/' {
			prefixLen = 1
		} else if b == '.' {
			if i+1 < n && line[i+1] == '/' {
				prefixLen = 2
			} else if i+2 < n && line[i+1] == '.' && line[i+2] == '/' {
				prefixLen = 3
			}
		}
		if prefixLen == 0 {
			i++
			continue
		}
		j := i + prefixLen
		if j >= n || qsTable[line[j]]&qsPathBody == 0 {
			i++
			continue
		}
		for j < n && qsTable[line[j]]&qsPathBody != 0 {
			j++
		}
		// Optional :line or :line:col suffix.
		if j+1 < n && line[j] == ':' && qsTable[line[j+1]]&qsDigit != 0 {
			k := j + 1
			for k < n && qsTable[line[k]]&qsDigit != 0 {
				k++
			}
			j = k
			if j+1 < n && line[j] == ':' && qsTable[line[j+1]]&qsDigit != 0 {
				k = j + 1
				for k < n && qsTable[line[k]]&qsDigit != 0 {
					k++
				}
				j = k
			}
		}
		start, stop := i, j
		i = stop

		if start > 0 && qsTable[line[start-1]]&qsWord != 0 {
			// Avoid matching mid-token slashes like "darwin/arm64" or "text/plain".
			continue
		}
		m := line[start:stop]
		if m == "/" || m == "./" || m == "../" || strings.HasPrefix(m, "//") {
			continue
		}
		// Require rooted paths ("/foo/bar" or "/foo.txt") to have either a second slash or a dot
		// so short bare tokens like "/arm64" aren't false positives.
		if m[0] == '/' && strings.IndexByte(m[1:], '/') < 0 && strings.IndexByte(m[1:], '.') < 0 {
			continue
		}
		// Skip path fragments already captured inside a URL.
		if hasURL && containsURLPath(line, m) {
			continue
		}
		add("path", m)
	}
}

// scanIPv4s matches `\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`.
func scanIPv4s(line string, add func(kind, tok string)) {
	n := len(line)
	for pos := 1; pos < n-5; {
		off := strings.IndexByte(line[pos:n-5], '.')
		if off < 0 {
			return
		}
		dot1 := pos + off
		// Walk back 1..3 ASCII digits for the first octet.
		start := dot1
		for start > 0 && dot1-start < 3 && qsTable[line[start-1]]&qsDigit != 0 {
			start--
		}
		if start == dot1 || (start > 0 && qsTable[line[start-1]]&qsWord != 0) {
			pos = dot1 + 1
			continue
		}
		// Parse remaining 3 octets.
		cur := dot1 + 1
		ok := true
		for oct := 0; oct < 3; oct++ {
			dStart := cur
			for cur < n && cur-dStart < 3 && qsTable[line[cur]]&qsDigit != 0 {
				cur++
			}
			if cur == dStart {
				ok = false
				break
			}
			if oct < 2 {
				if cur >= n || line[cur] != '.' {
					ok = false
					break
				}
				cur++
			}
		}
		if !ok {
			pos = dot1 + 1
			continue
		}
		// Optional :port (1..5 digits).
		if cur+1 < n && line[cur] == ':' && qsTable[line[cur+1]]&qsDigit != 0 {
			pStart := cur + 1
			pEnd := pStart
			for pEnd < n && pEnd-pStart < 5 && qsTable[line[pEnd]]&qsDigit != 0 {
				pEnd++
			}
			if pEnd == n || qsTable[line[pEnd]]&qsWord == 0 {
				cur = pEnd
			}
		}
		if cur < n && qsTable[line[cur]]&qsWord != 0 {
			pos = dot1 + 1
			continue
		}
		add("ip", line[start:cur])
		pos = cur + 1
	}
}

func containsURLPath(line, m string) bool {
	trimmed := strings.TrimPrefix(m, "/")
	for off := 0; ; {
		idx := strings.Index(line[off:], "://")
		if idx < 0 {
			return false
		}
		after := off + idx + 3
		if strings.HasPrefix(line[after:], trimmed) {
			return true
		}
		off = after
	}
}

// scanSHAs finds word-bounded lowercase hex tokens of length 7..40 that are not all digits.
// Uses a stride-7 probe invariant to skip non-hex words and short tokens without per-byte scanning.
func scanSHAs(line string, add func(kind, tok string)) {
	n := len(line)
	for i := 0; i+6 < n; {
		p := i + 6
		cls := qsTable[line[p]]
		if cls&qsWord == 0 {
			// Non-word byte at i+6: any word ending before p has length <= 6.
			i = p + 1
			continue
		}
		if cls&qsHexLower == 0 {
			// Non-hex word byte at i+6: skip the rest of this word; any preceding word has length <= 6.
			j := p + 1
			for j < n && qsTable[line[j]]&qsWord != 0 {
				j++
			}
			i = j + 1
			continue
		}

		// line[p] is a lowercase hex char: find full enclosing word bounds [wStart, wEnd).
		// By invariant, i is at 0 or immediately after a non-word byte, so wStart >= i.
		wStart := p
		allHex := true
		hasAlpha := cls&qsHexAlpha != 0
		for wStart > i {
			c := qsTable[line[wStart-1]]
			if c&qsWord == 0 {
				break
			}
			if c&qsHexLower == 0 {
				allHex = false
			} else if c&qsHexAlpha != 0 {
				hasAlpha = true
			}
			wStart--
		}
		wEnd := p + 1
		for wEnd < n {
			c := qsTable[line[wEnd]]
			if c&qsWord == 0 {
				break
			}
			if c&qsHexLower == 0 {
				allHex = false
			} else if c&qsHexAlpha != 0 {
				hasAlpha = true
			}
			wEnd++
		}
		length := wEnd - wStart
		if allHex && hasAlpha && length >= 7 && length <= 40 {
			add("sha", line[wStart:wEnd])
		}
		i = wEnd + 1
	}
}

func isWordByte(b byte) bool {
	return qsTable[b]&qsWord != 0
}
