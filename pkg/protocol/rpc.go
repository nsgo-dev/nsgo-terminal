package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
)

// JSON-RPC envelope message types.
const (
	MessageTypeRequest  = "request"
	MessageTypeResponse = "response"
	MessageTypeEvent    = "event"
)

// Standard Weft RPC error codes.
const (
	ErrCodeNotFound         = "not_found"
	ErrCodeInvalidArgument  = "invalid_argument"
	ErrCodeAmbiguous        = "ambiguous"
	ErrCodePermissionDenied = "permission_denied"
	ErrCodeInternal         = "internal"
	ErrCodeUnsupported      = "unsupported"
	ErrCodeConflict         = "conflict"
)

// MaxMessageSize bounds a single JSON-RPC control frame on NDJSON transports.
const MaxMessageSize = MaxFrameSize

// ErrMessageTooLarge is returned when a JSON-RPC message exceeds MaxMessageSize.
var ErrMessageTooLarge = errors.New("protocol: message exceeds maximum size")

// Message is the wire envelope for the Weft JSON-RPC control protocol.
// On Unix sockets and TCP streams, messages are framed as newline-delimited JSON.
// On WebSocket transports, each message occupies a single text frame.
type Message struct {
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *RPCError       `json:"error,omitempty"`
	Event     *Event          `json:"event,omitempty"`
}

// RPCError represents a structured protocol error returned in a response envelope.
type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewRPCError constructs a structured RPCError.
func NewRPCError(code, message string, details any) *RPCError {
	return &RPCError{
		Code:    code,
		Message: message,
		Details: details,
	}
}

// NewRequest builds a request Message, marshaling params if non-nil.
func NewRequest(id, method, sessionID string, params any) (*Message, error) {
	msg := &Message{
		Type:      MessageTypeRequest,
		ID:        id,
		Method:    method,
		SessionID: sessionID,
	}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("marshal request params: %w", err)
		}
		msg.Params = raw
	}
	return msg, nil
}

// NewResponse builds a successful response Message, marshaling result if non-nil.
func NewResponse(id string, result any) (*Message, error) {
	msg := &Message{
		Type: MessageTypeResponse,
		ID:   id,
	}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, fmt.Errorf("marshal response result: %w", err)
		}
		msg.Result = raw
	}
	return msg, nil
}

// NewErrorResponse builds an error response Message.
func NewErrorResponse(id string, rpcErr *RPCError) *Message {
	return &Message{
		Type:  MessageTypeResponse,
		ID:    id,
		Error: rpcErr,
	}
}

// NewEventMessage wraps an Event in an event envelope Message.
func NewEventMessage(ev *Event) *Message {
	return &Message{
		Type:  MessageTypeEvent,
		Event: ev,
	}
}

var msgBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 1024))
	},
}

var msgSlicePool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

// WriteMessage writes a single newline-delimited JSON Message to w.
func WriteMessage(w io.Writer, msg *Message) error {
	if msg == nil {
		return errors.New("protocol: nil message")
	}
	bp := msgSlicePool.Get().(*[]byte)
	if out, ok := appendMessageJSON((*bp)[:0], msg); ok {
		if len(out)-1 > MaxMessageSize {
			if cap(out) <= 64*1024 {
				*bp = out[:0]
				msgSlicePool.Put(bp)
			}
			return ErrMessageTooLarge
		}
		_, err := w.Write(out)
		if cap(out) <= 64*1024 {
			*bp = out[:0]
			msgSlicePool.Put(bp)
		}
		return err
	}
	if cap(*bp) <= 64*1024 {
		msgSlicePool.Put(bp)
	}

	buf := msgBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	err := enc.Encode(msg)
	if err != nil {
		if buf.Cap() <= 64*1024 {
			msgBufPool.Put(buf)
		}
		return fmt.Errorf("protocol: marshal message: %w", err)
	}
	if buf.Len()-1 > MaxMessageSize {
		if buf.Cap() <= 64*1024 {
			msgBufPool.Put(buf)
		}
		return ErrMessageTooLarge
	}
	_, err = w.Write(buf.Bytes())
	if buf.Cap() <= 64*1024 {
		msgBufPool.Put(buf)
	}
	return err
}

