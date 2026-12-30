package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

// Transport wire paths and handshake constants shared with pkg/server.
const (
	// WSPathRPC is the WebSocket endpoint path for JSON-RPC control traffic.
	WSPathRPC = "/ws/rpc"
	// WSPathData is the WebSocket endpoint path for binary framed data streams.
	WSPathData = "/ws/data"

	// DataHandshakeType is the JSON "type" field sent as the first newline-delimited
	// message on raw stream transports (Unix, TCP, SSH) before switching to
	// protocol.WriteFrame / protocol.ReadFrame binary framing.
	DataHandshakeType = "data_connect"
)

// TransportScheme identifies a supported Weft transport scheme.
type TransportScheme string

const (
	SchemeUnix TransportScheme = "unix"
	SchemeTCP  TransportScheme = "tcp"
	SchemeWS   TransportScheme = "ws"
	SchemeWSS  TransportScheme = "wss"
	SchemeSSH  TransportScheme = "ssh"
)

// Transport and stream sentinel errors.
var (
	ErrUnsupportedTransport = errors.New("client: unsupported transport on this platform")
	ErrClientClosed         = errors.New("client: connection closed")
	ErrStreamClosed         = errors.New("client: stream closed")
)

// DataHandshake is the single-line JSON handshake written on raw stream
// transports (Unix, TCP, SSH) immediately before switching to framed binary
// protocol.WriteFrame / protocol.ReadFrame frames:
//
//	{"type":"data_connect","ticket":"...","protocol":"weft.terminal.mirror.v1"}\n
//
// On WebSocket transports, clients dial WSPathData with query parameters
// ticket=<ticket>&protocol=<proto> and exchange binary WebSocket frames
// carrying protocol.WriteFrame bytes directly.
type DataHandshake struct {
	Type     string `json:"type"`
	Ticket   string `json:"ticket"`
	Protocol string `json:"protocol"`
	Token    string `json:"token,omitempty"`
}

// ControlTransport carries JSON-RPC control envelopes between client and server.
// Implementations must be safe for concurrent SendMessage, RecvMessage, and Close.
type ControlTransport interface {
	SendMessage(ctx context.Context, msg *protocol.Message) error
	RecvMessage(ctx context.Context) (*protocol.Message, error)
	Close() error
}

// Transport is an alias for ControlTransport.
type Transport = ControlTransport

// DataConn carries length-prefixed binary frames (protocol.Frame*) for terminal
// mirroring, file transfers, and port-forwarding tunnels.
type DataConn interface {
	WriteFrame(typ byte, payload []byte) error
	ReadFrame() (byte, []byte, error)
	Close() error
}

// FrameIntoReader is optionally implemented by DataConn implementations to read
// binary frames directly into caller-provided buffers without per-frame allocations.
type FrameIntoReader interface {
	ReadFrameInto(dst []byte) (byte, []byte, error)
}

// ParsedAddr holds a normalized Weft server address.
type ParsedAddr struct {
	Scheme TransportScheme
	Raw    string
	Path   string // Unix socket path
	Host   string // TCP host:port or SSH hostname
	User   string // SSH username (optional)
	Port   string // SSH port (optional)
	URL    string // WebSocket URL
}

// ParseAddress parses a Weft server address into a normalized ParsedAddr.
// Supported forms:
//   - unix:///path/to/sock or /path/to/sock
//   - tcp://host:port or host:port
//   - ws://host:port/... or wss://host:port/...
//   - ssh://[user@]host[:port]
func ParseAddress(addr string) (ParsedAddr, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ParsedAddr{}, errors.New("client: empty address")
	}

	switch {
	case strings.HasPrefix(addr, "unix://"):
		path := strings.TrimPrefix(addr, "unix://")
		if path == "" {
			return ParsedAddr{}, fmt.Errorf("client: invalid unix address %q", addr)
		}
		return ParsedAddr{Scheme: SchemeUnix, Raw: addr, Path: path}, nil

	case strings.HasPrefix(addr, "/"):
		return ParsedAddr{Scheme: SchemeUnix, Raw: addr, Path: addr}, nil

	case strings.HasPrefix(addr, "tcp://"):
		hostPort := strings.TrimPrefix(addr, "tcp://")
		if _, _, err := net.SplitHostPort(hostPort); err != nil {
			return ParsedAddr{}, fmt.Errorf("client: invalid tcp address %q: %w", addr, err)
		}
		return ParsedAddr{Scheme: SchemeTCP, Raw: addr, Host: hostPort}, nil

	case strings.HasPrefix(addr, "ws://") || strings.HasPrefix(addr, "wss://"):
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" {
			return ParsedAddr{}, fmt.Errorf("client: invalid websocket address %q", addr)
		}
		scheme := SchemeWS
		if u.Scheme == "wss" {
			scheme = SchemeWSS
		}
		return ParsedAddr{Scheme: scheme, Raw: addr, Host: u.Host, URL: addr}, nil

	case strings.HasPrefix(addr, "ssh://"):
		u, err := url.Parse(addr)
		if err != nil || u.Hostname() == "" {
			return ParsedAddr{}, fmt.Errorf("client: invalid ssh address %q", addr)
		}
		var user string
		if u.User != nil {
			user = u.User.Username()
		}
		return ParsedAddr{
			Scheme: SchemeSSH,
			Raw:    addr,
			Host:   u.Hostname(),
			User:   user,
			Port:   u.Port(),
		}, nil

	default:
		if strings.Contains(addr, "://") {
			return ParsedAddr{}, fmt.Errorf("client: unsupported address scheme in %q", addr)
		}
		if _, _, err := net.SplitHostPort(addr); err == nil {
			return ParsedAddr{Scheme: SchemeTCP, Raw: addr, Host: addr}, nil
		}
		return ParsedAddr{}, fmt.Errorf("client: invalid address %q", addr)
	}
}

