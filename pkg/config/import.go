package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ImportedConfig holds normalized terminal settings extracted from another terminal's config
// (Ghostty, Kitty, or Alacritty) ready to apply to Weft's init.lua or settings.json.
type ImportedConfig struct {
	Source   string         `json:"source"`
	Path     string         `json:"path"`
	Settings map[string]any `json:"settings"`
	Warnings []string       `json:"warnings,omitempty"`
}

// DefaultExternalConfigPath resolves the standard config file path for ghostty, kitty, or alacritty.
func DefaultExternalConfigPath(format string) string {
	home, _ := os.UserHomeDir()
	cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgHome == "" && home != "" {
		cfgHome = filepath.Join(home, ".config")
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "ghostty":
		candidates := []string{
			filepath.Join(cfgHome, "ghostty", "config"),
		}
		if runtime.GOOS == "darwin" && home != "" {
			candidates = append(candidates,
				filepath.Join(home, "Library", "Application Support", "com.mitchellh.ghostty", "config"),
			)
		}
		for _, p := range candidates {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		return candidates[0]
	case "kitty":
		return filepath.Join(cfgHome, "kitty", "kitty.conf")
	case "alacritty":
		candidates := []string{
			filepath.Join(cfgHome, "alacritty", "alacritty.toml"),
			filepath.Join(cfgHome, "alacritty.toml"),
		}
		for _, p := range candidates {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		return candidates[0]
	default:
		return ""
	}
}

// ImportExternalConfig parses a Ghostty, Kitty, or Alacritty config file into Weft settings.
func ImportExternalConfig(format, path string) (*ImportedConfig, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "ghostty"
	}
	if strings.TrimSpace(path) == "" {
		path = DefaultExternalConfigPath(format)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s config %q: %w", format, path, err)
	}
	res := &ImportedConfig{
		Source:   format,
		Path:     path,
		Settings: map[string]any{},
	}
	switch format {
	case "ghostty":
		parseGhosttyConfig(string(raw), res)
	case "kitty":
		parseKittyConfig(string(raw), res)
	case "alacritty":
		if err := parseAlacrittyConfig(raw, res); err != nil {
			return nil, fmt.Errorf("parse %s config %q: %w", format, path, err)
		}
	default:
		return nil, fmt.Errorf("unsupported import format %q (supported: ghostty, kitty, alacritty)", format)
	}
	return res, nil
}

// RenderLuaSnippet formats imported settings as valid Weft init.lua lines.
func (c *ImportedConfig) RenderLuaSnippet() string {
	var b strings.Builder
	fmt.Fprintf(&b, "-- Imported from %s (%s)\n", c.Source, c.Path)
	keys := make([]string, 0, len(c.Settings))
	for k := range c.Settings {
		keys = append(keys, k)
	}
	// Deterministic key order.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		v := c.Settings[k]
		switch tv := v.(type) {
		case string:
			fmt.Fprintf(&b, "weft.setting(%q, %q)\n", k, tv)
		case bool:
			fmt.Fprintf(&b, "weft.setting(%q, %t)\n", k, tv)
		case int:
			fmt.Fprintf(&b, "weft.setting(%q, %d)\n", k, tv)
		case float64:
			fmt.Fprintf(&b, "weft.setting(%q, %g)\n", k, tv)
		}
	}
	return b.String()
}

func parseGhosttyConfig(text string, out *ImportedConfig) {
	familySet := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "font-family":
			// Later families are fallbacks for the first, and an empty one starts the list again.
			switch {
			case v == "":
				delete(out.Settings, "font_family")
				familySet = false
			case !familySet:
				out.Settings["font_family"] = v
				familySet = true
			}
		case "font-size":
			if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 8 && n <= 48 {
				out.Settings["font_size"] = n
			}
		case "theme":
			if strings.Contains(v, "dark:") || strings.Contains(v, "light:") {
				for _, part := range strings.Split(v, ",") {
					part = strings.TrimSpace(part)
					if strings.HasPrefix(part, "dark:") {
						out.Settings["dark_theme"] = strings.TrimSpace(strings.TrimPrefix(part, "dark:"))
					} else if strings.HasPrefix(part, "light:") {
						out.Settings["light_theme"] = strings.TrimSpace(strings.TrimPrefix(part, "light:"))
					}
				}
			} else if v != "" {
				out.Settings["dark_theme"] = v
				out.Settings["light_theme"] = v
			}
		case "cursor-style":
			switch strings.ToLower(v) {
			case "block", "bar", "underline":
				out.Settings["cursor_style"] = strings.ToLower(v)
			}
		case "cursor-style-blink":
			if b, ok := parseImportBool(v); ok {
				out.Settings["cursor_blink"] = b
			}
		case "background-opacity":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f < 0.99 {
				out.Settings["transparent"] = true
			}
		case "macos-option-as-alt":
			if v == "true" || v == "left" || v == "right" {
				out.Settings["option_as_meta"] = true
			} else if v == "false" {
				out.Settings["option_as_meta"] = false
			}
		case "scrollback-limit":
			if bytesVal, err := strconv.Atoi(v); err == nil && bytesVal > 0 {
				mb := bytesVal / (1024 * 1024)
				if mb < 1 {
					mb = 1
				}
				if mb > 256 {
					mb = 256
				}
				out.Settings["scrollback_mb"] = mb
			}
		case "minimum-contrast":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 1 && f <= 21 {
				out.Settings["minimum_contrast"] = f
			}
		case "window-padding-x":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
				out.Settings["padding_x"] = f
			}
		case "window-padding-y":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
				out.Settings["padding_y"] = f
			}
		case "clipboard-read":
			out.Settings["allow_clipboard_read"] = strings.EqualFold(v, "allow")
		case "clipboard-write":
			out.Settings["allow_clipboard_write"] = strings.EqualFold(v, "allow")
		}
	}
}

