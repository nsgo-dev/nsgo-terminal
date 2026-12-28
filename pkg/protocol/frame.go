package protocol

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// Stream subprotocol identifiers for Weft binary streams.
const (
	ProtocolTerminalMirrorV1 = "weft.terminal.mirror.v1"
	ProtocolDataBytesV1      = "weft.data.bytes.v1"
)

// Binary stream frame types.
const (
	FrameData   byte = 1 // VT mirror output or file bytes
	FrameInput  byte = 2 // Terminal stdin bytes
	FrameResize byte = 3 // JSON ResizePayload {cols, rows, cell_w, cell_h}
	FrameEOF    byte = 4 // End of stream
	FrameOK     byte = 5 // Positive acknowledgement
	FrameError  byte = 6 // UTF-8 error message
	FramePing   byte = 7 // Keepalive ping
	FramePong   byte = 8 // Keepalive pong
)

// FrameHeaderSize is the fixed 5-byte binary header: [1 byte type][4 bytes big-endian length].
const FrameHeaderSize = 5

// MaxFrameSize guards against unbounded allocations when reading binary frames (16 MiB).
const MaxFrameSize = 16 << 20

// ErrFrameTooLarge is returned when a frame payload exceeds MaxFrameSize.
var ErrFrameTooLarge = errors.New("protocol: frame exceeds maximum size")

// ResizePayload is the JSON payload carried by FrameResize frames.
type ResizePayload struct {
	Cols  int `json:"cols"`
	Rows  int `json:"rows"`
	CellW int `json:"cell_w,omitempty"`
	CellH int `json:"cell_h,omitempty"`
}

const frameWriteInlineMax = 32 * 1024

var frameWritePool = sync.Pool{
	New: func() any {
		return new([FrameHeaderSize + frameWriteInlineMax]byte)
	},
}

var frameHeaderPool = sync.Pool{
	New: func() any {
		return new([FrameHeaderSize]byte)
	},
}

// WriteFrame writes a length-prefixed binary frame:
// [1 byte frameType][4 bytes big-endian uint32 length][payload].
func WriteFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return ErrFrameTooLarge
	}

	// Combine header + payload into one Write call up to 32 KiB to minimize syscalls and partial framing.
	if len(payload) <= frameWriteInlineMax {
		bp := frameWritePool.Get().(*[FrameHeaderSize + frameWriteInlineMax]byte)
		bp[0] = typ
		binary.BigEndian.PutUint32(bp[1:FrameHeaderSize], uint32(len(payload)))
		copy(bp[FrameHeaderSize:], payload)
		_, err := w.Write(bp[:FrameHeaderSize+len(payload)])
		frameWritePool.Put(bp)
		return err
	}

	hp := frameHeaderPool.Get().(*[FrameHeaderSize]byte)
	hp[0] = typ
	binary.BigEndian.PutUint32(hp[1:FrameHeaderSize], uint32(len(payload)))
	_, err := w.Write(hp[:])
	frameHeaderPool.Put(hp)
	if err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

// ReadFrame reads a single length-prefixed binary frame from r.
// Returns ErrFrameTooLarge without allocating if the declared length exceeds MaxFrameSize.
func ReadFrame(r io.Reader) (byte, []byte, error) {
	return ReadFrameInto(r, nil)
}

// ReadFrameInto reads a single length-prefixed binary frame from r.
// When the payload fits within len(dst), it reads directly into dst[:length]
// without allocating; otherwise it allocates a new payload slice.
func ReadFrameInto(r io.Reader, dst []byte) (byte, []byte, error) {
	var typ byte
	var length uint32
	if br, ok := r.(*bufio.Reader); ok {
		hdr, err := br.Peek(FrameHeaderSize)
		if err != nil {
			if errors.Is(err, io.EOF) && len(hdr) > 0 {
				return 0, nil, io.ErrUnexpectedEOF
			}
			return 0, nil, err
		}
		typ = hdr[0]
		length = binary.BigEndian.Uint32(hdr[1:FrameHeaderSize])
		_, _ = br.Discard(FrameHeaderSize)
	} else {
		hp := frameHeaderPool.Get().(*[FrameHeaderSize]byte)
		_, err := io.ReadFull(r, hp[:])
		if err != nil {
			frameHeaderPool.Put(hp)
			return 0, nil, err
		}
		typ = hp[0]
		length = binary.BigEndian.Uint32(hp[1:FrameHeaderSize])
		frameHeaderPool.Put(hp)
	}
	if length > MaxFrameSize {
		return 0, nil, ErrFrameTooLarge
	}
	if length == 0 {
		return typ, nil, nil
	}
	var payload []byte
	if int(length) <= len(dst) {
		payload = dst[:length]
	} else {
		payload = make([]byte, length)
	}
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return typ, payload, nil
}

