package osc

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// MaxBufferSize bounds the accumulated payload of a single OSC sequence (64 KiB)
// so malformed or unterminated sequences cannot cause unbounded memory growth.
const MaxBufferSize = 64 * 1024

// AgentProtocolEvent represents a parsed OSC 26 (Terminal Agent Protocol) report.
type AgentProtocolEvent struct {
	Agent     string
	State     string
	SessionID string
	Message   string
	Progress  int
}

// Callbacks receives parsed events emitted by the streaming OSC parser.
type Callbacks struct {
	OnStatus        func(protocol.ProgramStatus)
	OnProgress      func(protocol.ProgramStatus) // Optional: if nil, OSC 9;4 falls back to OnStatus.
	OnResume        func(protocol.ResumeRecord)
	OnNotification  func(protocol.TerminalNotification)
	OnAgentProtocol func(AgentProtocolEvent)
	OnDir           func(dir string)
	OnTitle         func(title string)
	OnClipboard     func(text string)
	OnShellPID      func(pid int)
}

type parseState uint8

const (
	stateGround parseState = iota
	stateESC
	stateOSC
	stateOSCESC
)

type osc99Pending struct {
	title string
	body  string
}

// Parser is a chunk-safe, concurrency-safe streaming parser for terminal OSC escape sequences.
// Feed raw PTY output chunks of any size (including 1-byte chunks) via Feed.
type Parser struct {
	mu       sync.Mutex
	cb       Callbacks
	state    parseState
	buf      []byte
	overflow bool
	osc99    map[string]*osc99Pending
	nowFunc  func() time.Time
}

// NewParser constructs a streaming OSC parser with the given callbacks.
func NewParser(cb Callbacks) *Parser {
	return &Parser{
		cb:      cb,
		nowFunc: func() time.Time { return time.Now().UTC() },
	}
}

// Reset clears any in-progress OSC sequence state.
func (p *Parser) Reset() {
	p.mu.Lock()
	p.state = stateGround
	p.buf = p.buf[:0]
	p.overflow = false
	p.mu.Unlock()
}

// Feed consumes raw bytes from a PTY output stream and invokes matching callbacks
// whenever complete OSC sequences terminate with BEL (\x07) or 7-bit ST (\x1b\\).
func (p *Parser) Feed(data []byte) {
	if len(data) == 0 {
		return
	}
	var completed []string

	p.mu.Lock()
	for _, b := range data {
		switch p.state {
		case stateGround:
			if b == 0x1b {
				p.state = stateESC
			}

		case stateESC:
			switch b {
			case ']':
				p.buf = p.buf[:0]
				p.overflow = false
				p.state = stateOSC
			case 0x1b:
				// Consecutive ESCs: stay in stateESC in case ']' follows.
			default:
				p.state = stateGround
			}

		case stateOSC:
			switch b {
			case 0x07: // BEL terminator
				if payload, ok := p.takeOSCLocked(); ok {
					completed = append(completed, payload)
				}
				p.state = stateGround
			case 0x1b: // Potential ST (\x1b\\) or interrupting escape sequence
				p.state = stateOSCESC
			case 0x18, 0x1a: // CAN / SUB aborts control string per ECMA-48
				p.buf = p.buf[:0]
				p.overflow = false
				p.state = stateGround
			default:
				if !p.overflow {
					if len(p.buf) < MaxBufferSize {
						p.buf = append(p.buf, b)
					} else {
						p.overflow = true
						p.buf = p.buf[:0]
					}
				}
			}

		case stateOSCESC:
			switch b {
			case '\\': // 7-bit ST terminator
				if payload, ok := p.takeOSCLocked(); ok {
					completed = append(completed, payload)
				}
				p.state = stateGround
			case ']': // Unterminated previous OSC interrupted immediately by a new OSC
				p.buf = p.buf[:0]
				p.overflow = false
				p.state = stateOSC
			case 0x1b:
				// Stay in stateOSCESC in case '\\' or ']' follows.
			default:
				// Unterminated OSC interrupted by another escape sequence (e.g. CSI): discard cleanly.
				p.buf = p.buf[:0]
				p.overflow = false
				p.state = stateGround
			}
		}
	}
	p.mu.Unlock()

	for _, payload := range completed {
		p.dispatch(payload)
	}
}

