package agent

import (
	"bytes"
	"path/filepath"
	"strings"
)

// Kind identifies a supported AI coding agent.
type Kind string

const (
	KindUnknown  Kind = ""
	KindClaude   Kind = "claude"
	KindCodex    Kind = "codex"
	KindGemini   Kind = "gemini"
	KindOpenCode Kind = "opencode"
	KindAider    Kind = "aider"
	KindGoose    Kind = "goose"
	KindAmp      Kind = "amp"
	KindCursor   Kind = "cursor"
)

// Info describes a known AI coding agent's metadata and recognition signatures.
type Info struct {
	Kind          Kind     `json:"kind"`
	Name          string   `json:"name"`
	ShortName     string   `json:"short_name"`
	Commands      []string `json:"commands"`
	SupportsHooks bool     `json:"supports_hooks"`
}

var registry = []Info{
	{
		Kind:          KindClaude,
		Name:          "Claude Code",
		ShortName:     "Claude",
		Commands:      []string{"claude", "claude-code"},
		SupportsHooks: true,
	},
	{
		Kind:          KindCodex,
		Name:          "Codex",
		ShortName:     "Codex",
		Commands:      []string{"codex"},
		SupportsHooks: true,
	},
	{
		Kind:          KindGemini,
		Name:          "Gemini CLI",
		ShortName:     "Gemini",
		Commands:      []string{"gemini", "gemini-cli"},
		SupportsHooks: true,
	},
	{
		Kind:          KindOpenCode,
		Name:          "OpenCode",
		ShortName:     "OpenCode",
		Commands:      []string{"opencode"},
		SupportsHooks: false,
	},
	{
		Kind:          KindAider,
		Name:          "Aider",
		ShortName:     "Aider",
		Commands:      []string{"aider"},
		SupportsHooks: false,
	},
	{
		Kind:          KindGoose,
		Name:          "Goose",
		ShortName:     "Goose",
		Commands:      []string{"goose"},
		SupportsHooks: false,
	},
	{
		Kind:          KindAmp,
		Name:          "Amp",
		ShortName:     "Amp",
		Commands:      []string{"amp"},
		SupportsHooks: false,
	},
	{
		Kind:          KindCursor,
		Name:          "Cursor Agent",
		ShortName:     "Cursor",
		Commands:      []string{"cursor-agent"},
		SupportsHooks: false,
	},
}

// All returns metadata for all built-in coding agents.
func All() []Info {
	out := make([]Info, len(registry))
	copy(out, registry)
	return out
}

// Lookup finds an agent by Kind, command name, short name, or display name (case-insensitive).
func Lookup(idOrName string) (Info, bool) {
	key := strings.ToLower(strings.TrimSpace(idOrName))
	if key == "" {
		return Info{}, false
	}
	for _, info := range registry {
		if strings.EqualFold(string(info.Kind), key) ||
			strings.EqualFold(info.Name, key) ||
			strings.EqualFold(info.ShortName, key) {
			return info, true
		}
		for _, cmd := range info.Commands {
			if strings.EqualFold(cmd, key) {
				return info, true
			}
		}
	}
	return Info{}, false
}

// IdentifyFromCommand extracts a known coding agent from a shell command line
// (handling env assignments and launchers such as env, npx, bunx, uvx, pnpm dlx).
func IdentifyFromCommand(cmdline string) (Info, bool) {
	fields := strings.Fields(strings.TrimSpace(cmdline))
	if len(fields) == 0 {
		return Info{}, false
	}
	i := 0
	for i < len(fields) {
		tok := fields[i]
		// Skip leading VAR=val environment assignments.
		if strings.Contains(tok, "=") && !strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "/") {
			i++
			continue
		}
		base := strings.ToLower(filepath.Base(tok))
		switch base {
		case "env", "sudo", "time", "nice", "nohup":
			i++
			for i < len(fields) && strings.HasPrefix(fields[i], "-") {
				i++
			}
			continue
		case "npx", "bunx", "uvx":
			i++
			for i < len(fields) && strings.HasPrefix(fields[i], "-") {
				i++
			}
			if i < len(fields) {
				pkg := normalizePackageToken(fields[i])
				if info, ok := matchPackageOrCmd(pkg); ok {
					return info, true
				}
			}
			return Info{}, false
		case "pnpm", "yarn":
			if i+1 < len(fields) && (fields[i+1] == "dlx" || fields[i+1] == "exec") {
				i += 2
				continue
			}
		}
		if info, ok := matchPackageOrCmd(base); ok {
			return info, true
		}
		return Info{}, false
	}
	return Info{}, false
}

