package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	segjson "github.com/segmentio/encoding/json"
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
		raw, err := segjson.Marshal(params)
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
		raw, err := segjson.Marshal(result)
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
	out, err := segjson.Append((*bp)[:0], msg, segjson.EscapeHTML|segjson.SortMapKeys)
	if err != nil {
		if cap(out) <= 64*1024 {
			*bp = out[:0]
			msgSlicePool.Put(bp)
		}
		return fmt.Errorf("protocol: marshal message: %w", err)
	}
	if len(out) > MaxMessageSize {
		if cap(out) <= 64*1024 {
			*bp = out[:0]
			msgSlicePool.Put(bp)
		}
		return ErrMessageTooLarge
	}
	out = append(out, '\n')
	_, err = w.Write(out)
	if cap(out) <= 64*1024 {
		*bp = out[:0]
		msgSlicePool.Put(bp)
	}
	return err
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
		if len(line) > 0 && (line[0] <= ' ' || line[len(line)-1] <= ' ' || line[0] >= 0x80 || line[len(line)-1] >= 0x80) {
			line = bytes.TrimSpace(line)
		}
		if len(line) == 0 {
			continue
		}
		var msg Message
		if err := segjson.Unmarshal(line, &msg); err != nil {
			return nil, fmt.Errorf("protocol: unmarshal message: %w", err)
		}
		return &msg, nil
	}
}
