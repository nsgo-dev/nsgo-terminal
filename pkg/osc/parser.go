package osc

import (
	"bytes"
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
	var stackSpans [32][]byte
	spans := stackSpans[:0]

	p.mu.Lock()
	state := p.state
	cb := p.cb
	i := 0
	n := len(data)
	for i < n {
		switch state {
		case stateGround:
			for i < n {
				idx := bytes.IndexByte(data[i:], 0x1b)
				if idx < 0 {
					i = n
					break
				}
				i += idx + 1
				if i >= n {
					state = stateESC
					break
				}
				next := data[i]
				if next == ']' {
					p.buf = p.buf[:0]
					p.overflow = false
					state = stateOSC
					i++
					break
				}
				if next == 0x1b {
					// Keep scanning consecutive ESCs without bouncing out of ground.
					continue
				}
				// Non-OSC escape sequence (e.g. CSI \x1b[...): stay in ground.
				i++
			}

		case stateESC:
			b := data[i]
			i++
			switch b {
			case ']':
				p.buf = p.buf[:0]
				p.overflow = false
				state = stateOSC
			case 0x1b:
				// Consecutive ESCs: stay in stateESC in case ']' follows.
			default:
				state = stateGround
			}

		case stateOSC:
			start := i
			for i < n {
				b := data[i]
				if b <= 0x1b && (b == 0x07 || b == 0x1b || b == 0x18 || b == 0x1a) {
					break
				}
				i++
			}
			seg := data[start:i]

			// Zero-copy fast path when the full OSC payload fits within the current chunk.
			if len(p.buf) == 0 && !p.overflow && i < n {
				term := data[i]
				if term == 0x07 {
					if len(seg) > 0 && len(seg) <= MaxBufferSize && wantOSCPayload(seg, &cb) {
						spans = append(spans, seg)
					}
					state = stateGround
					i++
					continue
				}
				if term == 0x1b && i+1 < n && data[i+1] == '\\' {
					if len(seg) > 0 && len(seg) <= MaxBufferSize && wantOSCPayload(seg, &cb) {
						spans = append(spans, seg)
					}
					state = stateGround
					i += 2
					continue
				}
				if term == 0x18 || term == 0x1a {
					state = stateGround
					i++
					continue
				}
			}

			if !p.overflow && len(seg) > 0 {
				if len(p.buf)+len(seg) <= MaxBufferSize {
					p.buf = append(p.buf, seg...)
				} else {
					p.overflow = true
					p.buf = p.buf[:0]
				}
			}

			if i >= n {
				break
			}
			b := data[i]
			i++
			switch b {
			case 0x07: // BEL terminator
				if payload, ok := p.takeOSCBytesLocked(&cb); ok {
					spans = append(spans, payload)
				}
				state = stateGround
			case 0x1b: // Potential ST (\x1b\\) or interrupting escape sequence
				state = stateOSCESC
			case 0x18, 0x1a: // CAN / SUB aborts control string per ECMA-48
				p.buf = p.buf[:0]
				p.overflow = false
				state = stateGround
			}

		case stateOSCESC:
			b := data[i]
			i++
			switch b {
			case '\\': // 7-bit ST terminator
				if payload, ok := p.takeOSCBytesLocked(&cb); ok {
					spans = append(spans, payload)
				}
				state = stateGround
			case ']': // Unterminated previous OSC interrupted immediately by a new OSC
				p.buf = p.buf[:0]
				p.overflow = false
				state = stateOSC
			case 0x1b:
				// Stay in stateOSCESC in case '\\' or ']' follows.
			default:
				// Unterminated OSC interrupted by another escape sequence (e.g. CSI): discard cleanly.
				p.buf = p.buf[:0]
				p.overflow = false
				state = stateGround
			}
		}
	}
	p.state = state
	p.mu.Unlock()

	for _, payload := range spans {
		p.dispatchBytes(payload)
	}
}

func wantOSCPayload(raw []byte, cb *Callbacks) bool {
	semi := bytes.IndexByte(raw, ';')
	if semi <= 0 {
		return false
	}
	switch string(raw[:semi]) {
	case "0", "2":
		return cb.OnTitle != nil
	case "7":
		return cb.OnDir != nil
	case "9":
		return cb.OnProgress != nil || cb.OnStatus != nil || cb.OnNotification != nil
	case "26":
		return cb.OnAgentProtocol != nil
	case "52":
		return cb.OnClipboard != nil
	case "99", "777":
		return cb.OnNotification != nil
	case "7501":
		return cb.OnStatus != nil
	case "7502":
		return cb.OnShellPID != nil
	case "7577":
		return cb.OnResume != nil
	default:
		return false
	}
}