// WriteDataHandshake encodes hs as a single newline-delimited JSON line.
func WriteDataHandshake(w io.Writer, hs DataHandshake) error {
	if hs.Type == "" {
		hs.Type = DataHandshakeType
	}
	var stack [256]byte
	buf, err := segjson.Append(stack[:0], hs, 0)
	if err != nil {
		return fmt.Errorf("client: marshal data handshake: %w", err)
	}
	buf = append(buf, '\n')
	_, err = w.Write(buf)
	return err
}

// ReadDataHandshake reads a single newline-delimited JSON DataHandshake line.
func ReadDataHandshake(r *bufio.Reader) (DataHandshake, error) {
	line, err := r.ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		return DataHandshake{}, err
	}
	var hs DataHandshake
	if err := segjson.Unmarshal(bytes.TrimSpace(line), &hs); err != nil {
		return DataHandshake{}, fmt.Errorf("client: unmarshal data handshake: %w", err)
	}
	if hs.Type != DataHandshakeType {
		return DataHandshake{}, fmt.Errorf("client: unexpected handshake type %q", hs.Type)
	}
	return hs, nil
}

// ndjsonTransport implements ControlTransport over any stream io.ReadWriteCloser
// (Unix sockets, TCP connections, SSH stdio bridges, net.Pipe).
type ndjsonTransport struct {
	rwc     io.ReadWriteCloser
	r       *bufio.Reader
	writeMu sync.Mutex
	readMu  sync.Mutex
	closeMu sync.Once
	closed  bool
}

// NewNDJSONTransport wraps an io.ReadWriteCloser as a newline-delimited JSON
// ControlTransport.
func NewNDJSONTransport(rwc io.ReadWriteCloser) ControlTransport {
	return &ndjsonTransport{
		rwc: rwc,
		r:   bufio.NewReaderSize(rwc, 64*1024),
	}
}

func (t *ndjsonTransport) SendMessage(ctx context.Context, msg *protocol.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.closed {
		return ErrClientClosed
	}
	return protocol.WriteMessage(t.rwc, msg)
}

func (t *ndjsonTransport) RecvMessage(ctx context.Context) (*protocol.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.readMu.Lock()
	defer t.readMu.Unlock()
	return protocol.ReadMessage(t.r)
}

func (t *ndjsonTransport) Close() error {
	var err error
	t.closeMu.Do(func() {
		t.writeMu.Lock()
		t.closed = true
		t.writeMu.Unlock()
		err = t.rwc.Close()
	})
	return err
}

// framedDataConn implements DataConn over a raw byte stream using
// protocol.WriteFrame and protocol.ReadFrame.
type framedDataConn struct {
	rwc       io.ReadWriteCloser
	r         *bufio.Reader
	writeMu   sync.Mutex
	readMu    sync.Mutex
	closeOnce sync.Once
}

// NewFramedDataConn wraps an io.ReadWriteCloser as a binary framed DataConn.
func NewFramedDataConn(rwc io.ReadWriteCloser) DataConn {
	return &framedDataConn{
		rwc: rwc,
		r:   bufio.NewReaderSize(rwc, 64*1024),
	}
}

func (d *framedDataConn) WriteFrame(typ byte, payload []byte) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	return protocol.WriteFrame(d.rwc, typ, payload)
}

func (d *framedDataConn) ReadFrame() (byte, []byte, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	return protocol.ReadFrame(d.r)
}