func normalizePackageToken(tok string) string {
	tok = strings.ToLower(strings.TrimSpace(tok))
	// Strip @version suffix (keep leading @scope/).
	if idx := strings.LastIndex(tok, "@"); idx > 0 {
		tok = tok[:idx]
	}
	return tok
}

var (
	litClaude        = []byte("claude")
	litClaudeCode    = []byte("claude code")
	litClaudeSp      = []byte("claude ")
	litWelcomeClaude = []byte("welcome to claude")
	litCodex         = []byte("codex")
	litOpenAICodex   = []byte("openai codex")
	litCodexSp       = []byte("codex ")
	litCodexCLI      = []byte("codex cli")
	litGemini        = []byte("gemini")
	litGeminiCLI     = []byte("gemini cli")
	litGeminiSp      = []byte("gemini ")
	litGoogleGemini  = []byte("google gemini")
	litOpenCode      = []byte("opencode")
	litOpenCodeSpace = []byte("opencode ")
	litCtrlPlus      = []byte("ctrl+")
	litAider         = []byte("aider")
	litAiderSp       = []byte("aider ")
	litAiderColon    = []byte("aider:")
	litAiderV        = []byte("aider v")
	litAiderChat     = []byte("aider.chat")
	litGoose         = []byte("goose")
	litGooseSp       = []byte("goose ")
	litStartingGoose = []byte("starting goose")
	litGooseSession  = []byte("goose session")
	litAmpSp         = []byte("amp ")
	litAmpCode       = []byte("amp code")
	litCursorAgentD  = []byte("cursor-agent")
	litCursorAgentS  = []byte("cursor agent")
)

func infoByKind(k Kind) (Info, bool) {
	for i := range registry {
		if registry[i].Kind == k {
			return registry[i], true
		}
	}
	return Info{}, false
}

func matchPackageOrCmd(tok string) (Info, bool) {
	switch tok {
	case "@anthropic-ai/claude-code", "claude", "claude-code":
		return infoByKind(KindClaude)
	case "@openai/codex", "codex":
		return infoByKind(KindCodex)
	case "@google/gemini-cli", "gemini", "gemini-cli":
		return infoByKind(KindGemini)
	case "opencode", "opencode-ai":
		return infoByKind(KindOpenCode)
	case "aider", "aider-chat":
		return infoByKind(KindAider)
	case "goose":
		return infoByKind(KindGoose)
	case "@sourcegraph/amp", "amp":
		return infoByKind(KindAmp)
	case "cursor-agent":
		return infoByKind(KindCursor)
	}
	return Info{}, false
}

func toLowerASCIIBytes(dst []byte, src string) []byte {
	dst = dst[:len(src)]
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst[i] = c
	}
	return dst
}

