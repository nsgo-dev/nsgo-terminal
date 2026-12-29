package client

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Compile-time checks verifying MirrorConn plugs 1:1 into NSGo's
// base/terminal.Options{Conn: mc, ResizeByConn: true}.
var (
	_ io.ReadWriteCloser = (*MirrorConn)(nil)
	_ interface {
		Resize(cols, rows int) error
		ResizePixels(cols, rows, cellWidth, cellHeight int) error
	} = (*MirrorConn)(nil)
	_ io.ReadWriteCloser = (*ByteStream)(nil)
)

// StreamError represents a protocol.FrameError message received on a binary data stream.
type StreamError struct {
	Message string
}

func (e *StreamError) Error() string {
	return fmt.Sprintf("client: stream error: %s", e.Message)
}

// MirrorConn adapts a framed binary Weft terminal mirror stream into an
// io.ReadWriteCloser + Resize/ResizePixels connection suitable for NSGo's
// base/terminal.Options{Conn: mc, ResizeByConn: true}.
type MirrorConn struct {
	conn   DataConn
	into   FrameIntoReader
	readMu sync.Mutex

	readBuf []byte
	readOff int

	resizeMu sync.Mutex
	onResize func(cols, rows int)

	writeMu   sync.Mutex
	resizeBuf [96]byte
	resizeReq protocol.ResizePayload
	closed    bool
	closeOnce sync.Once
}

// SetResizeHandler registers a callback invoked synchronously inside Read whenever
// the server emits a protocol.FrameResize frame before subsequent screen data.
// Clients using base/terminal.Options{ResizeByConn: true} must wire this to term.Resize
// so the local VT grid stays cell-for-cell synchronized with the server's Mirror.
func (m *MirrorConn) SetResizeHandler(fn func(cols, rows int)) {
	m.resizeMu.Lock()
	m.onResize = fn
	m.resizeMu.Unlock()
}

// NewMirrorConn wraps an already-connected binary DataConn as a MirrorConn.
func NewMirrorConn(conn DataConn) *MirrorConn {
	into, _ := conn.(FrameIntoReader)
	return &MirrorConn{conn: conn, into: into}
}

// OpenMirror requests a one-time terminal mirror ticket for blockID, opens the
// binary data stream using DataHandshake (or WebSocket /ws/data), and returns
// a MirrorConn ready for base/terminal.
func (c *Client) OpenMirror(ctx context.Context, blockID string) (*MirrorConn, error) {
	ticket, err := c.DataConnect(ctx, blockID, protocol.ProtocolTerminalMirrorV1)
	if err != nil {
		return nil, err
	}
	dc, err := c.openDataConn(ctx, ticket, protocol.ProtocolTerminalMirrorV1)
	if err != nil {
		return nil, err
	}
	return NewMirrorConn(dc), nil
}

// Read returns buffered VT mirror bytes from incoming protocol.FrameData frames.
func (m *MirrorConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	m.readMu.Lock()
	defer m.readMu.Unlock()

	for m.readOff >= len(m.readBuf) {
		var (
			typ     byte
			payload []byte
			err     error
		)
		if m.into != nil {
			typ, payload, err = m.into.ReadFrameInto(p)
		} else {
			typ, payload, err = m.conn.ReadFrame()
		}
		if err != nil {
			return 0, err
		}
		switch typ {
		case protocol.FrameData:
			if len(payload) == 0 {
				continue
			}
			// Zero-copy fast path when ReadFrameInto filled p directly.
			if len(payload) <= len(p) && &payload[0] == &p[0] {
				return len(payload), nil
			}
			m.readBuf = payload
			m.readOff = 0
		case protocol.FrameEOF:
			return 0, io.EOF
		case protocol.FrameError:
			return 0, &StreamError{Message: string(payload)}
		case protocol.FrameResize:
			if r, err := protocol.ParseResizePayload(payload); err == nil && r.Cols > 0 && r.Rows > 0 {
				m.resizeMu.Lock()
				fn := m.onResize
				m.resizeMu.Unlock()
				if fn != nil {
					fn(r.Cols, r.Rows)
				}
			}
			continue
		case protocol.FramePing:
			_ = m.writeFrame(protocol.FramePong, payload)
		case protocol.FramePong, protocol.FrameOK:
			continue
		default:
			continue
		}
	}

	n := copy(p, m.readBuf[m.readOff:])
	m.readOff += n
	if m.readOff >= len(m.readBuf) {
		m.readBuf = nil
		m.readOff = 0
	}
	return n, nil
}

