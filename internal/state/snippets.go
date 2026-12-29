package state

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Snippet represents a reusable terminal command or workflow saved across sessions.
type Snippet struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Command string `json:"command"`
	Tag     string `json:"tag,omitempty"`
	AutoRun bool   `json:"auto_run"`
}

// DefaultSnippets returns a curated starter set of everyday developer workflows.
func DefaultSnippets() []Snippet {
	return []Snippet{
		{
			ID:      "snip-git-status",
			Title:   "Git Status & Branch",
			Command: "git status -sb",
			Tag:     "git",
			AutoRun: true,
		},
		{
			ID:      "snip-git-log",
			Title:   "Git Compact Graph",
			Command: "git log --oneline --graph --decorate -n 20",
			Tag:     "git",
			AutoRun: true,
		},
		{
			ID:      "snip-ports",
			Title:   "Listening TCP Ports",
			Command: "lsof -iTCP -sTCP:LISTEN -P -n",
			Tag:     "net",
			AutoRun: true,
		},
		{
			ID:      "snip-docker-ps",
			Title:   "Running Docker Containers",
			Command: `docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Ports}}"`,
			Tag:     "ops",
			AutoRun: true,
		},
		{
			ID:      "snip-go-test",
			Title:   "Go Test (Race Detector)",
			Command: "go test -race -count=1 ./...",
			Tag:     "dev",
			AutoRun: true,
		},
		{
			ID:      "snip-disk-usage",
			Title:   "Top Directory Sizes",
			Command: "du -sh * | sort -hr | head -n 15",
			Tag:     "sys",
			AutoRun: true,
		},
		{
			ID:      "snip-ssh-tunnel",
			Title:   "SSH Local Port Forward",
			Command: "ssh -N -L 8080:127.0.0.1:8080 user@host",
			Tag:     "net",
			AutoRun: false,
		},
	}
}

// AddSnippet saves a new snippet to the persisted library.
func (s *Store) AddSnippet(title, command, tag string, autoRun bool) Snippet {
	title = strings.TrimSpace(title)
	command = strings.TrimSpace(command)
	tag = strings.TrimSpace(tag)
	if title == "" {
		title = command
		if len(title) > 28 {
			title = title[:28] + "…"
		}
	}
	sn := Snippet{
		ID:      fmt.Sprintf("snip-%d", time.Now().UnixNano()),
		Title:   title,
		Command: command,
		Tag:     tag,
		AutoRun: autoRun,
	}
	cur := append([]Snippet{sn}, s.Snippets.Get()...)
	s.Snippets.Set(cur)
	if s.persistedSnippets != nil {
		s.persistedSnippets.Set(cur)
	}
	return sn
}

// DeleteSnippet removes a snippet by ID.
func (s *Store) DeleteSnippet(id string) {
	cur := s.Snippets.Get()
	next := make([]Snippet, 0, len(cur))
	for _, sn := range cur {
		if sn.ID != id {
			next = append(next, sn)
		}
	}
	s.Snippets.Set(next)
	if s.persistedSnippets != nil {
		s.persistedSnippets.Set(next)
	}
}

// RunSnippet dispatches a snippet to the active pane (or all non-locked panes when Broadcast is enabled).
// If forceInsert is true, the command is pasted without a trailing newline even when AutoRun is true.
func (s *Store) RunSnippet(sn Snippet, forceInsert bool) int {
	if strings.TrimSpace(sn.Command) == "" {
		return 0
	}
	payload := sn.Command
	if sn.AutoRun && !forceInsert {
		payload += "\r"
	}
	return s.SendInputToActiveOrBroadcast(payload)
}

// SendInputToActiveOrBroadcast sends text to every unlocked pane in the active tab when Broadcast
// is enabled, or to the focused pane otherwise. Returns the number of panes written.
func (s *Store) SendInputToActiveOrBroadcast(text string) int {
	win := s.ActiveWindow()
	if win == nil {
		return 0
	}
	if win.Broadcast && win.Layout != nil {
		sent := 0
		payload := []byte(text)
		sendTo := func(bid string) bool {
			blk := s.Blocks[bid]
			if blk == nil || blk.ReadOnly || blk.Terminal == nil {
				return true
			}
			blk.Terminal.Send(payload)
			sent++
			return true
		}
		if win.Layout.Tiled != nil && win.Layout.Tiled.Tree != nil {
			win.Layout.Tiled.Tree.ForEachBlock(sendTo)
		}
		for _, layer := range win.Layout.Floating {
			if layer.Tree != nil {
				layer.Tree.ForEachBlock(sendTo)
			}
		}
		return sent
	}
	blk := s.ActiveBlock()
	if blk == nil || blk.Terminal == nil {
		return 0
	}
	if blk.ReadOnly {
		s.Notify(s.Strings().PaneLockedNotice)
		return 0
	}
	blk.Terminal.Send([]byte(text))
	return 1
}

// ShellQuotePath wraps a filesystem path in POSIX single-quote escaping when needed.
func ShellQuotePath(path string) string {
	if path == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(path); i++ {
		c := path[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || c == '.' || c == '_' || c == '-' || c == ':' || c == '+' || c == '@' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// FormatDroppedPaths converts dropped file:// URLs or raw paths into a space-separated POSIX-escaped string.
func FormatDroppedPaths(uris []string) string {
	if len(uris) == 0 {
		return ""
	}
	total := 0
	for _, u := range uris {
		total += len(u) + 3
	}
	var b strings.Builder
	b.Grow(total)
	wrote := false
	for _, raw := range uris {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		path := raw
		if strings.HasPrefix(raw, "file://") {
			rest := raw[len("file://"):]
			// Fast path for local file:///path without query/fragment (avoids full url.URL allocation).
			if strings.HasPrefix(rest, "/") && strings.IndexAny(rest, "?#") < 0 {
				if strings.IndexByte(rest, '%') < 0 {
					path = rest
				} else if unescaped, err := url.PathUnescape(rest); err == nil {
					path = unescaped
				} else {
					path = rest
				}
				if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
					path = path[1:] // file:///C:/dir is C:/dir on Windows.
				}
			} else if u, err := url.Parse(raw); err == nil && u.Path != "" {
				path = u.Path
				if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
					path = path[1:] // file:///C:/dir is C:/dir on Windows.
				} else if u.Host != "" && u.Host != "localhost" {
					path = "//" + u.Host + path // A share on another computer.
				}
			}
		}
		if wrote {
			b.WriteByte(' ')
		}
		writeShellQuotedPath(&b, path)
		wrote = true
	}
	return b.String()
}

func writeShellQuotedPath(b *strings.Builder, path string) {
	if path == "" {
		b.WriteString("''")
		return
	}
	safe := true
	for i := 0; i < len(path); i++ {
		c := path[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || c == '.' || c == '_' || c == '-' || c == ':' || c == '+' || c == '@' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		b.WriteString(path)
		return
	}
	b.WriteByte('\'')
	for rest := path; ; {
		idx := strings.IndexByte(rest, '\'')
		if idx < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:idx])
		b.WriteString(`'\''`)
		rest = rest[idx+1:]
	}
	b.WriteByte('\'')
}