func (p *Parser) now() time.Time {
	if p.nowFunc != nil {
		return p.nowFunc()
	}
	return time.Now().UTC()
}

func (p *Parser) takeOSCLocked() (string, bool) {
	if p.overflow {
		p.overflow = false
		p.buf = p.buf[:0]
		return "", false
	}
	if len(p.buf) == 0 {
		return "", false
	}
	payload := string(p.buf)
	p.buf = p.buf[:0]
	return payload, true
}

func (p *Parser) dispatch(payload string) {
	code, body, ok := strings.Cut(payload, ";")
	if !ok {
		return
	}
	switch code {
	case "0", "2":
		if p.cb.OnTitle != nil {
			p.cb.OnTitle(body)
		}
	case "7":
		if p.cb.OnDir != nil {
			if dir := parseOSC7Dir(body); dir != "" {
				p.cb.OnDir(dir)
			}
		}
	case "9":
		p.handleOSC9(body)
	case "26":
		p.handleOSC26(body)
	case "52":
		if p.cb.OnClipboard != nil {
			if _, b64, ok := strings.Cut(body, ";"); ok {
				b64 = strings.TrimSpace(b64)
				if b64 != "" && b64 != "?" {
					if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
						p.cb.OnClipboard(string(decoded))
					}
				}
			}
		}
	case "99":
		p.handleOSC99(body)
	case "777":
		p.handleOSC777(body)
	case "7501":
		p.handleOSC7501(body)
	case "7502":
		p.handleOSC7502(body)
	case "7577":
		p.handleOSC7577(body)
	}
}

// handleOSC7502 parses Weft shell metadata reports such as "pid=12345".
func (p *Parser) handleOSC7502(body string) {
	if p.cb.OnShellPID == nil {
		return
	}
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "pid") {
			if pid, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && pid > 0 {
				p.cb.OnShellPID(pid)
			}
		}
	}
}

// parseOSC7Dir extracts a local filesystem path from an OSC 7 URI (e.g. file://host/path%20name).
func parseOSC7Dir(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	lower := strings.ToLower(body)
	if strings.HasPrefix(lower, "file://") {
		rest := body[len("file://"):]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return ""
		}
		rawPath := rest[slash:]
		if unescaped, err := url.PathUnescape(rawPath); err == nil {
			return unescaped
		}
		return rawPath
	}
	if u, err := url.Parse(body); err == nil && strings.EqualFold(u.Scheme, "file") {
		return u.Path
	}
	return ""
}

// handleOSC9 supports both iTerm2-style desktop notifications (`9;message`)
// and ConEmu/Ghostty progress reporting (`9;4;<state>[;<progress>]`).
func (p *Parser) handleOSC9(body string) {
	if status, isProgress := parseOSC9Progress(body, p.now()); isProgress {
		if p.cb.OnProgress != nil {
			p.cb.OnProgress(status)
		} else if p.cb.OnStatus != nil {
			p.cb.OnStatus(status)
		}
		return
	}
	if p.cb.OnNotification != nil && body != "" {
		p.cb.OnNotification(protocol.TerminalNotification{
			Body:      body,
			Timestamp: p.now(),
		})
	}
}

func parseOSC9Progress(body string, now time.Time) (protocol.ProgramStatus, bool) {
	if body != "4" && !strings.HasPrefix(body, "4;") {
		return protocol.ProgramStatus{}, false
	}
	parts := strings.Split(body, ";")
	if len(parts) < 2 {
		return protocol.ProgramStatus{}, false
	}
	stateNum, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || stateNum < 0 || stateNum > 4 {
		return protocol.ProgramStatus{}, false
	}

	var prog *float64
	if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		if err != nil || math.IsNaN(v) || v < 0 || v > 100 {
			return protocol.ProgramStatus{}, false
		}
		norm := v / 100.0
		prog = &norm
	}

	status := protocol.ProgramStatus{
		UpdatedAt: now,
	}
	switch stateNum {
	case 0:
		status.State = protocol.ProgramStateIdle
	case 1:
		status.State = protocol.ProgramStateWorking
		status.Progress = prog
	case 2:
		status.State = protocol.ProgramStateError
		status.Progress = prog
	case 3:
		status.State = protocol.ProgramStateWorking
	case 4:
		status.State = protocol.ProgramStateBlocked
		status.Progress = prog
	}
	return status, true
}

