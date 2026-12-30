package config

import (
	"fmt"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultAppleKeys reports whether the current platform uses Apple-style
// modifier mapping ("mod" -> "cmd").
func DefaultAppleKeys() bool {
	return runtime.GOOS == "darwin"
}

// KeySpec represents a parsed, canonically normalized Weft key binding
// specification with an optional mode prefix and one or more chord strokes.
type KeySpec struct {
	Mode    string   `json:"mode,omitempty"`
	Strokes []string `json:"strokes"`
}

// Canonical returns the canonical key specification string using full key names
// (e.g. "ctrl+a shift+\\", "repeat/escape", "shift+cmd+z").
func (k KeySpec) Canonical() string {
	seq := strings.Join(k.Strokes, " ")
	if k.Mode != "" {
		return k.Mode + "/" + seq
	}
	return seq
}

// Display returns the Weft CLI display representation matching `weft keymap`
// (e.g. "ctrl+a shift+\\", "repeat/esc", "shift+cmd+z").
func (k KeySpec) Display() string {
	parts := make([]string, len(k.Strokes))
	for i, s := range k.Strokes {
		parts[i] = FormatStrokeDisplay(s)
	}
	seq := strings.Join(parts, " ")
	if k.Mode != "" {
		return k.Mode + "/" + seq
	}
	return seq
}

// Equal reports whether two KeySpecs have the same mode and canonical strokes.
func (k KeySpec) Equal(other KeySpec) bool {
	if k.Mode != other.Mode || len(k.Strokes) != len(other.Strokes) {
		return false
	}
	for i := range k.Strokes {
		if k.Strokes[i] != other.Strokes[i] {
			return false
		}
	}
	return true
}

// canonicalKeyAlias maps lower-case key names and aliases to their canonical
// key name and reports whether the result is a known valid non-modifier key.
func canonicalKeyAlias(s string) (string, bool) {
	switch s {
	case "esc", "escape":
		return "escape", true
	case "return", "ret", "cr", "enter":
		return "enter", true
	case "bs", "backspace":
		return "backspace", true
	case "del", "delete":
		return "delete", true
	case "spc", "space":
		return "space", true
	case "tab":
		return "tab", true
	case "up", "arrowup":
		return "up", true
	case "down", "arrowdown":
		return "down", true
	case "left", "arrowleft":
		return "left", true
	case "right", "arrowright":
		return "right", true
	case "home":
		return "home", true
	case "end":
		return "end", true
	case "pgup", "pageup", "page_up", "page-up":
		return "pageup", true
	case "pgdn", "pgdown", "pagedown", "page_down", "page-down":
		return "pagedown", true
	case "ins", "insert":
		return "insert", true
	case "plus":
		return "+", true
	case "minus", "dash":
		return "-", true
	case "equal", "equals":
		return "=", true
	case "comma":
		return ",", true
	case "period", "dot":
		return ".", true
	case "slash":
		return "/", true
	case "backslash":
		return "\\", true
	case "semicolon":
		return ";", true
	case "quote", "apostrophe":
		return "'", true
	case "backquote", "grave", "backtick":
		return "`", true
	case "lbracket", "bracketleft":
		return "[", true
	case "rbracket", "bracketright":
		return "]", true
	default:
		return "", false
	}
}

// shiftedSymbolTable maps shifted US-layout ASCII punctuation characters to their
// unshifted base key, implicitly adding the "shift" modifier, without map lookup overhead.
var shiftedSymbolTable = [128]byte{
	'|': '\\',
	'~': '`',
	'!': '1',
	'@': '2',
	'#': '3',
	'$': '4',
	'%': '5',
	'^': '6',
	'&': '7',
	'*': '8',
	'(': '9',
	')': '0',
	'_': '-',
	'{': '[',
	'}': ']',
	':': ';',
	'"': '\'',
	'<': ',',
	'>': '.',
	'?': '/',
}

var singleASCIIKeyStrings = func() [128]string {
	var t [128]string
	for i := 0; i < 128; i++ {
		t[i] = string(byte(i))
	}
	return t
}()

var shiftedStrokeStrings = func() [128]string {
	var t [128]string
	for i, base := range shiftedSymbolTable {
		if base != 0 {
			t[i] = "shift+" + string(base)
		}
	}
	return t
}()

// FormatStrokeDisplay formats a canonical stroke for display in `weft keymap`
// and Key Sequence Hints HUDs.
func FormatStrokeDisplay(canonicalStroke string) string {
	if canonicalStroke == "" {
		return ""
	}
	if canonicalStroke == "escape" {
		return "esc"
	}
	if strings.HasSuffix(canonicalStroke, "+escape") {
		return canonicalStroke[:len(canonicalStroke)-len("escape")] + "esc"
	}
	return canonicalStroke
}

// FormatDisplay parses a key specification and returns its `weft keymap` display
// string using the current platform's AppleKeys default.
func FormatDisplay(spec string) (string, error) {
	return FormatDisplayWith(spec, DefaultAppleKeys())
}

// FormatDisplayWith parses a key specification with the given AppleKeys flag
// and returns its `weft keymap` display string.
func FormatDisplayWith(spec string, apple bool) (string, error) {
	ks, err := ParseKeySpecWith(spec, apple)
	if err != nil {
		return "", err
	}
	return ks.Display(), nil
}

// ParseKeySpec parses and normalizes a Weft key specification (optional
// `<mode>/` prefix and `>` or space-separated chord strokes) using the current
// platform's AppleKeys default.
func ParseKeySpec(spec string) (KeySpec, error) {
	return ParseKeySpecWith(spec, DefaultAppleKeys())
}

// ParseKeySpecWith parses and normalizes a Weft key specification with explicit
// AppleKeys control ("mod" -> "cmd" when apple is true, "ctrl" otherwise).
func ParseKeySpecWith(spec string, apple bool) (KeySpec, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return KeySpec{}, fmt.Errorf("empty key specification")
	}

	var mode string
	seqPart := trimmed
	if idx := strings.IndexByte(trimmed, '/'); idx > 0 {
		prefix := trimmed[:idx]
		if isValidModeName(prefix) {
			mode = strings.ToLower(prefix)
			seqPart = strings.TrimSpace(trimmed[idx+1:])
			if seqPart == "" {
				return KeySpec{}, fmt.Errorf("empty key sequence after mode %q in %q", mode, spec)
			}
		}
	}

	rawTokens, err := splitChordTokens(seqPart)
	if err != nil {
		return KeySpec{}, fmt.Errorf("invalid key spec %q: %w", spec, err)
	}
	if len(rawTokens) == 0 {
		return KeySpec{}, fmt.Errorf("empty key specification %q", spec)
	}

	strokes := make([]string, 0, len(rawTokens))
	for _, raw := range rawTokens {
		norm, err := NormalizeStrokeWith(raw, apple)
		if err != nil {
			return KeySpec{}, fmt.Errorf("invalid key spec %q: %w", spec, err)
		}
		strokes = append(strokes, norm)
	}

	return KeySpec{
		Mode:    mode,
		Strokes: strokes,
	}, nil
}

