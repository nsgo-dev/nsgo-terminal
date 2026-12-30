package pane

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/internal/state"
)

// HandleCopyModeKey applies a Vim-style copy mode motion or action to cm.
// Returns (yankedText, shouldExit, handled).
func HandleCopyModeKey(cm *state.CopyModeState, key string) (string, bool, bool) {
	if cm == nil || !cm.Active {
		return "", false, false
	}
	if len(cm.Lines) == 0 {
		cm.Lines = []string{""}
	}
	clamp := func() {
		if cm.Row < 0 {
			cm.Row = 0
		}
		if cm.Row >= len(cm.Lines) {
			cm.Row = len(cm.Lines) - 1
		}
		lineLen := runeCountFast(cm.Lines[cm.Row])
		if cm.Col < 0 {
			cm.Col = 0
		}
		if lineLen > 0 && cm.Col >= lineLen {
			cm.Col = lineLen - 1
		}
		if lineLen == 0 {
			cm.Col = 0
		}
	}

	switch key {
	case "escape", "q":
		if cm.Mode != "normal" {
			cm.Mode = "normal"
			return "", false, true
		}
		return "", true, true
	case "h", "left":
		cm.Col--
		clamp()
		return "", false, true
	case "l", "right":
		cm.Col++
		clamp()
		return "", false, true
	case "j", "down":
		cm.Row++
		clamp()
		return "", false, true
	case "k", "up":
		cm.Row--
		clamp()
		return "", false, true
	case "0":
		cm.Col = 0
		return "", false, true
	case "shift+4", "$":
		lineLen := runeCountFast(cm.Lines[cm.Row])
		if lineLen > 0 {
			cm.Col = lineLen - 1
		} else {
			cm.Col = 0
		}
		return "", false, true
	case "g":
		cm.Row = 0
		clamp()
		return "", false, true
	case "shift+g", "G":
		cm.Row = len(cm.Lines) - 1
		clamp()
		return "", false, true
	case "w":
		line := cm.Lines[cm.Row]
		byteOff, col := runeIndexToByteOffset(line, cm.Col)
		for byteOff < len(line) {
			b := line[byteOff]
			if b < utf8.RuneSelf {
				if isASCIISpace(b) {
					break
				}
				byteOff++
				col++
				continue
			}
			r, sz := utf8.DecodeRuneInString(line[byteOff:])
			if unicode.IsSpace(r) {
				break
			}
			byteOff += sz
			col++
		}
		for byteOff < len(line) {
			b := line[byteOff]
			if b < utf8.RuneSelf {
				if !isASCIISpace(b) {
					break
				}
				byteOff++
				col++
				continue
			}
			r, sz := utf8.DecodeRuneInString(line[byteOff:])
			if !unicode.IsSpace(r) {
				break
			}
			byteOff += sz
			col++
		}
		if byteOff >= len(line) && cm.Row+1 < len(cm.Lines) {
			cm.Row++
			cm.Col = 0
			clamp()
		} else if byteOff < len(line) {
			// byteOff < len(line) guarantees at least one rune remains, so col is within [0, lineLen-1].
			cm.Col = col
		} else {
			cm.Col = col
			clamp()
		}
		return "", false, true
	case "b":
		line := cm.Lines[cm.Row]
		if cm.Col <= 0 {
			if cm.Row > 0 {
				cm.Row--
				cm.Col = runeCountFast(cm.Lines[cm.Row])
			} else {
				cm.Col = 0
			}
			clamp()
			return "", false, true
		}
		endByte, curCol := runeIndexToByteOffset(line, cm.Col)
		i := curCol - 1
		if i < 0 {
			if cm.Row > 0 {
				cm.Row--
				cm.Col = runeCountFast(cm.Lines[cm.Row])
			} else {
				cm.Col = 0
			}
			clamp()
			return "", false, true
		}
		r, sz := decodeLastRuneFast(line[:endByte])
		for i > 0 && isSpaceFast(r) {
			endByte -= sz
			i--
			r, sz = decodeLastRuneFast(line[:endByte])
		}
		for i > 0 {
			pr, psz := decodeLastRuneFast(line[:endByte-sz])
			if isSpaceFast(pr) {
				break
			}
			endByte -= sz
			sz = psz
			i--
		}
		// i is within [0, curCol-1] and curCol <= lineLen, so cm.Col is guaranteed in bounds.
		cm.Col = max(i, 0)
		return "", false, true
	case "v":
		if cm.Mode == "visual" {
			cm.Mode = "normal"
		} else {
			cm.Mode = "visual"
			cm.AnchorRow = cm.Row
			cm.AnchorCol = cm.Col
		}
		return "", false, true
	case "shift+v", "V":
		if cm.Mode == "line" {
			cm.Mode = "normal"
		} else {
			cm.Mode = "line"
			cm.AnchorRow = cm.Row
			cm.AnchorCol = 0
		}
		return "", false, true
	case "y":
		text := extractSelection(cm)
		return text, true, true
	default:
		return "", false, false
	}
}