// Write sends terminal input bytes as protocol.FrameInput frame(s).
func (m *MirrorConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if m.closed {
		return 0, ErrStreamClosed
	}

	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > protocol.MaxFrameSize {
			chunk = p[:protocol.MaxFrameSize]
		}
		if err := m.conn.WriteFrame(protocol.FrameInput, chunk); err != nil {
			return written, err
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

// ResizePixels sends a protocol.FrameResize frame encoded via protocol.AppendResizePayloadPtr.
func (m *MirrorConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if m.closed {
		return ErrStreamClosed
	}
	m.resizeReq = protocol.ResizePayload{
		Cols:  cols,
		Rows:  rows,
		CellW: cellWidth,
		CellH: cellHeight,
	}
	payload := protocol.AppendResizePayloadPtr(m.resizeBuf[:0], &m.resizeReq)
	return m.conn.WriteFrame(protocol.FrameResize, payload)
}

// Resize sends a protocol.FrameResize frame without pixel dimensions.
func (m *MirrorConn) Resize(cols, rows int) error {
	return m.ResizePixels(cols, rows, 0, 0)
}

// Close sends a best-effort protocol.FrameEOF and closes the underlying data stream.
func (m *MirrorConn) Close() error {
	var err error
	m.closeOnce.Do(func() {
		m.writeMu.Lock()
		m.closed = true
		_ = m.conn.WriteFrame(protocol.FrameEOF, nil)
		m.writeMu.Unlock()
		err = m.conn.Close()
	})
	return err
}

func (m *MirrorConn) writeFrame(typ byte, payload []byte) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if m.closed {
		return ErrStreamClosed
	}
	return m.conn.WriteFrame(typ, payload)
}

// ByteStream wraps a framed binary stream speaking protocol.ProtocolDataBytesV1
// for file transfers (weft cp) and port-forwarding tunnels (weft forward).
type ByteStream struct {
	conn   DataConn
	into   FrameIntoReader
	readMu sync.Mutex

	readBuf []byte
	readOff int

	writeMu   sync.Mutex
	eofSent   bool
	closed    bool
	closeOnce sync.Once
}

// NewByteStream wraps an already-connected binary DataConn as a ByteStream.
func NewByteStream(conn DataConn) *ByteStream {
	into, _ := conn.(FrameIntoReader)
	return &ByteStream{conn: conn, into: into}
}

// OpenByteStream dials a binary data stream for ticket using protocol.ProtocolDataBytesV1.
func (c *Client) OpenByteStream(ctx context.Context, ticket string) (*ByteStream, error) {
	dc, err := c.openDataConn(ctx, ticket, protocol.ProtocolDataBytesV1)
	if err != nil {
		return nil, err
	}
	return NewByteStream(dc), nil
}

// Read returns buffered bytes from incoming protocol.FrameData frames.
func (s *ByteStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	s.readMu.Lock()
	defer s.readMu.Unlock()

	for s.readOff >= len(s.readBuf) {
		var (
			typ     byte
			payload []byte
			err     error
		)
		if s.into != nil {
			typ, payload, err = s.into.ReadFrameInto(p)
		} else {
			typ, payload, err = s.conn.ReadFrame()
		}
		if err != nil {
			return 0, err
		}
		switch typ {
		case protocol.FrameData:
			if len(payload) == 0 {
				continue
			}
			if len(payload) <= len(p) && &payload[0] == &p[0] {
				return len(payload), nil
			}
			s.readBuf = payload
			s.readOff = 0
		case protocol.FrameEOF:
			return 0, io.EOF
		case protocol.FrameError:
			return 0, &StreamError{Message: string(payload)}
		case protocol.FramePing:
			_ = s.writeFrame(protocol.FramePong, payload)
		case protocol.FramePong, protocol.FrameOK:
			continue
		default:
			continue
		}
	}

	n := copy(p, s.readBuf[s.readOff:])
	s.readOff += n
	if s.readOff >= len(s.readBuf) {
		s.readBuf = nil
		s.readOff = 0
	}
	return n, nil
}

// Write sends raw stream bytes as protocol.FrameData frame(s).
func (s *ByteStream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed || s.eofSent {
		return 0, ErrStreamClosed
	}

	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > protocol.MaxFrameSize {
			chunk = p[:protocol.MaxFrameSize]
		}
		if err := s.conn.WriteFrame(protocol.FrameData, chunk); err != nil {
			return written, err
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

// SendEOF half-closes the write side of the ByteStream by sending protocol.FrameEOF
// without closing the underlying transport so the peer can still send trailing data or FrameOK.
func (s *ByteStream) SendEOF() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return ErrStreamClosed
	}
	if s.eofSent {
		return nil
	}
	s.eofSent = true
	return s.conn.WriteFrame(protocol.FrameEOF, nil)
}

// Close sends protocol.FrameEOF if not already sent and closes the underlying DataConn.
func (s *ByteStream) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.writeMu.Lock()
		s.closed = true
		if !s.eofSent {
			s.eofSent = true
			_ = s.conn.WriteFrame(protocol.FrameEOF, nil)
		}
		s.writeMu.Unlock()
		err = s.conn.Close()
	})
	return err
}

func (s *ByteStream) writeFrame(typ byte, payload []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return ErrStreamClosed
	}
	return s.conn.WriteFrame(typ, payload)
}
