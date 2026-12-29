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

	ansiparser "github.com/charmbracelet/x/ansi/parser"
	"github.com/google/shlex"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

// MaxBufferSize bounds the accumulated payload of a single OSC sequence (64 KiB)
// so malformed or unterminated sequences cannot cause unbounded memory growth.
const MaxBufferSize = 64 * 1024

const (
	csiFastOther uint8 = 0
	csiFastStay  uint8 = 1
	csiFastEnd   uint8 = 2
)

var (
	// Derived strictly from charmbracelet/x/ansi/parser.Table in init().
	oscPutTable  [256]bool
	csiFastTable [256]uint8

	// Pre-allocated immutable normalized progress values for integer 0..100%.
	pctProgress [101]float64

	oscSpanPool = sync.Pool{
		New: func() any {
			s := make([]oscSpan, 0, 128)
			return &s
		},
	}
)

type oscSpan struct {
	raw  []byte
	semi int
}

func init() {
	for b := 0; b < 256; b++ {
		bb := byte(b)
		nextOsc, actOsc := ansiparser.Table.Transition(ansiparser.OscStringState, bb)
		if (nextOsc == ansiparser.OscStringState && actOsc == ansiparser.PutAction) || bb == 0x9c {
			oscPutTable[b] = true
		}

		nextEntry, actEntry := ansiparser.Table.Transition(ansiparser.CsiEntryState, bb)
		nextParam, actParam := ansiparser.Table.Transition(ansiparser.CsiParamState, bb)
		if nextEntry == ansiparser.CsiParamState && nextParam == ansiparser.CsiParamState {
			csiFastTable[b] = csiFastStay
		} else if nextEntry == ansiparser.GroundState && actEntry == ansiparser.DispatchAction &&
			nextParam == ansiparser.GroundState && actParam == ansiparser.DispatchAction {
			csiFastTable[b] = csiFastEnd
		}
	}
	for i := range pctProgress {
		pctProgress[i] = float64(i) / 100.0
	}
}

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

type osc99Pending struct {
	title string
	body  string
}

// Parser is a chunk-safe, concurrency-safe streaming parser for terminal OSC escape sequences.
// Feed raw PTY output chunks of any size (including 1-byte chunks) via Feed.
type Parser struct {
	mu        sync.Mutex
	cb        Callbacks
	state     ansiparser.State
	utf8Rem   uint8
	pendingST bool
	buf       []byte
	overflow  bool
	osc99     map[string]*osc99Pending
	nowFunc   func() time.Time
}

// NewParser constructs a streaming OSC parser with the given callbacks.
func NewParser(cb Callbacks) *Parser {
	return &Parser{
		cb:      cb,
		state:   ansiparser.GroundState,
		nowFunc: func() time.Time { return time.Now().UTC() },
	}
}

// Reset clears any in-progress OSC sequence state.
func (p *Parser) Reset() {
	p.mu.Lock()
	p.state = ansiparser.GroundState
	p.utf8Rem = 0
	p.pendingST = false
	p.buf = p.buf[:0]
	p.overflow = false
	p.mu.Unlock()
}

func utf8TrailingBytes(lead byte) uint8 {
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		return 1
	case lead >= 0xE0 && lead <= 0xEF:
		return 2
	case lead >= 0xF0 && lead <= 0xF4:
		return 3
	default:
		return 0
	}
}