func extractSelection(cm *state.CopyModeState) string {
	if len(cm.Lines) == 0 {
		return ""
	}
	if cm.Mode == "normal" {
		return cm.Lines[cm.Row]
	}
	r0, c0 := cm.AnchorRow, cm.AnchorCol
	r1, c1 := cm.Row, cm.Col
	if r0 > r1 || (r0 == r1 && c0 > c1) {
		r0, c0, r1, c1 = r1, c1, r0, c0
	}
	if cm.Mode == "line" {
		return strings.Join(cm.Lines[r0:r1+1], "\n")
	}
	if r0 == r1 {
		line := cm.Lines[r0]
		if line == "" {
			return ""
		}
		return sliceRunesRangeInclusive(line, c0, c1)
	}
	first := sliceRunesFrom(cm.Lines[r0], c0)
	last := sliceRunesTo(cm.Lines[r1], c1+1)
	total := len(first) + len(last) + (r1 - r0)
	for r := r0 + 1; r < r1; r++ {
		total += len(cm.Lines[r])
	}
	var sb strings.Builder
	sb.Grow(total)
	sb.WriteString(first)
	for r := r0 + 1; r < r1; r++ {
		sb.WriteByte('\n')
		sb.WriteString(cm.Lines[r])
	}
	sb.WriteByte('\n')
	sb.WriteString(last)
	return sb.String()
}

func runeCountFast(s string) int {
	n := len(s)
	i := 0
	for i+4 <= n {
		if (s[i] | s[i+1] | s[i+2] | s[i+3]) >= utf8.RuneSelf {
			return i + utf8.RuneCountInString(s[i:])
		}
		i += 4
	}
	for i < n {
		if s[i] >= utf8.RuneSelf {
			return i + utf8.RuneCountInString(s[i:])
		}
		i++
	}
	return n
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func isSpaceFast(r rune) bool {
	if r < utf8.RuneSelf {
		return isASCIISpace(byte(r))
	}
	return unicode.IsSpace(r)
}

func decodeLastRuneFast(s string) (rune, int) {
	n := len(s)
	if n == 0 {
		return utf8.RuneError, 0
	}
	if b := s[n-1]; b < utf8.RuneSelf {
		return rune(b), 1
	}
	return utf8.DecodeLastRuneInString(s)
}

func sliceRunesFrom(s string, start int) string {
	if start <= 0 {
		return s
	}
	byteOff, runeIdx := runeIndexToByteOffset(s, start)
	if runeIdx < start {
		return ""
	}
	return s[byteOff:]
}

func sliceRunesTo(s string, end int) string {
	if end <= 0 {
		return ""
	}
	byteOff, _ := runeIndexToByteOffset(s, end)
	return s[:byteOff]
}

func runeIndexToByteOffset(s string, target int) (byteOff int, runeIdx int) {
	if target <= 0 {
		return 0, 0
	}
	n := len(s)
	i := 0
	for runeIdx+4 <= target && i+4 <= n {
		if (s[i] | s[i+1] | s[i+2] | s[i+3]) >= utf8.RuneSelf {
			break
		}
		i += 4
		runeIdx += 4
	}
	for i < n {
		if runeIdx == target {
			return i, runeIdx
		}
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
		}
		runeIdx++
	}
	return n, runeIdx
}

func sliceRunesRangeInclusive(s string, c0, c1 int) string {
	if len(s) == 0 {
		return ""
	}
	c0 = max(0, c0)
	c1 = max(c0, c1)
	startByte := -1
	lastStart := 0
	endByte := len(s)
	n := 0
	for i := 0; i < len(s); {
		if n == c0 {
			startByte = i
		}
		lastStart = i
		var sz int
		if s[i] < utf8.RuneSelf {
			sz = 1
		} else {
			_, sz = utf8.DecodeRuneInString(s[i:])
		}
		i += sz
		n++
		if n == c1+1 {
			endByte = i
			break
		}
	}
	if startByte < 0 {
		startByte = lastStart
	}
	return s[startByte:endByte]
}