// handleOSC777 parses rxvt-unicode / Ghostty notifications: `777;notify;title;body`.
func (p *Parser) handleOSC777(body string) {
	if p.cb.OnNotification == nil {
		return
	}
	parts := strings.SplitN(body, ";", 3)
	if len(parts) < 2 || !strings.EqualFold(strings.TrimSpace(parts[0]), "notify") {
		return
	}
	notif := protocol.TerminalNotification{
		Title:     parts[1],
		Timestamp: p.now(),
	}
	if len(parts) >= 3 {
		notif.Body = parts[2]
	}
	p.cb.OnNotification(notif)
}

func normalizeProgramState(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "idle", "clear", "none":
		return protocol.ProgramStateIdle, true
	case "working", "running", "busy", "in_progress":
		return protocol.ProgramStateWorking, true
	case "blocked", "waiting", "paused", "attention":
		return protocol.ProgramStateBlocked, true
	case "error", "failed", "fail":
		return protocol.ProgramStateError, true
	case "done", "completed", "complete", "success":
		return protocol.ProgramStateDone, true
	default:
		return "", false
	}
}

func parseProgressValue(raw string) (*float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}
	isPct := strings.HasSuffix(s, "%")
	if isPct {
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, false
	}
	if isPct || (v > 1.0 && v <= 100.0) {
		v = v / 100.0
	}
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	return &v, true
}

// handleOSC7501 parses JSON, key-value and shorthand state-first program status reports.
func (p *Parser) handleOSC7501(body string) {
	if p.cb.OnStatus == nil {
		return
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return
	}

	now := p.now()

	// 1. JSON payload: 7501;{"state":"working","message":"...","progress":0.4}
	if strings.HasPrefix(trimmed, "{") {
		var status protocol.ProgramStatus
		if err := json.Unmarshal([]byte(trimmed), &status); err != nil {
			return
		}
		state, ok := normalizeProgramState(status.State)
		if !ok {
			return
		}
		status.State = state
		if status.Progress != nil {
			v := *status.Progress
			if math.IsNaN(v) || math.IsInf(v, 0) {
				status.Progress = nil
			} else {
				if v > 1.0 && v <= 100.0 {
					v = v / 100.0
				}
				if v < 0 {
					v = 0
				}
				if v > 1 {
					v = 1
				}
				status.Progress = &v
			}
		}
		if status.UpdatedAt.IsZero() {
			status.UpdatedAt = now
		}
		p.cb.OnStatus(status)
		return
	}

	// 2. Shorthand state-first format: 7501;working | 7501;blocked;Waiting for approval | 7501;clear
	firstTok, rest, hasSemi := strings.Cut(trimmed, ";")
	if !strings.Contains(firstTok, "=") {
		if state, ok := normalizeProgramState(firstTok); ok {
			status := protocol.ProgramStatus{
				State:     state,
				UpdatedAt: now,
			}
			if hasSemi && rest != "" {
				// If remainder is key=value fields, parse them; otherwise treat as message text.
				if !applyStatusKV(&status, rest, ';') {
					status.Message = rest
				}
			}
			p.cb.OnStatus(status)
			return
		}
	}

	// Codex separates status fields with colons. Legacy messages can contain literal colons.
	sep := detectStatusKVSep(trimmed, hasSemi)
	status := protocol.ProgramStatus{UpdatedAt: now}
	if !applyStatusKV(&status, trimmed, sep) {
		return
	}
	if status.State == "" {
		return
	}
	p.cb.OnStatus(status)
}

func detectStatusKVSep(trimmed string, hasSemi bool) byte {
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "state=") || strings.HasPrefix(lower, "status=") {
		if idx := strings.IndexAny(trimmed, ";,:"); idx >= 0 {
			return trimmed[idx]
		}
		return ';'
	}
	if hasSemi {
		return ';'
	}
	if strings.ContainsRune(trimmed, ',') {
		return ','
	}
	if strings.ContainsRune(trimmed, ':') {
		return ':'
	}
	return ';'
}