func appendSimpleJSONString(dst []byte, s string) ([]byte, bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return dst, false
		}
	}
	dst = append(dst, '"')
	dst = append(dst, s...)
	dst = append(dst, '"')
	return dst, true
}

// isCleanCompactJSON reports whether b is a valid compact JSON value containing
// only safe ASCII bytes (no whitespace outside strings, no HTML-escaped chars).
func isCleanCompactJSON(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	end, ok := scanCleanCompactJSONValue(b, 0)
	return ok && end == len(b)
}

func scanCleanCompactJSONValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '{':
		i++
		if i < len(b) && b[i] == '}' {
			return i + 1, true
		}
		for {
			if i >= len(b) || b[i] != '"' {
				return 0, false
			}
			var ok bool
			i, ok = scanCleanJSONString(b, i)
			if !ok || i >= len(b) || b[i] != ':' {
				return 0, false
			}
			i, ok = scanCleanCompactJSONValue(b, i+1)
			if !ok || i >= len(b) {
				return 0, false
			}
			if b[i] == ',' {
				i++
				continue
			}
			if b[i] == '}' {
				return i + 1, true
			}
			return 0, false
		}
	case '[':
		i++
		if i < len(b) && b[i] == ']' {
			return i + 1, true
		}
		for {
			var ok bool
			i, ok = scanCleanCompactJSONValue(b, i)
			if !ok || i >= len(b) {
				return 0, false
			}
			if b[i] == ',' {
				i++
				continue
			}
			if b[i] == ']' {
				return i + 1, true
			}
			return 0, false
		}
	case '"':
		return scanCleanJSONString(b, i)
	case 't':
		if i+4 <= len(b) && b[i+1] == 'r' && b[i+2] == 'u' && b[i+3] == 'e' {
			return i + 4, true
		}
		return 0, false
	case 'f':
		if i+5 <= len(b) && b[i+1] == 'a' && b[i+2] == 'l' && b[i+3] == 's' && b[i+4] == 'e' {
			return i + 5, true
		}
		return 0, false
	case 'n':
		if i+4 <= len(b) && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l' {
			return i + 4, true
		}
		return 0, false
	default:
		return scanJSONNumber(b, i)
	}
}

func scanCleanJSONString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, false
	}
	i++
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return i + 1, true
		}
		if c < 0x20 || c >= 0x80 || c == '\\' || c == '<' || c == '>' || c == '&' {
			return 0, false
		}
		i++
	}
	return 0, false
}

func scanJSONNumber(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return 0, false
	}
	if b[i] == '-' {
		i++
		if i >= len(b) {
			return 0, false
		}
	}
	if b[i] == '0' {
		i++
	} else if b[i] >= '1' && b[i] <= '9' {
		i++
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return 0, false
	}
	if i < len(b) && b[i] == '.' {
		i++
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return 0, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return 0, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	return i, true
}