func (d *framedDataConn) ReadFrameInto(dst []byte) (byte, []byte, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	return protocol.ReadFrameInto(d.r, dst)
}

func (d *framedDataConn) Close() error {
	var err error
	d.closeOnce.Do(func() {
		err = d.rwc.Close()
	})
	return err
}

// wsControlTransport implements ControlTransport using WebSocket text frames.
type wsControlTransport struct {
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	writeMu   sync.Mutex
	readMu    sync.Mutex
	closeOnce sync.Once
}

// NewWebSocketControlTransport wraps an open WebSocket connection as a
// ControlTransport carrying JSON-RPC text frames.
func NewWebSocketControlTransport(conn *websocket.Conn) ControlTransport {
	conn.SetReadLimit(protocol.MaxMessageSize)
	ctx, cancel := context.WithCancel(context.Background())
	return &wsControlTransport{
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
	}
}

var wsMsgPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func (t *wsControlTransport) SendMessage(ctx context.Context, msg *protocol.Message) error {
	if msg == nil {
		return errors.New("client: nil message")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	bp := wsMsgPool.Get().(*[]byte)
	raw, err := segjson.Append((*bp)[:0], msg, segjson.EscapeHTML|segjson.SortMapKeys)
	if err != nil {
		if cap(raw) <= 64*1024 {
			*bp = raw[:0]
			wsMsgPool.Put(bp)
		}
		return fmt.Errorf("client: marshal message: %w", err)
	}
	if len(raw) > protocol.MaxMessageSize {
		if cap(raw) <= 64*1024 {
			*bp = raw[:0]
			wsMsgPool.Put(bp)
		}
		return protocol.ErrMessageTooLarge
	}
	t.writeMu.Lock()
	err = t.conn.Write(t.ctx, websocket.MessageText, raw)
	t.writeMu.Unlock()
	if cap(raw) <= 64*1024 {
		*bp = raw[:0]
		wsMsgPool.Put(bp)
	}
	return err
}

func (t *wsControlTransport) RecvMessage(ctx context.Context) (*protocol.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.readMu.Lock()
	defer t.readMu.Unlock()

	for {
		typ, data, err := t.conn.Read(t.ctx)
		if err != nil {
			if isWSNormalClose(err) {
				return nil, io.EOF
			}
			return nil, err
		}
		if typ != websocket.MessageText {
			continue
		}
		data = bytes.TrimSpace(data)
		if len(data) == 0 {
			continue
		}
		var msg protocol.Message
		if err := segjson.Unmarshal(data, &msg); err != nil {
			return nil, fmt.Errorf("client: unmarshal websocket message: %w", err)
		}
		return &msg, nil
	}
}

func (t *wsControlTransport) Close() error {
	var err error
	t.closeOnce.Do(func() {
		t.cancel()
		err = t.conn.Close(websocket.StatusNormalClosure, "")
		if errors.Is(err, net.ErrClosed) || isWSNormalClose(err) {
			err = nil
		}
	})
	return err
}

// wsDataConn implements DataConn over WebSocket binary frames.
// Each WriteFrame writes a single WebSocket MessageBinary containing the full
// 5-byte protocol header + payload. ReadFrame reassembles across WebSocket
// binary frames so servers using either per-frame writes or websocket.NetConn
// interoperate seamlessly.
type wsDataConn struct {
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	reader    *wsBinaryStreamReader
	writeMu   sync.Mutex
	writeBuf  []byte
	readMu    sync.Mutex
	closeOnce sync.Once
}

// NewWebSocketDataConn wraps an open WebSocket connection as a binary framed DataConn.
func NewWebSocketDataConn(conn *websocket.Conn) DataConn {
	conn.SetReadLimit(protocol.MaxFrameSize + protocol.FrameHeaderSize)
	ctx, cancel := context.WithCancel(context.Background())
	return &wsDataConn{
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
		reader: &wsBinaryStreamReader{conn: conn, ctx: ctx},
	}
}

func (d *wsDataConn) WriteFrame(typ byte, payload []byte) error {
	if len(payload) > protocol.MaxFrameSize {
		return protocol.ErrFrameTooLarge
	}
	need := protocol.FrameHeaderSize + len(payload)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if cap(d.writeBuf) < need {
		d.writeBuf = make([]byte, need)
	}
	frame := d.writeBuf[:need]
	frame[0] = typ
	binary.BigEndian.PutUint32(frame[1:protocol.FrameHeaderSize], uint32(len(payload)))
	copy(frame[protocol.FrameHeaderSize:], payload)

	err := d.conn.Write(d.ctx, websocket.MessageBinary, frame)
	if cap(d.writeBuf) > 64*1024 {
		d.writeBuf = nil
	}
	return err
}

func (d *wsDataConn) ReadFrame() (byte, []byte, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	// Zero-copy fast path: each WriteFrame sends a single binary WS message containing
	// the full [5-byte header][payload] frame.
	if d.reader.offset >= len(d.reader.buf) {
		for {
			typ, data, err := d.conn.Read(d.ctx)
			if err != nil {
				if isWSNormalClose(err) {
					return 0, nil, io.EOF
				}
				return 0, nil, err
			}
			if typ != websocket.MessageBinary || len(data) == 0 {
				continue
			}
			if len(data) >= protocol.FrameHeaderSize {
				frameTyp := data[0]
				length := binary.BigEndian.Uint32(data[1:protocol.FrameHeaderSize])
				if length > protocol.MaxFrameSize {
					return 0, nil, protocol.ErrFrameTooLarge
				}
				if len(data) == protocol.FrameHeaderSize+int(length) {
					if length == 0 {
						return frameTyp, nil, nil
					}
					return frameTyp, data[protocol.FrameHeaderSize:], nil
				}
			}
			d.reader.buf = data
			d.reader.offset = 0
			break
		}
	}
	return protocol.ReadFrame(d.reader)
}

func (d *wsDataConn) ReadFrameInto(dst []byte) (byte, []byte, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	if d.reader.offset >= len(d.reader.buf) {
		for {
			typ, data, err := d.conn.Read(d.ctx)
			if err != nil {
				if isWSNormalClose(err) {
					return 0, nil, io.EOF
				}
				return 0, nil, err
			}
			if typ != websocket.MessageBinary || len(data) == 0 {
				continue
			}
			if len(data) >= protocol.FrameHeaderSize {
				frameTyp := data[0]
				length := binary.BigEndian.Uint32(data[1:protocol.FrameHeaderSize])
				if length > protocol.MaxFrameSize {
					return 0, nil, protocol.ErrFrameTooLarge
				}
				if len(data) == protocol.FrameHeaderSize+int(length) {
					if length == 0 {
						return frameTyp, nil, nil
					}
					payload := data[protocol.FrameHeaderSize:]
					if int(length) <= len(dst) {
						copy(dst[:length], payload)
						return frameTyp, dst[:length], nil
					}
					return frameTyp, payload, nil
				}
			}
			d.reader.buf = data
			d.reader.offset = 0
			break
		}
	}
	return protocol.ReadFrameInto(d.reader, dst)
}

func (d *wsDataConn) Close() error {
	var err error
	d.closeOnce.Do(func() {
		d.cancel()
		err = d.conn.Close(websocket.StatusNormalClosure, "")
		if errors.Is(err, net.ErrClosed) || isWSNormalClose(err) {
			err = nil
		}
	})
	return err
}

type wsBinaryStreamReader struct {
	conn   *websocket.Conn
	ctx    context.Context
	buf    []byte
	offset int
}

func (r *wsBinaryStreamReader) Read(p []byte) (int, error) {
	for r.offset >= len(r.buf) {
		typ, data, err := r.conn.Read(r.ctx)
		if err != nil {
			if isWSNormalClose(err) {
				return 0, io.EOF
			}
			return 0, err
		}
		if typ != websocket.MessageBinary || len(data) == 0 {
			continue
		}
		r.buf = data
		r.offset = 0
	}
	n := copy(p, r.buf[r.offset:])
	r.offset += n
	if r.offset >= len(r.buf) {
		r.buf = nil
		r.offset = 0
	}
	return n, nil
}

func isWSNormalClose(err error) bool {
	status := websocket.CloseStatus(err)
	return status == websocket.StatusNormalClosure || status == websocket.StatusGoingAway
}

// withoutQuery is a URL for error messages: the query may hold a token.
func withoutQuery(rawURL string) string {
	base, _, _ := strings.Cut(rawURL, "?")
	return base
}

// wsRPCURL normalizes a base ws:// or wss:// URL to the control RPC endpoint.
func wsRPCURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(p, WSPathRPC) {
		p += WSPathRPC
	}
	u.Path = p
	return u.String(), nil
}

// wsDataURL derives the binary data WebSocket endpoint URL for a given ticket and protocol.
func wsDataURL(rawURL, ticket, proto string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(p, WSPathRPC) {
		p = strings.TrimSuffix(p, WSPathRPC) + WSPathData
	} else if !strings.HasSuffix(p, WSPathData) {
		p += WSPathData
	}
	u.Path = p
	q := u.Query()
	q.Set("ticket", ticket)
	if proto != "" {
		q.Set("protocol", proto)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