func (p *Parser) now() time.Time {
	if p.nowFunc != nil {
		return p.nowFunc()
	}
	return time.Now().UTC()
}

func (p *Parser) takeOSCBytesLocked(cb *Callbacks) ([]byte, bool) {
	if p.overflow {
		p.overflow = false
		p.buf = p.buf[:0]
		return nil, false
	}
	if len(p.buf) == 0 || !wantOSCPayload(p.buf, cb) {
		p.buf = p.buf[:0]
		return nil, false
	}
	payload := append([]byte(nil), p.buf...)
	p.buf = p.buf[:0]
	return payload, true
}

func (p *Parser) dispatchBytes(payload []byte) {
	semi := bytes.IndexByte(payload, ';')
	if semi < 0 {
		return
	}
	code := payload[:semi]
	body := payload[semi+1:]
	switch string(code) {
	case "0", "2":
		if p.cb.OnTitle != nil {
			p.cb.OnTitle(string(body))
		}
	case "7":
		if p.cb.OnDir != nil {
			if dir := parseOSC7DirBytes(body); dir != "" {
				p.cb.OnDir(dir)
			}
		}
	case "9":
		p.handleOSC9Bytes(body)
	case "26":
		p.handleOSC26Bytes(body)
	case "52":
		if p.cb.OnClipboard != nil {
			if semi2 := bytes.IndexByte(body, ';'); semi2 >= 0 {
				b64 := bytes.TrimSpace(body[semi2+1:])
				if len(b64) > 0 && !(len(b64) == 1 && b64[0] == '?') {
					dst := make([]byte, base64.StdEncoding.DecodedLen(len(b64)))
					if n, err := base64.StdEncoding.Decode(dst, b64); err == nil {
						p.cb.OnClipboard(string(dst[:n]))
					}
				}
			}
		}
	case "99":
		p.handleOSC99(string(body))
	case "777":
		p.handleOSC777(string(body))
	case "7501":
		p.handleOSC7501Bytes(body)
	case "7502":
		p.handleOSC7502Bytes(body)
	case "7577":
		p.handleOSC7577(string(body))
	}
}

// handleOSC7502Bytes parses Weft shell metadata reports such as "pid=12345" without allocating.
func (p *Parser) handleOSC7502Bytes(body []byte) {
	if p.cb.OnShellPID == nil {
		return
	}
	for rest := body; ; {
		part, after, hasSemi := bytes.Cut(rest, []byte{';'})
		part = bytes.TrimSpace(part)
		if k, v, ok := bytes.Cut(part, []byte{'='}); ok {
			k = bytes.TrimSpace(k)
			if len(k) == 3 &&
				(k[0] == 'p' || k[0] == 'P') &&
				(k[1] == 'i' || k[1] == 'I') &&
				(k[2] == 'd' || k[2] == 'D') {
				if pid, ok := parsePositiveIntBytes(bytes.TrimSpace(v)); ok {
					p.cb.OnShellPID(pid)
				}
			}
		}
		if !hasSemi {
			break
		}
		rest = after
	}
}

func parsePositiveIntBytes(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 18 {
		return 0, false
	}
	v := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, v > 0
}

func parseNonNegIntBytes(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 18 {
		return 0, false
	}
	v := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}

func fromHexByte(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func pathUnescapeBytes(b []byte) (string, bool) {
	var stack [256]byte
	var out []byte
	if len(b) <= len(stack) {
		out = stack[:0]
	} else {
		out = make([]byte, 0, len(b))
	}
	for i := 0; i < len(b); {
		if b[i] == '%' {
			if i+2 >= len(b) {
				return "", false
			}
			hi, ok1 := fromHexByte(b[i+1])
			lo, ok2 := fromHexByte(b[i+2])
			if !ok1 || !ok2 {
				return "", false
			}
			out = append(out, hi<<4|lo)
			i += 3
		} else {
			out = append(out, b[i])
			i++
		}
	}
	return string(out), true
}

func hasFileSchemePrefixBytes(b []byte) bool {
	return len(b) >= 7 &&
		(b[0] == 'f' || b[0] == 'F') &&
		(b[1] == 'i' || b[1] == 'I') &&
		(b[2] == 'l' || b[2] == 'L') &&
		(b[3] == 'e' || b[3] == 'E') &&
		b[4] == ':' && b[5] == '/' && b[6] == '/'
}

// parseOSC7DirBytes extracts a local filesystem path from an OSC 7 URI (e.g. file://host/path%20name).
func parseOSC7DirBytes(body []byte) string {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return ""
	}
	if hasFileSchemePrefixBytes(body) {
		rest := body[7:]
		slash := bytes.IndexByte(rest, '/')
		if slash < 0 {
			return ""
		}
		rawPath := rest[slash:]
		if bytes.IndexByte(rawPath, '%') < 0 {
			return string(rawPath)
		}
		if unescaped, ok := pathUnescapeBytes(rawPath); ok {
			return unescaped
		}
		return string(rawPath)
	}
	if u, err := url.Parse(string(body)); err == nil && strings.EqualFold(u.Scheme, "file") {
		return u.Path
	}
	return ""
}