func appendMessageJSON(dst []byte, msg *Message) ([]byte, bool) {
	if msg.Error != nil {
		return dst, false
	}
	dst = append(dst, `{"type":`...)
	var ok bool
	if dst, ok = appendSimpleJSONString(dst, msg.Type); !ok {
		return dst, false
	}
	if msg.ID != "" {
		dst = append(dst, `,"id":`...)
		if dst, ok = appendSimpleJSONString(dst, msg.ID); !ok {
			return dst, false
		}
	}
	if msg.Method != "" {
		dst = append(dst, `,"method":`...)
		if dst, ok = appendSimpleJSONString(dst, msg.Method); !ok {
			return dst, false
		}
	}
	if msg.SessionID != "" {
		dst = append(dst, `,"session_id":`...)
		if dst, ok = appendSimpleJSONString(dst, msg.SessionID); !ok {
			return dst, false
		}
	}
	if len(msg.Params) > 0 {
		if !isCleanCompactJSON(msg.Params) {
			return dst, false
		}
		dst = append(dst, `,"params":`...)
		dst = append(dst, msg.Params...)
	}
	if len(msg.Result) > 0 {
		if !isCleanCompactJSON(msg.Result) {
			return dst, false
		}
		dst = append(dst, `,"result":`...)
		dst = append(dst, msg.Result...)
	}
	if msg.Event != nil {
		ev := msg.Event
		if y := ev.Timestamp.Year(); y < 0 || y > 9999 {
			return dst, false
		}
		dst = append(dst, `,"event":{"seq":`...)
		dst = strconv.AppendUint(dst, ev.Seq, 10)
		dst = append(dst, `,"type":`...)
		if dst, ok = appendSimpleJSONString(dst, ev.Type); !ok {
			return dst, false
		}
		if ev.SessionID != "" {
			dst = append(dst, `,"session_id":`...)
			if dst, ok = appendSimpleJSONString(dst, ev.SessionID); !ok {
				return dst, false
			}
		}
		if ev.WindowID != "" {
			dst = append(dst, `,"window_id":`...)
			if dst, ok = appendSimpleJSONString(dst, ev.WindowID); !ok {
				return dst, false
			}
		}
		if ev.BlockID != "" {
			dst = append(dst, `,"block_id":`...)
			if dst, ok = appendSimpleJSONString(dst, ev.BlockID); !ok {
				return dst, false
			}
		}
		if ev.ClientID != "" {
			dst = append(dst, `,"client_id":`...)
			if dst, ok = appendSimpleJSONString(dst, ev.ClientID); !ok {
				return dst, false
			}
		}
		if ev.OriginClientID != "" {
			dst = append(dst, `,"origin_client_id":`...)
			if dst, ok = appendSimpleJSONString(dst, ev.OriginClientID); !ok {
				return dst, false
			}
		}
		dst = append(dst, `,"timestamp":"`...)
		dst = ev.Timestamp.AppendFormat(dst, time.RFC3339Nano)
		dst = append(dst, '"')
		if len(ev.Data) > 0 {
			if !isCleanCompactJSON(ev.Data) {
				return dst, false
			}
			dst = append(dst, `,"data":`...)
			dst = append(dst, ev.Data...)
		}
		dst = append(dst, '}')
	}
	dst = append(dst, '}', '\n')
	return dst, true
}

// ReadMessage reads a single newline-delimited JSON Message from r.
// Empty lines are skipped. Returns io.EOF when the stream ends cleanly.
func ReadMessage(r *bufio.Reader) (*Message, error) {
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		var line []byte
		if !isPrefix {
			if len(part) > MaxMessageSize {
				return nil, ErrMessageTooLarge
			}
			line = part
		} else {
			line = append(make([]byte, 0, len(part)*2), part...)
			for isPrefix {
				part, isPrefix, err = r.ReadLine()
				if err != nil {
					if errors.Is(err, io.EOF) && len(line) > 0 {
						break
					}
					return nil, err
				}
				if len(line)+len(part) > MaxMessageSize {
					// Drain remaining fragments of the oversized line so the stream stays aligned.
					for isPrefix {
						_, isPrefix, err = r.ReadLine()
						if err != nil {
							return nil, ErrMessageTooLarge
						}
					}
					return nil, ErrMessageTooLarge
				}
				line = append(line, part...)
			}
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if msg, ok := unmarshalMessageFast(line); ok {
			return msg, nil
		}
		var msg Message
		if err := json.Unmarshal(line, &msg); err != nil {
			return nil, fmt.Errorf("protocol: unmarshal message: %w", err)
		}
		return &msg, nil
	}
}

type eventMessageHolder struct {
	msg Message
	ev  Event
}

func internMessageType(b []byte) (string, bool) {
	switch string(b) {
	case MessageTypeRequest:
		return MessageTypeRequest, true
	case MessageTypeResponse:
		return MessageTypeResponse, true
	case MessageTypeEvent:
		return MessageTypeEvent, true
	default:
		return "", false
	}
}

func scanRawJSONStringFast(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, 0, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 || c >= 0x80 {
			return nil, 0, false
		}
		i++
	}
	return nil, 0, false
}

func scanRawJSONValueFast(b []byte, i int) ([]byte, int, bool) {
	i = skipJSONWS(b, i)
	start := i
	end, ok := scanCleanCompactJSONValue(b, i)
	if !ok {
		return nil, 0, false
	}
	return b[start:end], end, true
}