// IdentifyFromTitle detects an active coding agent from a terminal window title (OSC 0/2).
func IdentifyFromTitle(title string) (Info, bool) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Info{}, false
	}
	// Strip common leading spinner/status runes emitted by Claude Code / Codex / Gemini.
	cleanedOrig := strings.TrimSpace(strings.TrimLeftFunc(trimmed, func(r rune) bool {
		return isSpinnerRune(r) || r == '✳' || r == '✦' || r == '●' || r == '○' || r == '·' || r == '-'
	}))
	if len(cleanedOrig) <= 256 {
		var stack [256]byte
		cleaned := toLowerASCIIBytes(stack[:], cleanedOrig)
		switch {
		case bytes.Contains(cleaned, litClaudeCode) || string(cleaned) == "claude" || bytes.HasPrefix(cleaned, litClaudeSp):
			return infoByKind(KindClaude)
		case bytes.Contains(cleaned, litOpenAICodex) || string(cleaned) == "codex" || bytes.HasPrefix(cleaned, litCodexSp):
			return infoByKind(KindCodex)
		case bytes.Contains(cleaned, litGeminiCLI) || string(cleaned) == "gemini" || bytes.HasPrefix(cleaned, litGeminiSp) || strings.HasPrefix(trimmed, "✦"):
			return infoByKind(KindGemini)
		case bytes.Contains(cleaned, litOpenCode):
			return infoByKind(KindOpenCode)
		case string(cleaned) == "aider" || bytes.HasPrefix(cleaned, litAiderSp) || bytes.Contains(cleaned, litAiderColon):
			return infoByKind(KindAider)
		case string(cleaned) == "goose" || bytes.HasPrefix(cleaned, litGooseSp):
			return infoByKind(KindGoose)
		case string(cleaned) == "amp" || bytes.HasPrefix(cleaned, litAmpSp) || bytes.Contains(cleaned, litAmpCode):
			return infoByKind(KindAmp)
		case bytes.Contains(cleaned, litCursorAgentD) || bytes.Contains(cleaned, litCursorAgentS):
			return infoByKind(KindCursor)
		}
		return Info{}, false
	}
	cleaned := strings.ToLower(cleanedOrig)
	switch {
	case strings.Contains(cleaned, "claude code") || cleaned == "claude" || strings.HasPrefix(cleaned, "claude "):
		return infoByKind(KindClaude)
	case strings.Contains(cleaned, "openai codex") || cleaned == "codex" || strings.HasPrefix(cleaned, "codex "):
		return infoByKind(KindCodex)
	case strings.Contains(cleaned, "gemini cli") || cleaned == "gemini" || strings.HasPrefix(cleaned, "gemini ") || strings.HasPrefix(trimmed, "✦"):
		return infoByKind(KindGemini)
	case strings.Contains(cleaned, "opencode"):
		return infoByKind(KindOpenCode)
	case cleaned == "aider" || strings.HasPrefix(cleaned, "aider ") || strings.Contains(cleaned, "aider:"):
		return infoByKind(KindAider)
	case cleaned == "goose" || strings.HasPrefix(cleaned, "goose "):
		return infoByKind(KindGoose)
	case cleaned == "amp" || strings.HasPrefix(cleaned, "amp ") || strings.Contains(cleaned, "amp code"):
		return infoByKind(KindAmp)
	case strings.Contains(cleaned, "cursor-agent") || strings.Contains(cleaned, "cursor agent"):
		return infoByKind(KindCursor)
	}
	return Info{}, false
}

// IdentifyFromText detects an agent from distinctive startup banners or status footers.
func IdentifyFromText(text string) (Info, bool) {
	if len(text) <= maxRecentBytes {
		var stack [maxRecentBytes]byte
		return identifyFromLowerBytes(toLowerASCIIBytes(stack[:], text))
	}
	return identifyFromLowerBytes([]byte(strings.ToLower(text)))
}

func identifyFromLowerBytes(lower []byte) (Info, bool) {
	if bytes.Contains(lower, litClaude) && (bytes.Contains(lower, litClaudeCode) || bytes.Contains(lower, litWelcomeClaude)) {
		return infoByKind(KindClaude)
	}
	if bytes.Contains(lower, litCodex) && (bytes.Contains(lower, litOpenAICodex) || bytes.Contains(lower, litCodexCLI)) {
		return infoByKind(KindCodex)
	}
	if bytes.Contains(lower, litGemini) && (bytes.Contains(lower, litGeminiCLI) || bytes.Contains(lower, litGoogleGemini)) {
		return infoByKind(KindGemini)
	}
	if bytes.Contains(lower, litOpenCodeSpace) && bytes.Contains(lower, litCtrlPlus) {
		return infoByKind(KindOpenCode)
	}
	if bytes.Contains(lower, litAider) && (bytes.Contains(lower, litAiderV) || bytes.Contains(lower, litAiderChat)) {
		return infoByKind(KindAider)
	}
	if bytes.Contains(lower, litGoose) && (bytes.Contains(lower, litStartingGoose) || bytes.Contains(lower, litGooseSession)) {
		return infoByKind(KindGoose)
	}
	return Info{}, false
}

func isShellTitle(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	first := t
	if idx := strings.IndexAny(t, " \t\r\n"); idx >= 0 {
		first = t[:idx]
	}
	base := filepath.Base(first)
	base = strings.TrimPrefix(base, "-")
	if len(base) > 16 {
		return false
	}
	var stack [16]byte
	switch string(toLowerASCIIBytes(stack[:], base)) {
	case "zsh", "bash", "fish", "sh", "dash", "ksh", "tcsh", "csh", "nu", "pwsh", "powershell", "cmd.exe":
		return true
	}
	return false
}

func isSpinnerRune(r rune) bool {
	// Braille spinner block U+2800..U+28FF plus Claude/Codex asterisk/star spinners.
	if r >= 0x2800 && r <= 0x28ff {
		return true
	}
	switch r {
	case '✢', '✶', '✻', '✽', '⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏', '◐', '◓', '◑', '◒':
		return true
	}
	return false
}
