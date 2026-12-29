package protocol

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	segjson "github.com/segmentio/encoding/json"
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

type frameWriteBuf struct {
	buf    [FrameHeaderSize + frameWriteInlineMax]byte
	resize ResizePayload
}

var frameWritePool = sync.Pool{
	New: func() any {
		return new(frameWriteBuf)
	},
}

var frameHeaderPool = sync.Pool{
	New: func() any {
		return new([FrameHeaderSize]byte)
	},
}

var resizePayloadPool = sync.Pool{
	New: func() any {
		return new(ResizePayload)
	},
}

// WriteFrame writes a length-prefixed binary frame:
// [1 byte frameType][4 bytes big-endian uint32 length][payload].
func WriteFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return ErrFrameTooLarge
	}

	if len(payload) == 0 {
		hp := frameHeaderPool.Get().(*[FrameHeaderSize]byte)
		hp[0] = typ
		binary.BigEndian.PutUint32(hp[1:FrameHeaderSize], 0)
		_, err := w.Write(hp[:])
		frameHeaderPool.Put(hp)
		return err
	}

	// Combine header + payload into one Write call up to 32 KiB to minimize syscalls and partial framing.
	if len(payload) <= frameWriteInlineMax {
		bp := frameWritePool.Get().(*frameWriteBuf)
		bp.buf[0] = typ
		binary.BigEndian.PutUint32(bp.buf[1:FrameHeaderSize], uint32(len(payload)))
		copy(bp.buf[FrameHeaderSize:], payload)
		_, err := w.Write(bp.buf[:FrameHeaderSize+len(payload)])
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

// AppendResizePayload appends the JSON encoding of resize to dst.
func AppendResizePayload(dst []byte, resize ResizePayload) []byte {
	rp := resizePayloadPool.Get().(*ResizePayload)
	*rp = resize
	out, err := segjson.Append(dst, rp, 0)
	resizePayloadPool.Put(rp)
	if err != nil {
		return dst
	}
	return out
}

// AppendResizePayloadPtr appends the JSON encoding of *resize to dst without boxing.
func AppendResizePayloadPtr(dst []byte, resize *ResizePayload) []byte {
	if resize == nil {
		return dst
	}
	out, err := segjson.Append(dst, resize, 0)
	if err != nil {
		return dst
	}
	return out
}

// WriteResizeFrame encodes a ResizePayload and writes it as a FrameResize frame.
func WriteResizeFrame(w io.Writer, resize ResizePayload) error {
	bp := frameWritePool.Get().(*frameWriteBuf)
	bp.resize = resize
	p, err := segjson.Append(bp.buf[FrameHeaderSize:FrameHeaderSize], &bp.resize, 0)
	if err != nil {
		frameWritePool.Put(bp)
		return fmt.Errorf("protocol: marshal resize payload: %w", err)
	}

	bp.buf[0] = FrameResize
	binary.BigEndian.PutUint32(bp.buf[1:FrameHeaderSize], uint32(len(p)))
	_, err = w.Write(bp.buf[:FrameHeaderSize+len(p)])
	frameWritePool.Put(bp)
	return err
}

// ParseResizePayload decodes a FrameResize JSON payload.
func ParseResizePayload(payload []byte) (ResizePayload, error) {
	rp := resizePayloadPool.Get().(*ResizePayload)
	*rp = ResizePayload{}
	if err := segjson.Unmarshal(payload, rp); err != nil {
		resizePayloadPool.Put(rp)
		return ResizePayload{}, fmt.Errorf("protocol: unmarshal resize payload: %w", err)
	}
	r := *rp
	resizePayloadPool.Put(rp)
	return r, nil
}