// NormalizeStroke normalizes a single key stroke using the current platform's
// AppleKeys default.
func NormalizeStroke(raw string) (string, error) {
	return NormalizeStrokeWith(raw, DefaultAppleKeys())
}

const (
	modBitCtrl uint8 = 1 << iota
	modBitAlt
	modBitShift
	modBitCmd
)

func normalizeModifierBit(tok string, apple bool) (uint8, bool) {
	s := strings.TrimSpace(tok)
	switch s {
	case "ctrl", "control", "ctl":
		return modBitCtrl, true
	case "alt", "opt", "option":
		return modBitAlt, true
	case "shift":
		return modBitShift, true
	case "cmd", "command", "super", "meta", "win", "logo", "gui":
		return modBitCmd, true
	case "mod", "primary":
		if apple {
			return modBitCmd, true
		}
		return modBitCtrl, true
	}
	if len(s) == 0 || len(s) > 7 {
		return 0, false
	}
	var low [8]byte
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return 0, false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
			hasUpper = true
		}
		low[i] = c
	}
	if !hasUpper {
		return 0, false
	}
	switch string(low[:len(s)]) {
	case "ctrl", "control", "ctl":
		return modBitCtrl, true
	case "alt", "opt", "option":
		return modBitAlt, true
	case "shift":
		return modBitShift, true
	case "cmd", "command", "super", "meta", "win", "logo", "gui":
		return modBitCmd, true
	case "mod", "primary":
		if apple {
			return modBitCmd, true
		}
		return modBitCtrl, true
	default:
		return 0, false
	}
}