func parseRFC3339NanoUTCFast(b []byte) (time.Time, bool) {
	// Fast path for "2026-12-26T12:00:00Z" or "2026-12-26T12:00:00.123456789Z".
	if len(b) < 20 || b[len(b)-1] != 'Z' || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' {
		return time.Time{}, false
	}
	parse2 := func(off int) (int, bool) {
		a, c := b[off], b[off+1]
		if a < '0' || a > '9' || c < '0' || c > '9' {
			return 0, false
		}
		return int(a-'0')*10 + int(c-'0'), true
	}
	y1, ok1 := parse2(0)
	y2, ok2 := parse2(2)
	mon, ok3 := parse2(5)
	day, ok4 := parse2(8)
	hour, ok5 := parse2(11)
	minute, ok6 := parse2(14)
	sec, ok7 := parse2(17)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
		return time.Time{}, false
	}
	year := y1*100 + y2
	if mon < 1 || mon > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if len(b) > 20 {
		if b[19] != '.' || len(b) == 21 || len(b) > 30 {
			return time.Time{}, false
		}
		scale := 100_000_000
		for i := 20; i < len(b)-1; i++ {
			c := b[i]
			if c < '0' || c > '9' {
				return time.Time{}, false
			}
			nsec += int(c-'0') * scale
			scale /= 10
		}
	}
	t := time.Date(year, time.Month(mon), day, hour, minute, sec, nsec, time.UTC)
	if t.Day() != day || int(t.Month()) != mon {
		return time.Time{}, false
	}
	return t, true
}

type parsedEventSpans struct {
	seq            uint64
	typ            []byte
	sessionID      []byte
	windowID       []byte
	blockID        []byte
	clientID       []byte
	originClientID []byte
	timestamp      time.Time
	data           []byte
}

func scanEventFast(b []byte, i int) (parsedEventSpans, int, bool) {
	var ev parsedEventSpans
	i = skipJSONWS(b, i)
	if i >= len(b) || b[i] != '{' {
		return ev, 0, false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return ev, i + 1, true
	}
	for {
		key, next, ok := scanRawJSONStringFast(b, i)
		if !ok {
			return ev, 0, false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return ev, 0, false
		}
		i = skipJSONWS(b, i+1)
		switch string(key) {
		case "seq":
			if i >= len(b) || b[i] < '0' || b[i] > '9' {
				return ev, 0, false
			}
			if b[i] == '0' && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '9' {
				return ev, 0, false
			}
			var v uint64
			digits := 0
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				if digits >= 19 {
					return ev, 0, false
				}
				v = v*10 + uint64(b[i]-'0')
				i++
				digits++
			}
			if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
				return ev, 0, false
			}
			ev.seq = v
		case "type":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.typ = val
			i = end
		case "session_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.sessionID = val
			i = end
		case "window_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.windowID = val
			i = end
		case "block_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.blockID = val
			i = end
		case "client_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.clientID = val
			i = end
		case "origin_client_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.originClientID = val
			i = end
		case "timestamp":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ts, ok := parseRFC3339NanoUTCFast(val)
			if !ok {
				return ev, 0, false
			}
			ev.timestamp = ts
			i = end
		case "data":
			val, end, ok := scanRawJSONValueFast(b, i)
			if !ok {
				return ev, 0, false
			}
			ev.data = val
			i = end
		default:
			return ev, 0, false
		}
		i = skipJSONWS(b, i)
		if i >= len(b) {
			return ev, 0, false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return ev, i + 1, true
		}
		return ev, 0, false
	}
}