// parseOSC7Dir extracts a local filesystem path from an OSC 7 URI (e.g. file://host/path%20name).
func parseOSC7Dir(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	if len(body) >= len("file://") && strings.EqualFold(body[:len("file://")], "file://") {
		rest := body[len("file://"):]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return ""
		}
		rawPath := rest[slash:]
		if strings.IndexByte(rawPath, '%') < 0 {
			return rawPath
		}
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

// handleOSC9Bytes supports both iTerm2-style desktop notifications (`9;message`)
// and ConEmu/Ghostty progress reporting (`9;4;<state>[;<progress>]`).
func (p *Parser) handleOSC9Bytes(body []byte) {
	if status, isProgress := parseOSC9ProgressBytes(body, p.now()); isProgress {
		if p.cb.OnProgress != nil {
			p.cb.OnProgress(status)
		} else if p.cb.OnStatus != nil {
			p.cb.OnStatus(status)
		}
		return
	}
	if p.cb.OnNotification != nil && len(body) > 0 {
		p.cb.OnNotification(protocol.TerminalNotification{
			Body:      string(body),
			Timestamp: p.now(),
		})
	}
}

func parseOSC9ProgressBytes(body []byte, now time.Time) (protocol.ProgramStatus, bool) {
	if len(body) < 3 || body[0] != '4' || body[1] != ';' {
		return protocol.ProgramStatus{}, false
	}
	stateBytes, progRest, hasProg := bytes.Cut(body[2:], []byte{';'})
	stateNum, ok := parseNonNegIntBytes(bytes.TrimSpace(stateBytes))
	if !ok || stateNum < 0 || stateNum > 4 {
		return protocol.ProgramStatus{}, false
	}

	var prog *float64
	if hasProg {
		if semi := bytes.IndexByte(progRest, ';'); semi >= 0 {
			progRest = progRest[:semi]
		}
		progRest = bytes.TrimSpace(progRest)
		if len(progRest) > 0 {
			if n, ok := parseNonNegIntBytes(progRest); ok {
				if n > 100 {
					return protocol.ProgramStatus{}, false
				}
				norm := float64(n) / 100.0
				prog = &norm
			} else {
				v, err := strconv.ParseFloat(string(progRest), 64)
				if err != nil || math.IsNaN(v) || v < 0 || v > 100 {
					return protocol.ProgramStatus{}, false
				}
				norm := v / 100.0
				prog = &norm
			}
		}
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
	verb, rest, ok := strings.Cut(body, ";")
	if !ok || !strings.EqualFold(strings.TrimSpace(verb), "notify") {
		return
	}
	title, msgBody, _ := strings.Cut(rest, ";")
	p.cb.OnNotification(protocol.TerminalNotification{
		Title:     title,
		Body:      msgBody,
		Timestamp: p.now(),
	})
}

func normalizeProgramState(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	switch s {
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
	}
	if !hasUpperASCII(s) {
		return "", false
	}
	switch strings.ToLower(s) {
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

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func normalizeProgramStateBytes(raw []byte) (string, bool) {
	s := bytes.TrimSpace(raw)
	switch string(s) {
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
	}
	if len(s) == 0 || len(s) > 16 {
		return "", false
	}
	var buf [16]byte
	hasUpper := false
	for i, c := range s {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
			hasUpper = true
		}
		buf[i] = c
	}
	if !hasUpper {
		return "", false
	}
	switch string(buf[:len(s)]) {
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

func parseProgressValueBytes(raw []byte) (*float64, bool) {
	s := bytes.TrimSpace(raw)
	if len(s) == 0 {
		return nil, false
	}
	isPct := s[len(s)-1] == '%'
	if isPct {
		s = bytes.TrimSpace(s[:len(s)-1])
	}
	if len(s) == 0 {
		return nil, false
	}
	if n, ok := parseNonNegIntBytes(s); ok {
		v := float64(n)
		if isPct || (v > 1.0 && v <= 100.0) {
			v = v / 100.0
		}
		if v > 1 {
			v = 1
		}
		return &v, true
	}
	v, err := strconv.ParseFloat(string(s), 64)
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

func hasPrefixFoldBytes(b []byte, lowerPrefix string) bool {
	if len(b) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func detectStatusKVSepBytes(trimmed []byte, hasSemi bool) byte {
	if hasPrefixFoldBytes(trimmed, "state=") || hasPrefixFoldBytes(trimmed, "status=") {
		for _, c := range trimmed {
			if c == ';' || c == ',' || c == ':' {
				return c
			}
		}
		return ';'
	}
	if hasSemi {
		return ';'
	}
	if bytes.IndexByte(trimmed, ',') >= 0 {
		return ','
	}
	if bytes.IndexByte(trimmed, ':') >= 0 {
		return ':'
	}
	return ';'
}

type statusKVSpans struct {
	state    string
	app      []byte
	id       []byte
	label    []byte
	message  []byte
	progress *float64
}

func parseStatusKVBytes(s []byte, sep byte) (statusKVSpans, bool) {
	var out statusKVSpans
	matched := 0
	for rest := s; ; {
		var part []byte
		idx := bytes.IndexByte(rest, sep)
		if idx >= 0 {
			part = rest[:idx]
			rest = rest[idx+1:]
		} else {
			part = rest
		}
		part = bytes.TrimSpace(part)
		if len(part) > 0 {
			k, v, ok := bytes.Cut(part, []byte{'='})
			if !ok {
				return statusKVSpans{}, false
			}
			k = bytes.TrimSpace(k)
			var kBuf [16]byte
			var kKey string
			if len(k) <= len(kBuf) {
				for i, c := range k {
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					kBuf[i] = c
				}
				kKey = string(kBuf[:len(k)])
			} else {
				kKey = strings.ToLower(string(k))
			}
			switch kKey {
			case "state", "status":
				if st, valid := normalizeProgramStateBytes(v); valid {
					out.state = st
					matched++
				}
			case "app":
				out.app = bytes.TrimSpace(v)
				matched++
			case "kind":
				if len(out.message) == 0 {
					out.message = bytes.TrimSpace(v)
				}
				matched++
			case "id":
				out.id = bytes.TrimSpace(v)
				matched++
			case "label":
				out.label = bytes.TrimSpace(v)
				matched++
			case "message", "msg":
				out.message = bytes.TrimSpace(v)
				matched++
			case "progress", "pct":
				if pv, valid := parseProgressValueBytes(v); valid {
					out.progress = pv
					matched++
				}
			}
		}
		if idx < 0 {
			break
		}
	}
	return out, matched > 0
}

func (sp statusKVSpans) materialize(status *protocol.ProgramStatus) {
	if sp.state != "" {
		status.State = sp.state
	}
	if sp.progress != nil {
		status.Progress = sp.progress
	}
	total := len(sp.app) + len(sp.id) + len(sp.label) + len(sp.message)
	if total == 0 {
		return
	}
	var stack [256]byte
	var buf []byte
	if total <= len(stack) {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, total)
	}
	buf = append(buf, sp.app...)
	buf = append(buf, sp.id...)
	buf = append(buf, sp.label...)
	buf = append(buf, sp.message...)
	packed := string(buf)
	off := 0
	if len(sp.app) > 0 {
		status.App = packed[off : off+len(sp.app)]
		off += len(sp.app)
	}
	if len(sp.id) > 0 {
		status.ID = packed[off : off+len(sp.id)]
		off += len(sp.id)
	}
	if len(sp.label) > 0 {
		status.Label = packed[off : off+len(sp.label)]
		off += len(sp.label)
	}
	if len(sp.message) > 0 {
		status.Message = packed[off : off+len(sp.message)]
	}
}

// handleOSC7501Bytes parses JSON, key-value and shorthand state-first program status reports.
func (p *Parser) handleOSC7501Bytes(body []byte) {
	if p.cb.OnStatus == nil {
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return
	}

	now := p.now()

	// 1. JSON payload: 7501;{"state":"working","message":"...","progress":0.4}
	if trimmed[0] == '{' {
		var status protocol.ProgramStatus
		if err := json.Unmarshal(trimmed, &status); err != nil {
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
	firstTok, rest, hasSemi := bytes.Cut(trimmed, []byte{';'})
	if bytes.IndexByte(firstTok, '=') < 0 {
		if state, ok := normalizeProgramStateBytes(firstTok); ok {
			status := protocol.ProgramStatus{
				State:     state,
				UpdatedAt: now,
			}
			if hasSemi && len(rest) > 0 {
				if sp, ok := parseStatusKVBytes(rest, ';'); ok {
					sp.materialize(&status)
				} else {
					status.Message = string(rest)
				}
			}
			p.cb.OnStatus(status)
			return
		}
	}

	// Codex separates status fields with colons. Legacy messages can contain literal colons.
	sep := detectStatusKVSepBytes(trimmed, hasSemi)
	sp, ok := parseStatusKVBytes(trimmed, sep)
	if !ok || sp.state == "" {
		return
	}
	status := protocol.ProgramStatus{UpdatedAt: now}
	sp.materialize(&status)
	p.cb.OnStatus(status)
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

	for rest := meta; ; {
		kv, after, hasColon := strings.Cut(rest, ":")
		if k, v, ok := strings.Cut(kv, "="); ok {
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
		if !hasColon {
			break
		}
		rest = after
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

// handleOSC26Bytes parses Otty's proposed Terminal Agent Protocol (OSC 26):
// ESC ] 26 ; key=value;key=value... (BEL | ST)
// Supports agent/name, state (processing|working|awaiting|blocked|idle|done|error), session/session_id, message/title, progress.
func (p *Parser) handleOSC26Bytes(body []byte) {
	if p.cb.OnAgentProtocol == nil {
		return
	}
	var (
		agentRaw   []byte
		stateRaw   []byte
		sessionRaw []byte
		msgRaw     []byte
		progress   int
		matched    bool
	)
	for rest := body; ; {
		field, after, hasSemi := bytes.Cut(rest, []byte{';'})
		field = bytes.TrimSpace(field)
		if len(field) > 0 {
			k, v, ok := bytes.Cut(field, []byte{'='})
			if !ok {
				if len(stateRaw) == 0 {
					stateRaw = field
					matched = true
				}
			} else {
				k = bytes.TrimSpace(k)
				var kBuf [16]byte
				var kKey string
				if len(k) <= len(kBuf) {
					for i, c := range k {
						if c >= 'A' && c <= 'Z' {
							c += 'a' - 'A'
						}
						kBuf[i] = c
					}
					kKey = string(kBuf[:len(k)])
				} else {
					kKey = strings.ToLower(string(k))
				}
				v = bytes.TrimSpace(v)
				switch kKey {
				case "agent", "name", "provider", "kind":
					agentRaw = v
					matched = true
				case "state", "status":
					stateRaw = v
					matched = true
				case "session", "session_id", "session-id":
					sessionRaw = v
					matched = true
				case "message", "msg", "title", "detail":
					msgRaw = v
					matched = true
				case "progress":
					if n, err := strconv.Atoi(string(v)); err == nil {
						if n < 0 {
							n = 0
						}
						if n > 100 {
							n = 100
						}
						progress = n
						matched = true
					}
				}
			}
		}
		if !hasSemi {
			break
		}
		rest = after
	}
	if !matched {
		return
	}
	ev := AgentProtocolEvent{Progress: progress}
	total := len(agentRaw) + len(stateRaw) + len(sessionRaw) + len(msgRaw)
	if total > 0 {
		var stack [256]byte
		var buf []byte
		if total <= len(stack) {
			buf = stack[:0]
		} else {
			buf = make([]byte, 0, total)
		}
		buf = append(buf, agentRaw...)
		stateOff := len(buf)
		for _, c := range stateRaw {
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf = append(buf, c)
		}
		buf = append(buf, sessionRaw...)
		buf = append(buf, msgRaw...)
		packed := string(buf)
		off := 0
		if len(agentRaw) > 0 {
			ev.Agent = packed[off : off+len(agentRaw)]
			off += len(agentRaw)
		}
		if len(stateRaw) > 0 {
			ev.State = packed[stateOff : stateOff+len(stateRaw)]
			off = stateOff + len(stateRaw)
		}
		if len(sessionRaw) > 0 {
			ev.SessionID = packed[off : off+len(sessionRaw)]
			off += len(sessionRaw)
		}
		if len(msgRaw) > 0 {
			ev.Message = packed[off : off+len(msgRaw)]
		}
	}
	p.cb.OnAgentProtocol(ev)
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