func needsLower(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] >= 'A' && s[i] <= 'Z') || s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// NormalizeStrokeWith normalizes a single key stroke (e.g. "Ctrl+Shift+P",
// "mod+t", "esc", "|") into canonical modifier order ("ctrl", "alt", "shift",
// "cmd") plus canonical key name.
func NormalizeStrokeWith(raw string, apple bool) (string, error) {
	// Ultra-fast path for single canonical lowercase alphanumeric keys ("a".."z", "0".."9")
	// and shifted US punctuation symbols ("|", "!", etc.).
	if len(raw) == 1 {
		b := raw[0]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
			return raw, nil
		}
		if b < 128 && shiftedStrokeStrings[b] != "" {
			return shiftedStrokeStrings[b], nil
		}
	}

	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty key stroke")
	}

	var mods uint8
	var keyToken string
	canonical := true
	var lastBit uint8

	if s == "+" {
		keyToken = "+"
	} else {
		var modPrefix string
		hasModPrefix := false
		if strings.HasSuffix(s, "++") {
			modPrefix = s[:len(s)-2]
			if modPrefix == "" {
				return "", fmt.Errorf("malformed stroke %q", s)
			}
			hasModPrefix = true
			keyToken = "+"
		} else if strings.HasSuffix(s, "+") {
			return "", fmt.Errorf("dangling '+' in stroke %q", s)
		} else if lastPlus := strings.LastIndexByte(s, '+'); lastPlus >= 0 {
			modPrefix = s[:lastPlus]
			hasModPrefix = true
			keyToken = strings.TrimSpace(s[lastPlus+1:])
			if keyToken == "" {
				return "", fmt.Errorf("missing key in stroke %q", s)
			}
			if len(keyToken) != len(s)-lastPlus-1 {
				canonical = false
			}
		} else {
			keyToken = s
		}

		if hasModPrefix {
			if modPrefix == "" {
				return "", fmt.Errorf("empty modifier in stroke %q", s)
			}
			for rest := modPrefix; ; {
				part, after, hasPlus := strings.Cut(rest, "+")
				trimmedPart := strings.TrimSpace(part)
				if trimmedPart == "" {
					return "", fmt.Errorf("empty modifier in stroke %q", s)
				}
				bit, ok := normalizeModifierBit(trimmedPart, apple)
				if !ok {
					return "", fmt.Errorf("unknown modifier %q in stroke %q", trimmedPart, raw)
				}
				if mods&bit != 0 || bit <= lastBit {
					canonical = false
				}
				if canonical {
					var canonName string
					switch bit {
					case modBitCtrl:
						canonName = "ctrl"
					case modBitAlt:
						canonName = "alt"
					case modBitShift:
						canonName = "shift"
					case modBitCmd:
						canonName = "cmd"
					}
					if part != canonName {
						canonical = false
					}
				}
				mods |= bit
				lastBit = bit
				if !hasPlus {
					break
				}
				rest = after
			}
		}
	}

	// Check shifted punctuation before lowercasing so symbols map accurately.
	if len(keyToken) == 1 {
		b := keyToken[0]
		if b < 128 && shiftedSymbolTable[b] != 0 {
			mods |= modBitShift
			keyToken = singleASCIIKeyStrings[shiftedSymbolTable[b]]
			canonical = false
		} else if b >= 'A' && b <= 'Z' {
			keyToken = singleASCIIKeyStrings[b+('a'-'A')]
			canonical = false
		} else if b <= 0x20 || b >= 0x7f {
			return "", fmt.Errorf("invalid key %q in stroke %q", keyToken, raw)
		}
	} else {
		if needsLower(keyToken) {
			keyToken = strings.ToLower(keyToken)
			canonical = false
		}
		if alias, ok := canonicalKeyAlias(keyToken); ok {
			if alias != keyToken {
				keyToken = alias
				canonical = false
			}
		} else {
			// Reject bare modifier names used as the key itself.
			if _, isMod := normalizeModifierBit(keyToken, apple); isMod {
				return "", fmt.Errorf("modifier %q cannot be used without a key in stroke %q", keyToken, raw)
			}
			if !isValidCanonicalKey(keyToken) {
				return "", fmt.Errorf("invalid key %q in stroke %q", keyToken, raw)
			}
		}
	}

	if canonical {
		return s, nil
	}
	if mods == 0 {
		return keyToken, nil
	}

	var buf [64]byte
	out := buf[:0]
	if mods&modBitCtrl != 0 {
		out = append(out, "ctrl+"...)
	}
	if mods&modBitAlt != 0 {
		out = append(out, "alt+"...)
	}
	if mods&modBitShift != 0 {
		out = append(out, "shift+"...)
	}
	if mods&modBitCmd != 0 {
		out = append(out, "cmd+"...)
	}
	out = append(out, keyToken...)
	return string(out), nil
}