func applyStatusKV(status *protocol.ProgramStatus, s string, sep byte) bool {
	parts := strings.Split(s, string(sep))
	matched := 0
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return false
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "state", "status":
			if st, valid := normalizeProgramState(v); valid {
				status.State = st
				matched++
			}
		case "app":
			status.App = strings.TrimSpace(v)
			matched++
		case "kind":
			if status.Message == "" {
				status.Message = strings.TrimSpace(v)
			}
			matched++
		case "id":
			status.ID = strings.TrimSpace(v)
			matched++
		case "label":
			status.Label = strings.TrimSpace(v)
			matched++
		case "message", "msg":
			status.Message = strings.TrimSpace(v)
			matched++
		case "progress", "pct":
			if pv, valid := parseProgressValue(v); valid {
				status.Progress = pv
				matched++
			}
		}
	}
	return matched > 0
}

// handleOSC7577 parses Weft Resume Records in JSON or key-value format.
func (p *Parser) handleOSC7577(body string) {
	if p.cb.OnResume == nil {
		return
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return
	}

	now := p.now()

	// 1. JSON payload.
	if strings.HasPrefix(trimmed, "{") {
		var raw struct {
			Command   json.RawMessage   `json:"command"`
			Cmd       json.RawMessage   `json:"cmd"`
			Dir       string            `json:"dir"`
			Cwd       string            `json:"cwd"`
			Env       map[string]string `json:"env"`
			Chosen    bool              `json:"chosen"`
			Trusted   bool              `json:"trusted"`
			UpdatedAt time.Time         `json:"updated_at"`
		}
		if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
			return
		}
		rec := protocol.ResumeRecord{
			Dir:       raw.Dir,
			Env:       raw.Env,
			Chosen:    raw.Chosen,
			Trusted:   raw.Trusted,
			UpdatedAt: raw.UpdatedAt,
		}
		if rec.Dir == "" {
			rec.Dir = raw.Cwd
		}
		cmdRaw := raw.Command
		if len(cmdRaw) == 0 {
			cmdRaw = raw.Cmd
		}
		if len(cmdRaw) > 0 {
			var list []string
			if err := json.Unmarshal(cmdRaw, &list); err == nil {
				rec.Command = list
			} else {
				var single string
				if err := json.Unmarshal(cmdRaw, &single); err == nil {
					rec.Command = splitShellWords(single)
				}
			}
		}
		if rec.UpdatedAt.IsZero() {
			rec.UpdatedAt = now
		}
		p.cb.OnResume(rec)
		return
	}

	// 2. Key-value format (semicolon-delimited, or comma-delimited if no semicolons).
	sep := ";"
	if !strings.Contains(trimmed, ";") && strings.Contains(trimmed, ",") {
		sep = ","
	}
	rec := protocol.ResumeRecord{UpdatedAt: now}
	matched := false
	for _, part := range strings.Split(trimmed, sep) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		keyLower := strings.ToLower(key)
		val := strings.TrimSpace(v)
		switch {
		case keyLower == "command" || keyLower == "cmd":
			if strings.HasPrefix(val, "[") {
				var list []string
				if err := json.Unmarshal([]byte(val), &list); err == nil {
					rec.Command = list
					matched = true
					continue
				}
			}
			rec.Command = splitShellWords(val)
			matched = true
		case keyLower == "arg" || keyLower == "argv":
			rec.Command = append(rec.Command, val)
			matched = true
		case keyLower == "dir" || keyLower == "cwd" || keyLower == "pwd":
			if d := parseOSC7Dir(val); d != "" {
				rec.Dir = d
			} else {
				rec.Dir = val
			}
			matched = true
		case keyLower == "env":
			if strings.HasPrefix(val, "{") {
				var m map[string]string
				if err := json.Unmarshal([]byte(val), &m); err == nil {
					if rec.Env == nil {
						rec.Env = make(map[string]string, len(m))
					}
					for ek, ev := range m {
						rec.Env[ek] = ev
					}
					matched = true
					continue
				}
			}
			if ek, ev, hasEq := strings.Cut(val, "="); hasEq && ek != "" {
				if rec.Env == nil {
					rec.Env = make(map[string]string)
				}
				rec.Env[ek] = ev
				matched = true
			}
		case strings.HasPrefix(keyLower, "env."):
			ek := key[len("env."):]
			if ek != "" {
				if rec.Env == nil {
					rec.Env = make(map[string]string)
				}
				rec.Env[ek] = val
				matched = true
			}
		case keyLower == "chosen":
			if b, ok := parseBoolToken(val); ok {
				rec.Chosen = b
				matched = true
			}
		case keyLower == "trusted":
			if b, ok := parseBoolToken(val); ok {
				rec.Trusted = b
				matched = true
			}
		}
	}
	if matched {
		p.cb.OnResume(rec)
	}
}

