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
		} else {
			cm.Col = col
		}
		clamp()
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
		cm.Col = max(i, 0)
		clamp()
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

func isASCIIFast(s string) bool {
	const hi8 = 0x8080808080808080
	i := 0
	n := len(s)
	for i+8 <= n {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if w&hi8 != 0 {
			return false
		}
		i += 8
	}
	for i < n {
		if s[i] >= utf8.RuneSelf {
			return false
		}
		i++
	}
	return true
}

func runeCountFast(s string) int {
	if isASCIIFast(s) {
		return len(s)
	}
	return utf8.RuneCountInString(s)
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
	if isASCIIFast(s) {
		if start >= len(s) {
			return ""
		}
		return s[start:]
	}
	n := 0
	for i := range s {
		if n == start {
			return s[i:]
		}
		n++
	}
	return ""
}

func sliceRunesTo(s string, end int) string {
	if end <= 0 {
		return ""
	}
	if isASCIIFast(s) {
		if end >= len(s) {
			return s
		}
		return s[:end]
	}
	n := 0
	for i := range s {
		if n == end {
			return s[:i]
		}
		n++
	}
	return s
}

func runeIndexToByteOffset(s string, target int) (byteOff int, runeIdx int) {
	if target <= 0 {
		return 0, 0
	}
	if isASCIIFast(s) {
		if target >= len(s) {
			return len(s), len(s)
		}
		return target, target
	}
	for i := range s {
		if runeIdx == target {
			return i, runeIdx
		}
		runeIdx++
	}
	return len(s), runeIdx
}

func sliceRunesRangeInclusive(s string, c0, c1 int) string {
	if isASCIIFast(s) {
		if len(s) == 0 {
			return ""
		}
		c0 = max(0, min(c0, len(s)-1))
		c1 = max(c0, min(c1, len(s)-1))
		return s[c0 : c1+1]
	}
	runeCount := utf8.RuneCountInString(s)
	if runeCount == 0 {
		return ""
	}
	c0 = max(0, min(c0, runeCount-1))
	c1 = max(c0, min(c1, runeCount-1))
	startByte := 0
	endByte := len(s)
	n := 0
	for i := range s {
		if n == c0 {
			startByte = i
		}
		if n == c1+1 {
			endByte = i
			break
		}
		n++
	}
	return s[startByte:endByte]
}
