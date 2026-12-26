package state

import (
	"regexp"
	"strings"
)

// QuickSelectItem is an actionable token extracted from terminal scrollback (URL, file path, git SHA, IP, UUID).
type QuickSelectItem struct {
	Kind string // "url", "path", "sha", "ip", "uuid"
	Text string
	Hint string // single-key shortcut ("1".."9", "a".."z")
}

// Linear-time, backtracking-free token matchers (no nested quantifiers).
var (
	reURL  = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	reUUID = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	reIPv4 = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`)
	rePath = regexp.MustCompile(`(?:~|/|\./|\.\./)[A-Za-z0-9._/@+\-]+(?::\d+(?::\d+)?)?`)
)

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
						// Avoid matching mid-token slashes like "darwin/arm64" or "text/plain".
						continue
					}
					m := line[start:stop]
					if m == "/" || m == "./" || m == "../" || strings.HasPrefix(m, "//") {
						continue
					}
					// Require rooted paths ("/foo/bar" or "/foo.txt") to have either a second slash or a dot
					// so short bare tokens like "/arm64" aren't false positives.
					if strings.HasPrefix(m, "/") && strings.IndexByte(m[1:], '/') < 0 && strings.IndexByte(m[1:], '.') < 0 {
						continue
					}
					// Skip path fragments already captured inside a URL.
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