// handleOSC99 parses Kitty Desktop Notification protocol sequences:
// ESC ] 99 ; <colon-separated metadata> ; <payload> (BEL | ST)
// Metadata supports: i=<id>, d=<0|1> (done, default 1), p=<title|body> (default title), e=<0|1> (base64).
func (p *Parser) handleOSC99(body string) {
	if p.cb.OnNotification == nil {
		return
	}
	meta, payload, hasSemi := strings.Cut(body, ";")
	if !hasSemi {
		payload = meta
		meta = ""
	}
	id := "_default"
	done := true
	part := "title"
	b64 := false

	for _, kv := range strings.Split(meta, ":") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "i":
			if v != "" {
				id = v
			}
		case "d":
			done = v != "0"
		case "p":
			if v != "" {
				part = v
			}
		case "e":
			b64 = v == "1"
		}
	}
	if b64 && payload != "" {
		if dec, err := base64.StdEncoding.DecodeString(payload); err == nil {
			payload = string(dec)
		}
	}

	p.mu.Lock()
	if p.osc99 == nil {
		p.osc99 = make(map[string]*osc99Pending)
	}
	entry := p.osc99[id]
	if entry == nil {
		entry = &osc99Pending{}
		p.osc99[id] = entry
	}
	switch part {
	case "body":
		entry.body += payload
	case "title", "":
		entry.title += payload
	}
	var emit *protocol.TerminalNotification
	if done {
		delete(p.osc99, id)
		if entry.title != "" || entry.body != "" {
			emit = &protocol.TerminalNotification{
				Title:     entry.title,
				Body:      entry.body,
				Timestamp: p.now(),
			}
		}
	}
	p.mu.Unlock()

	if emit != nil {
		p.cb.OnNotification(*emit)
	}
}

// handleOSC26 parses Otty's proposed Terminal Agent Protocol (OSC 26):
// ESC ] 26 ; key=value;key=value... (BEL | ST)
// Supports agent/name, state (processing|working|awaiting|blocked|idle|done|error), session/session_id, message/title, progress.
func (p *Parser) handleOSC26(body string) {
	if p.cb.OnAgentProtocol == nil {
		return
	}
	var ev AgentProtocolEvent
	matched := false
	for _, field := range strings.Split(body, ";") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			if ev.State == "" {
				ev.State = strings.ToLower(field)
				matched = true
			}
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "agent", "name", "provider", "kind":
			ev.Agent = v
			matched = true
		case "state", "status":
			ev.State = strings.ToLower(v)
			matched = true
		case "session", "session_id", "session-id":
			ev.SessionID = v
			matched = true
		case "message", "msg", "title", "detail":
			ev.Message = v
			matched = true
		case "progress":
			if n, err := strconv.Atoi(v); err == nil {
				if n < 0 {
					n = 0
				}
				if n > 100 {
					n = 100
				}
				ev.Progress = n
				matched = true
			}
		}
	}
	if matched {
		p.cb.OnAgentProtocol(ev)
	}
}

func parseBoolToken(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func splitShellWords(s string) []string {
	var words []string
	var cur strings.Builder
	var quote byte
	escaped := false

	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if quote != 0 {
			if c == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'', '"':
			quote = c
		case ' ', '\t', '\r', '\n':
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return words
}