func unmarshalMessageFast(b []byte) (*Message, bool) {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return nil, false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		if skipJSONWS(b, i+1) == len(b) {
			return &Message{}, true
		}
		return nil, false
	}

	var (
		typBytes    []byte
		idBytes     []byte
		methodBytes []byte
		sessBytes   []byte
		paramsBytes []byte
		resultBytes []byte
		hasEvent    bool
		evSpans     parsedEventSpans
	)
	for {
		key, next, ok := scanRawJSONStringFast(b, i)
		if !ok {
			return nil, false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return nil, false
		}
		i = skipJSONWS(b, i+1)
		switch string(key) {
		case "type":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return nil, false
			}
			typBytes = val
			i = end
		case "id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return nil, false
			}
			idBytes = val
			i = end
		case "method":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return nil, false
			}
			methodBytes = val
			i = end
		case "session_id":
			val, end, ok := scanRawJSONStringFast(b, i)
			if !ok {
				return nil, false
			}
			sessBytes = val
			i = end
		case "params":
			val, end, ok := scanRawJSONValueFast(b, i)
			if !ok {
				return nil, false
			}
			paramsBytes = val
			i = end
		case "result":
			val, end, ok := scanRawJSONValueFast(b, i)
			if !ok {
				return nil, false
			}
			resultBytes = val
			i = end
		case "event":
			if i+4 <= len(b) && b[i] == 'n' && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l' {
				hasEvent = false
				i += 4
			} else {
				ev, end, ok := scanEventFast(b, i)
				if !ok {
					return nil, false
				}
				evSpans = ev
				hasEvent = true
				i = end
			}
		default:
			return nil, false
		}
		i = skipJSONWS(b, i)
		if i >= len(b) {
			return nil, false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			if skipJSONWS(b, i+1) != len(b) {
				return nil, false
			}
			break
		}
		return nil, false
	}

	// Pack all short string fields into a single allocation so we avoid per-field
	// heap strings while never retaining a reference to the caller's read buffer.
	internedType, isInterned := internMessageType(typBytes)
	strLen := len(idBytes) + len(methodBytes) + len(sessBytes)
	if !isInterned {
		strLen += len(typBytes)
	}
	if hasEvent {
		strLen += len(evSpans.typ) + len(evSpans.sessionID) + len(evSpans.windowID) +
			len(evSpans.blockID) + len(evSpans.clientID) + len(evSpans.originClientID)
	}

	var packed string
	if strLen > 0 {
		var stack [256]byte
		var dst []byte
		if strLen <= len(stack) {
			dst = stack[:0]
		} else {
			dst = make([]byte, 0, strLen)
		}
		if !isInterned {
			dst = append(dst, typBytes...)
		}
		dst = append(dst, idBytes...)
		dst = append(dst, methodBytes...)
		dst = append(dst, sessBytes...)
		if hasEvent {
			dst = append(dst, evSpans.typ...)
			dst = append(dst, evSpans.sessionID...)
			dst = append(dst, evSpans.windowID...)
			dst = append(dst, evSpans.blockID...)
			dst = append(dst, evSpans.clientID...)
			dst = append(dst, evSpans.originClientID...)
		}
		packed = string(dst)
	}

	off := 0
	take := func(raw []byte) string {
		if len(raw) == 0 {
			return ""
		}
		s := packed[off : off+len(raw)]
		off += len(raw)
		return s
	}

	var msg *Message
	var ev *Event
	if hasEvent {
		holder := new(eventMessageHolder)
		msg = &holder.msg
		ev = &holder.ev
		msg.Event = ev
	} else {
		msg = new(Message)
	}

	if isInterned {
		msg.Type = internedType
	} else {
		msg.Type = take(typBytes)
	}
	msg.ID = take(idBytes)
	msg.Method = take(methodBytes)
	msg.SessionID = take(sessBytes)
	if len(paramsBytes) > 0 {
		msg.Params = append([]byte(nil), paramsBytes...)
	}
	if len(resultBytes) > 0 {
		msg.Result = append([]byte(nil), resultBytes...)
	}
	if hasEvent {
		ev.Seq = evSpans.seq
		ev.Type = take(evSpans.typ)
		ev.SessionID = take(evSpans.sessionID)
		ev.WindowID = take(evSpans.windowID)
		ev.BlockID = take(evSpans.blockID)
		ev.ClientID = take(evSpans.clientID)
		ev.OriginClientID = take(evSpans.originClientID)
		ev.Timestamp = evSpans.timestamp
		if len(evSpans.data) > 0 {
			ev.Data = append([]byte(nil), evSpans.data...)
		}
	}
	return msg, true
}
