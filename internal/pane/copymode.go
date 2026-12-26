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
		lineLen := utf8.RuneCountInString(cm.Lines[cm.Row])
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
		lineLen := utf8.RuneCountInString(cm.Lines[cm.Row])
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
		runes := []rune(cm.Lines[cm.Row])
		i := cm.Col
		for i < len(runes) && !unicode.IsSpace(runes[i]) {
			i++
		}
		for i < len(runes) && unicode.IsSpace(runes[i]) {
			i++
		}
		if i >= len(runes) && cm.Row+1 < len(cm.Lines) {
			cm.Row++
			cm.Col = 0
		} else {
			cm.Col = i
		}
		clamp()
		return "", false, true
	case "b":
		runes := []rune(cm.Lines[cm.Row])
		i := cm.Col - 1
		for i > 0 && unicode.IsSpace(runes[i]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(runes[i-1]) {
			i--
		}
		if i < 0 && cm.Row > 0 {
			cm.Row--
			cm.Col = utf8.RuneCountInString(cm.Lines[cm.Row])
		} else {
			cm.Col = max(i, 0)
		}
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
		runes := []rune(cm.Lines[r0])
		if len(runes) == 0 {
			return ""
		}
		c0 = max(0, min(c0, len(runes)-1))
		c1 = max(c0, min(c1, len(runes)-1))
		return string(runes[c0 : c1+1])
	}
	out := make([]string, 0, r1-r0+1)
	for r := r0; r <= r1; r++ {
		switch r {
		case r0:
			out = append(out, sliceRunesFrom(cm.Lines[r], c0))
		case r1:
			out = append(out, sliceRunesTo(cm.Lines[r], c1+1))
		default:
			out = append(out, cm.Lines[r])
		}
	}
	return strings.Join(out, "\n")
}

func sliceRunesFrom(s string, start int) string {
	if start <= 0 {
		return s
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
	n := 0
	for i := range s {
		if n == end {
			return s[:i]
		}
		n++
	}
	return s
}