func parseKittyConfig(text string, out *ImportedConfig) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		k := strings.ToLower(fields[0])
		v := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		switch k {
		case "font_family":
			if family := kittyFontFamily(v); family != "" {
				out.Settings["font_family"] = family
			}
		case "font_size":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 8 && f <= 48 {
				out.Settings["font_size"] = f
			}
		case "cursor_shape":
			switch strings.ToLower(v) {
			case "block":
				out.Settings["cursor_style"] = "block"
			case "beam":
				out.Settings["cursor_style"] = "bar"
			case "underline":
				out.Settings["cursor_style"] = "underline"
			}
		case "cursor_blink_interval":
			if f, err := strconv.ParseFloat(strings.Fields(v)[0], 64); err == nil {
				out.Settings["cursor_blink"] = f != 0
			}
		case "background_opacity":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f < 0.99 {
				out.Settings["transparent"] = true
			}
		case "macos_option_as_alt":
			out.Settings["option_as_meta"] = v == "yes" || v == "both" || v == "left" || v == "right"
		}
	}
}

// kittyFontFamily returns the family a font_family value names, plain or as kitty's family="…" pattern, and "" for kitty's default font.
func kittyFontFamily(v string) string {
	if _, rest, ok := strings.Cut(v, "family="); ok {
		if quote := rest[:min(1, len(rest))]; quote == `"` || quote == "'" {
			family, _, _ := strings.Cut(rest[1:], quote)
			return family
		}
		family, _, _ := strings.Cut(rest, " ")
		return family
	}
	if v == "auto" || v == "monospace" {
		return ""
	}
	return v
}

// alacrittyCursorStyle is Alacritty's cursor style: the name of a shape, or a table with the shape and whether it blinks.
type alacrittyCursorStyle struct{ shape, blinking string }

func (c *alacrittyCursorStyle) read(v any) {
	switch v := v.(type) {
	case string:
		c.shape = v
	case map[string]any:
		c.shape, _ = v["shape"].(string)
		c.blinking, _ = v["blinking"].(string)
	}
}

func parseAlacrittyConfig(raw []byte, out *ImportedConfig) error {
	var conf struct {
		Font struct {
			Size   float64
			Normal struct{ Family string }
		}
		Window struct{ Opacity *float64 }
		Cursor struct{ Style any }
	}
	if err := toml.Unmarshal(raw, &conf); err != nil {
		return err
	}
	if conf.Font.Normal.Family != "" {
		out.Settings["font_family"] = conf.Font.Normal.Family
	}
	if n := conf.Font.Size; n >= 8 && n <= 48 {
		out.Settings["font_size"] = n
	}
	if o := conf.Window.Opacity; o != nil && *o < 0.99 {
		out.Settings["transparent"] = true
	}
	var cursor alacrittyCursorStyle
	cursor.read(conf.Cursor.Style)
	switch strings.ToLower(cursor.shape) {
	case "block", "underline":
		out.Settings["cursor_style"] = strings.ToLower(cursor.shape)
	case "beam":
		out.Settings["cursor_style"] = "bar"
	}
	switch strings.ToLower(cursor.blinking) {
	case "on", "always":
		out.Settings["cursor_blink"] = true
	case "off", "never":
		out.Settings["cursor_blink"] = false
	}
	return nil
}

func parseImportBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "1", "on":
		return true, true
	case "false", "no", "0", "off":
		return false, true
	default:
		return false, false
	}
}
