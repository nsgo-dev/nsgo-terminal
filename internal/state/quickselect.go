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
	reSHA  = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
)

const hintAlphabet = "123456789abcdefghijklmnopqrstuvwxyz"

// ExtractQuickSelectItems scans terminal text from bottom (most recent) to top and returns
// unique, high-signal selectable tokens with single-key hints.
func ExtractQuickSelectItems(text string, limit int) []QuickSelectItem {
	if limit <= 0 || limit > len(hintAlphabet) {
		limit = len(hintAlphabet)
	}
	lines := strings.Split(text, "\n")
	seen := make(map[string]bool)
	var out []QuickSelectItem

	add := func(kind, tok string) {
		tok = strings.TrimRight(strings.TrimSpace(tok), ".,;:!?")
		if len(tok) < 3 || seen[tok] || len(out) >= limit {
			return
		}
		seen[tok] = true
		out = append(out, QuickSelectItem{
			Kind: kind,
			Text: tok,
			Hint: string(hintAlphabet[len(out)]),
		})
	}

	// Scan newest lines first so the most relevant recent output gets hints 1..9.
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, m := range reURL.FindAllString(line, -1) {
			add("url", m)
		}
		for _, m := range reUUID.FindAllString(line, -1) {
			add("uuid", m)
		}
		for _, idx := range rePath.FindAllStringIndex(line, -1) {
			start, end := idx[0], idx[1]
			if start > 0 && isWordByte(line[start-1]) {
				// Avoid matching mid-token slashes like "darwin/arm64" or "text/plain".
				continue
			}
			m := line[start:end]
			if m == "/" || m == "./" || m == "../" || strings.HasPrefix(m, "//") {
				continue
			}
			// Require rooted paths ("/foo/bar" or "/foo.txt") to have either a second slash or a dot
			// so short bare tokens like "/arm64" aren't false positives.
			if strings.HasPrefix(m, "/") && !strings.Contains(m[1:], "/") && !strings.Contains(m[1:], ".") {
				continue
			}
			// Skip path fragments already captured inside a URL.
			if strings.Contains(line, "://"+strings.TrimPrefix(m, "/")) {
				continue
			}
			add("path", m)
		}
		for _, m := range reIPv4.FindAllString(line, -1) {
			add("ip", m)
		}
		for _, m := range reSHA.FindAllString(line, -1) {
			if isAllDigits(m) {
				continue
			}
			add("sha", m)
		}
	}
	return out
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