// Feed consumes raw bytes from a PTY output stream and invokes matching callbacks
// whenever complete OSC sequences terminate with BEL (\x07) or 7-bit ST (\x1b\\).
func (p *Parser) Feed(data []byte) {
	if len(data) == 0 {
		return
	}
	// Keep stackSpans strictly unaliased from pooledSpans so escape analysis keeps it on the stack.
	var stackSpans [32]oscSpan
	nStack := 0
	var pooledSpans *[]oscSpan
	var overflow []oscSpan

	p.mu.Lock()
	state := p.state
	utf8Rem := p.utf8Rem
	pendingST := p.pendingST
	cb := p.cb
	i := 0
	n := len(data)
	for i < n {
		switch state {
		case ansiparser.GroundState:
			for i < n {
				idx := bytes.IndexByte(data[i:], 0x1b)
				if idx < 0 {
					i = n
					break
				}
				i += idx
				if i+1 < n {
					next := data[i+1]
					if next == '[' {
						// Fast-skip standard CSI sequences (\x1b[ params final) using transitions
						// derived directly from charmbracelet/x/ansi/parser.Table.
						j := i + 2
						for j < n && csiFastTable[data[j]] == csiFastStay {
							j++
						}
						if j < n && csiFastTable[data[j]] == csiFastEnd {
							i = j + 1
							continue
						}
					} else if next == ']' {
						p.buf = p.buf[:0]
						p.overflow = false
						i += 2
						state = ansiparser.OscStringState
						break
					}
				}
				b := data[i]
				i++
				state, _ = ansiparser.Table.Transition(ansiparser.GroundState, b)
				if state != ansiparser.GroundState {
					break
				}
			}

		case ansiparser.Utf8State:
			take := min(int(utf8Rem), n-i)
			i += take
			utf8Rem -= uint8(take)
			if utf8Rem == 0 {
				state = ansiparser.GroundState
			}

		case ansiparser.EscapeState:
			b := data[i]
			i++
			if pendingST {
				pendingST = false
				if b == '\\' {
					if sp, ok := p.takeOSCBytesLocked(&cb); ok {
						if nStack < len(stackSpans) {
							stackSpans[nStack] = sp
							nStack++
						} else {
							if pooledSpans == nil {
								pooledSpans = oscSpanPool.Get().(*[]oscSpan)
								overflow = (*pooledSpans)[:0]
							}
							overflow = append(overflow, sp)
						}
					}
					state = ansiparser.GroundState
					continue
				}
				// Unterminated OSC interrupted by another sequence: discard cleanly.
				p.buf = p.buf[:0]
				p.overflow = false
			}
			nextState, action := ansiparser.Table.Transition(ansiparser.EscapeState, b)
			if nextState == ansiparser.OscStringState && action == ansiparser.StartAction {
				p.buf = p.buf[:0]
				p.overflow = false
			} else if nextState == ansiparser.Utf8State && action == ansiparser.CollectAction {
				utf8Rem = utf8TrailingBytes(b)
			}
			state = nextState

		case ansiparser.OscStringState:
			start := i
			for i < n && oscPutTable[data[i]] {
				i++
			}
			seg := data[start:i]

			// Zero-copy fast path when the full OSC payload fits within the current chunk.
			if len(p.buf) == 0 && !p.overflow && i < n {
				term := data[i]
				if term == 0x07 {
					if len(seg) > 0 && len(seg) <= MaxBufferSize {
						if semi, ok := wantOSCPayload(seg, &cb); ok {
							sp := oscSpan{raw: seg, semi: semi}
							if nStack < len(stackSpans) {
								stackSpans[nStack] = sp
								nStack++
							} else {
								if pooledSpans == nil {
									pooledSpans = oscSpanPool.Get().(*[]oscSpan)
									overflow = (*pooledSpans)[:0]
								}
								overflow = append(overflow, sp)
							}
						}
					}
					state = ansiparser.GroundState
					i++
					continue
				}
				if term == 0x1b && i+1 < n && data[i+1] == '\\' {
					if len(seg) > 0 && len(seg) <= MaxBufferSize {
						if semi, ok := wantOSCPayload(seg, &cb); ok {
							sp := oscSpan{raw: seg, semi: semi}
							if nStack < len(stackSpans) {
								stackSpans[nStack] = sp
								nStack++
							} else {
								if pooledSpans == nil {
									pooledSpans = oscSpanPool.Get().(*[]oscSpan)
									overflow = (*pooledSpans)[:0]
								}
								overflow = append(overflow, sp)
							}
						}
					}
					state = ansiparser.GroundState
					i += 2
					continue
				}
				if term == 0x18 || term == 0x1a {
					state = ansiparser.GroundState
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
			nextState, action := ansiparser.Table.Transition(ansiparser.OscStringState, b)
			switch {
			case b == 0x07 && action == ansiparser.DispatchAction:
				if sp, ok := p.takeOSCBytesLocked(&cb); ok {
					if nStack < len(stackSpans) {
						stackSpans[nStack] = sp
						nStack++
					} else {
						if pooledSpans == nil {
							pooledSpans = oscSpanPool.Get().(*[]oscSpan)
							overflow = (*pooledSpans)[:0]
						}
						overflow = append(overflow, sp)
					}
				}
				state = nextState
			case b == 0x1b && nextState == ansiparser.EscapeState:
				// Defer dispatch until '\\' confirms 7-bit ST in EscapeState.
				pendingST = true
				state = ansiparser.EscapeState
			case nextState == ansiparser.GroundState:
				// CAN / SUB aborts control string per ECMA-48.
				p.buf = p.buf[:0]
				p.overflow = false
				state = ansiparser.GroundState
			default:
				state = nextState
			}

		default:
			for i < n {
				b := data[i]
				i++
				nextState, action := ansiparser.Table.Transition(state, b)
				if nextState == ansiparser.Utf8State && action == ansiparser.CollectAction {
					utf8Rem = utf8TrailingBytes(b)
				}
				state = nextState
				if state == ansiparser.GroundState || state == ansiparser.EscapeState || state == ansiparser.OscStringState || state == ansiparser.Utf8State {
					break
				}
			}
		}
	}
	p.state = state
	p.utf8Rem = utf8Rem
	p.pendingST = pendingST
	p.mu.Unlock()

	for j := 0; j < nStack; j++ {
		p.dispatchBytes(stackSpans[j].raw, stackSpans[j].semi)
	}
	if pooledSpans != nil {
		for _, sp := range overflow {
			p.dispatchBytes(sp.raw, sp.semi)
		}
		clear(overflow)
		if cap(overflow) <= 4096 {
			*pooledSpans = overflow[:0]
			oscSpanPool.Put(pooledSpans)
		}
	}
}

func wantOSCPayload(raw []byte, cb *Callbacks) (int, bool) {
	semi := bytes.IndexByte(raw, ';')
	if semi <= 0 {
		return -1, false
	}
	switch string(raw[:semi]) {
	case "0", "2":
		return semi, cb.OnTitle != nil
	case "7":
		return semi, cb.OnDir != nil
	case "9":
		return semi, cb.OnProgress != nil || cb.OnStatus != nil || cb.OnNotification != nil
	case "26":
		return semi, cb.OnAgentProtocol != nil
	case "52":
		return semi, cb.OnClipboard != nil
	case "99", "777":
		return semi, cb.OnNotification != nil
	case "7501":
		return semi, cb.OnStatus != nil
	case "7502":
		return semi, cb.OnShellPID != nil
	case "7577":
		return semi, cb.OnResume != nil
	default:
		return -1, false
	}
}

func (p *Parser) now() time.Time {
	if p.nowFunc != nil {
		return p.nowFunc()
	}
	return time.Now().UTC()
}

func (p *Parser) takeOSCBytesLocked(cb *Callbacks) (oscSpan, bool) {
	if p.overflow {
		p.overflow = false
		p.buf = p.buf[:0]
		return oscSpan{}, false
	}
	if len(p.buf) == 0 {
		return oscSpan{}, false
	}
	semi, ok := wantOSCPayload(p.buf, cb)
	if !ok {
		p.buf = p.buf[:0]
		return oscSpan{}, false
	}
	payload := append([]byte(nil), p.buf...)
	p.buf = p.buf[:0]
	return oscSpan{raw: payload, semi: semi}, true
}

func (p *Parser) dispatchBytes(payload []byte, semi int) {
	if semi < 0 || semi >= len(payload) {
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
		semi := bytes.IndexByte(rest, ';')
		var part []byte
		if semi >= 0 {
			part = rest[:semi]
			rest = rest[semi+1:]
		} else {
			part = rest
		}
		part = bytes.TrimSpace(part)
		if eq := bytes.IndexByte(part, '='); eq >= 0 {
			k := bytes.TrimSpace(part[:eq])
			if len(k) == 3 &&
				(k[0] == 'p' || k[0] == 'P') &&
				(k[1] == 'i' || k[1] == 'I') &&
				(k[2] == 'd' || k[2] == 'D') {
				if pid, ok := parsePositiveIntBytes(bytes.TrimSpace(part[eq+1:])); ok {
					p.cb.OnShellPID(pid)
				}
			}
		}
		if semi < 0 {
			break
		}
	}
}

func parsePositiveIntBytes(b []byte) (int, bool) {
	if len(b) == 0 || b[0] == '+' || b[0] == '-' {
		return 0, false
	}
	v, err := strconv.Atoi(string(b))
	return v, err == nil && v > 0
}

func parseNonNegIntBytes(b []byte) (int, bool) {
	if len(b) == 0 || b[0] == '+' || b[0] == '-' {
		return 0, false
	}
	v, err := strconv.Atoi(string(b))
	return v, err == nil && v >= 0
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
		if unescaped, err := url.PathUnescape(string(rawPath)); err == nil {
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
	rest := body[2:]
	semi := bytes.IndexByte(rest, ';')
	var stateBytes, progRest []byte
	hasProg := semi >= 0
	if hasProg {
		stateBytes = rest[:semi]
		progRest = rest[semi+1:]
	} else {
		stateBytes = rest
	}
	stateNum, ok := parseNonNegIntBytes(bytes.TrimSpace(stateBytes))
	if !ok || stateNum < 0 || stateNum > 4 {
		return protocol.ProgramStatus{}, false
	}

	var prog *float64
	if hasProg {
		if semi2 := bytes.IndexByte(progRest, ';'); semi2 >= 0 {
			progRest = progRest[:semi2]
		}
		progRest = bytes.TrimSpace(progRest)
		if len(progRest) > 0 {
			if n, ok := parseNonNegIntBytes(progRest); ok {
				if n > 100 {
					return protocol.ProgramStatus{}, false
				}
				prog = &pctProgress[n]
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
		if isPct || (n > 1 && n <= 100) {
			if n > 100 {
				return &pctProgress[100], true
			}
			return &pctProgress[n], true
		}
		if n == 0 {
			return &pctProgress[0], true
		}
		return &pctProgress[100], true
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
			eq := bytes.IndexByte(part, '=')
			if eq < 0 {
				return statusKVSpans{}, false
			}
			k := bytes.TrimSpace(part[:eq])
			v := part[eq+1:]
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
		if err := segjson.Unmarshal(trimmed, &status); err != nil {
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
	semiIdx := bytes.IndexByte(trimmed, ';')
	hasSemi := semiIdx >= 0
	firstTok := trimmed
	var rest []byte
	if hasSemi {
		firstTok = trimmed[:semiIdx]
		rest = trimmed[semiIdx+1:]
	}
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
		if err := segjson.Unmarshal([]byte(trimmed), &raw); err != nil {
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
			if err := segjson.Unmarshal(cmdRaw, &list); err == nil {
				rec.Command = list
			} else {
				var single string
				if err := segjson.Unmarshal(cmdRaw, &single); err == nil {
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
				if err := segjson.Unmarshal([]byte(val), &list); err == nil {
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
				if err := segjson.Unmarshal([]byte(val), &m); err == nil {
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
		semi := bytes.IndexByte(rest, ';')
		var field []byte
		if semi >= 0 {
			field = rest[:semi]
			rest = rest[semi+1:]
		} else {
			field = rest
		}
		field = bytes.TrimSpace(field)
		if len(field) > 0 {
			eq := bytes.IndexByte(field, '=')
			if eq < 0 {
				if len(stateRaw) == 0 {
					stateRaw = field
					matched = true
				}
			} else {
				k := bytes.TrimSpace(field[:eq])
				v := field[eq+1:]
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
		if semi < 0 {
			break
		}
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
	words, err := shlex.Split(s)
	if err != nil {
		return strings.Fields(s)
	}
	return words
}