// AppendResizePayload appends the JSON encoding of resize to dst without allocating.
func AppendResizePayload(dst []byte, resize ResizePayload) []byte {
	dst = append(dst, `{"cols":`...)
	dst = strconv.AppendInt(dst, int64(resize.Cols), 10)
	dst = append(dst, `,"rows":`...)
	dst = strconv.AppendInt(dst, int64(resize.Rows), 10)
	if resize.CellW != 0 {
		dst = append(dst, `,"cell_w":`...)
		dst = strconv.AppendInt(dst, int64(resize.CellW), 10)
	}
	if resize.CellH != 0 {
		dst = append(dst, `,"cell_h":`...)
		dst = strconv.AppendInt(dst, int64(resize.CellH), 10)
	}
	dst = append(dst, '}')
	return dst
}

// WriteResizeFrame encodes a ResizePayload and writes it as a FrameResize frame.
func WriteResizeFrame(w io.Writer, resize ResizePayload) error {
	bp := frameWritePool.Get().(*[FrameHeaderSize + frameWriteInlineMax]byte)
	p := AppendResizePayload(bp[FrameHeaderSize:FrameHeaderSize], resize)

	bp[0] = FrameResize
	binary.BigEndian.PutUint32(bp[1:FrameHeaderSize], uint32(len(p)))
	_, err := w.Write(bp[:FrameHeaderSize+len(p)])
	frameWritePool.Put(bp)
	return err
}

// ParseResizePayload decodes a FrameResize JSON payload.
func ParseResizePayload(payload []byte) (ResizePayload, error) {
	if r, ok := parseResizePayloadFast(payload); ok {
		return r, nil
	}
	var r ResizePayload
	if err := json.Unmarshal(payload, &r); err != nil {
		return ResizePayload{}, fmt.Errorf("protocol: unmarshal resize payload: %w", err)
	}
	return r, nil
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func parseResizePayloadFast(b []byte) (ResizePayload, bool) {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return ResizePayload{}, false
	}
	i = skipJSONWS(b, i+1)
	var r ResizePayload
	if i < len(b) && b[i] == '}' {
		return r, skipJSONWS(b, i+1) == len(b)
	}
	for {
		if i >= len(b) || b[i] != '"' {
			return ResizePayload{}, false
		}
		i++
		keyStart := i
		for i < len(b) && b[i] != '"' {
			if b[i] == '\\' || b[i] < 0x20 {
				return ResizePayload{}, false
			}
			i++
		}
		if i >= len(b) {
			return ResizePayload{}, false
		}
		key := b[keyStart:i]
		i = skipJSONWS(b, i+1)
		if i >= len(b) || b[i] != ':' {
			return ResizePayload{}, false
		}
		i = skipJSONWS(b, i+1)
		if i >= len(b) {
			return ResizePayload{}, false
		}
		neg := false
		if b[i] == '-' {
			neg = true
			i++
			if i >= len(b) {
				return ResizePayload{}, false
			}
		}
		if b[i] < '0' || b[i] > '9' {
			return ResizePayload{}, false
		}
		// Reject leading zeros like 01 (let json.Unmarshal report exact error).
		if b[i] == '0' && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '9' {
			return ResizePayload{}, false
		}
		var val int64
		digits := 0
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if digits >= 18 {
				return ResizePayload{}, false
			}
			val = val*10 + int64(b[i]-'0')
			i++
			digits++
		}
		if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
			return ResizePayload{}, false
		}
		if neg {
			val = -val
		}
		switch string(key) {
		case "cols":
			r.Cols = int(val)
		case "rows":
			r.Rows = int(val)
		case "cell_w":
			r.CellW = int(val)
		case "cell_h":
			r.CellH = int(val)
		default:
			return ResizePayload{}, false
		}
		i = skipJSONWS(b, i)
		if i >= len(b) {
			return ResizePayload{}, false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return r, skipJSONWS(b, i+1) == len(b)
		}
		return ResizePayload{}, false
	}
}
