package state

import (
	"strings"
)

// QuickSelectItem is an actionable token extracted from terminal scrollback (URL, file path, git SHA, IP, UUID).
type QuickSelectItem struct {
	Kind string // "url", "path", "sha", "ip", "uuid"
	Text string
	Hint string // single-key shortcut ("1".."9", "a".."z")
}

const hintAlphabet = "123456789abcdefghijklmnopqrstuvwxyz"

// ExtractQuickSelectItems scans terminal text from bottom (most recent) to top and returns
// unique, high-signal selectable tokens with single-key hints.
func ExtractQuickSelectItems(text string, limit int) []QuickSelectItem {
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
		out = append(out, QuickSelectItem{
			Kind: kind,
			Text: tok,
			Hint: hintAlphabet[idx : idx+1],
		})
	}

	// Scan newest lines first without splitting the entire scrollback upfront.
	for end := len(text); end >= 0 && len(out) < limit; {
		nl := strings.LastIndexByte(text[:end], '\n')
		line := text[nl+1 : end]
		if hasNonSpace(line) {
			hasURL := strings.Contains(line, "://")
			if hasURL {
				scanURLs(line, add)
			}
			if len(line) >= 36 && strings.IndexByte(line, '-') >= 0 {
				scanUUIDs(line, add)
			}
			if strings.IndexByte(line, '/') >= 0 || strings.IndexByte(line, '~') >= 0 {
				scanPaths(line, hasURL, add)
			}
			if len(line) >= 7 && strings.IndexByte(line, '.') >= 0 {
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
			(start == 0 || !isWordByte(line[start-1])) &&
			(stop == len(line) || !isWordByte(line[stop])) &&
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
		b := s[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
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
		if j >= n || !isPathBodyByte(line[j]) {
			i++
			continue
		}
		for j < n && isPathBodyByte(line[j]) {
			j++
		}
		// Optional :line or :line:col suffix.
		if j+1 < n && line[j] == ':' && line[j+1] >= '0' && line[j+1] <= '9' {
			k := j + 1
			for k < n && line[k] >= '0' && line[k] <= '9' {
				k++
			}
			j = k
			if j+1 < n && line[j] == ':' && line[j+1] >= '0' && line[j+1] <= '9' {
				k = j + 1
				for k < n && line[k] >= '0' && line[k] <= '9' {
					k++
				}
				j = k
			}
		}
		start, stop := i, j
		i = stop

		if start > 0 && isWordByte(line[start-1]) {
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

func isPathBodyByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
		b == '.' || b == '_' || b == '/' || b == '@' || b == '+' || b == '-'
}

// scanIPv4s matches `\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`.
func scanIPv4s(line string, add func(kind, tok string)) {
	n := len(line)
	for pos := 1; pos < n-5; {
		off := strings.IndexByte(line[pos:], '.')
		if off < 0 {
			return
		}
		dot1 := pos + off
		// Walk back 1..3 ASCII digits for the first octet.
		start := dot1
		for start > 0 && dot1-start < 3 && line[start-1] >= '0' && line[start-1] <= '9' {
			start--
		}
		if start == dot1 || (start > 0 && isWordByte(line[start-1])) {
			pos = dot1 + 1
			continue
		}
		// Parse remaining 3 octets.
		cur := dot1 + 1
		ok := true
		for oct := 0; oct < 3; oct++ {
			dStart := cur
			for cur < n && cur-dStart < 3 && line[cur] >= '0' && line[cur] <= '9' {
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
		if cur+1 < n && line[cur] == ':' && line[cur+1] >= '0' && line[cur+1] <= '9' {
			pStart := cur + 1
			pEnd := pStart
			for pEnd < n && pEnd-pStart < 5 && line[pEnd] >= '0' && line[pEnd] <= '9' {
				pEnd++
			}
			if pEnd == n || !isWordByte(line[pEnd]) {
				cur = pEnd
			}
		}
		if cur < n && isWordByte(line[cur]) {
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
func scanSHAs(line string, add func(kind, tok string)) {
	n := len(line)
	for i := 0; i < n; {
		if !isWordByte(line[i]) {
			i++
			continue
		}
		start := i
		allHex := true
		hasLetter := false
		for i < n && isWordByte(line[i]) {
			b := line[i]
			if b >= 'a' && b <= 'f' {
				hasLetter = true
			} else if b < '0' || b > '9' {
				allHex = false
			}
			i++
		}
		length := i - start
		if allHex && hasLetter && length >= 7 && length <= 40 {
			add("sha", line[start:i])
		}
	}
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