// isValidCanonicalKey reports whether key is a valid canonical non-modifier key name.
func isValidCanonicalKey(key string) bool {
	if key == "" {
		return false
	}
	// Fast path for single printable ASCII byte (a-z, 0-9, punctuation).
	if len(key) == 1 {
		b := key[0]
		return b > 0x20 && b < 0x7f
	}
	switch key {
	case "escape", "enter", "backspace", "delete", "space", "tab",
		"up", "down", "left", "right",
		"home", "end", "pageup", "pagedown", "insert":
		return true
	}
	// Function keys f1..f24.
	if len(key) >= 2 && len(key) <= 3 && key[0] == 'f' {
		n := 0
		valid := true
		for i := 1; i < len(key); i++ {
			if key[i] < '0' || key[i] > '9' {
				valid = false
				break
			}
			n = n*10 + int(key[i]-'0')
		}
		if valid && n >= 1 && n <= 24 {
			return true
		}
	}
	// Single printable non-whitespace rune.
	r, size := utf8.DecodeRuneInString(key)
	return size == len(key) && unicode.IsPrint(r) && !unicode.IsSpace(r)
}

// isValidModeName reports whether s is a valid Weft mode identifier
// ([a-zA-Z_][a-zA-Z0-9_-]*).
func isValidModeName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_') {
				return false
			}
			continue
		}
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func normalizeModifier(tok string, apple bool) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "ctrl", "control", "ctl":
		return "ctrl", true
	case "alt", "opt", "option":
		return "alt", true
	case "shift":
		return "shift", true
	case "cmd", "command", "super", "meta", "win", "logo", "gui":
		return "cmd", true
	case "mod", "primary":
		if apple {
			return "cmd", true
		}
		return "ctrl", true
	default:
		return "", false
	}
}

func isModifierToken(tok string) bool {
	_, ok := normalizeModifier(tok, true)
	return ok
}

func endsWithModifier(tok string) bool {
	s := tok
	if idx := strings.LastIndexByte(s, '+'); idx >= 0 {
		s = s[idx+1:]
	}
	return isModifierToken(s)
}

// splitChordTokens splits a key sequence on '>' and whitespace while preserving
// spaces around '+' joining modifiers to keys and allowing '>' as a key after
// '+' or as a standalone/post-separator key.
func splitChordTokens(s string) ([]string, error) {
	var raw []string
	var sepBefore []bool
	var cur strings.Builder

	expectStroke := false
	pendingSep := false

	flush := func() {
		if cur.Len() > 0 {
			raw = append(raw, cur.String())
			sepBefore = append(sepBefore, pendingSep)
			cur.Reset()
			pendingSep = false
		}
	}

	for i := 0; i < len(s); {
		b := s[i]
		if unicode.IsSpace(rune(b)) {
			flush()
			i++
			for i < len(s) && unicode.IsSpace(rune(s[i])) {
				i++
			}
			continue
		}

		if b == '>' {
			curStr := cur.String()
			// Case 1: '>' immediately follows '+' (e.g. "cmd+>"), so it's the key.
			if len(curStr) > 0 && curStr[len(curStr)-1] == '+' {
				cur.WriteByte(b)
				expectStroke = false
				i++
				continue
			}
			// Case 2: Standalone '>' at start of sequence, or '>' right after a '>'
			// chord separator (e.g. "ctrl+a>>").
			if len(curStr) == 0 && (len(raw) == 0 || expectStroke) {
				if len(raw) == 0 && i+1 < len(s) && !unicode.IsSpace(rune(s[i+1])) {
					return nil, fmt.Errorf("unexpected leading '>'")
				}
				cur.WriteByte(b)
				expectStroke = false
				i++
				continue
			}
			// Case 3: Chord separator '>'.
			flush()
			expectStroke = true
			pendingSep = true
			i++
			continue
		}

		cur.WriteByte(b)
		expectStroke = false
		i++
	}
	flush()

	if expectStroke {
		return nil, fmt.Errorf("dangling chord separator '>'")
	}

	// Merge whitespace-separated modifier joins such as "ctrl + a" or "shift + cmd + p"
	// without merging across an explicit '>' chord separator.
	merged := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		tok := raw[i]
		for i+1 < len(raw) && !sepBefore[i+1] {
			next := raw[i+1]
			if strings.HasSuffix(tok, "+") && tok != "+" && !strings.HasSuffix(tok, "++") {
				tok += next
				i++
				continue
			}
			if strings.HasPrefix(next, "+") && endsWithModifier(tok) {
				tok += next
				i++
				continue
			}
			break
		}
		merged = append(merged, tok)
	}
	return merged, nil
}
