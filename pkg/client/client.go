package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

var respChanPool = sync.Pool{
	New: func() any {
		return make(chan *protocol.Message, 1)
	},
}

type reqScratch struct {
	msg       protocol.Message
	paramsBuf []byte
}

var reqScratchPool = sync.Pool{
	New: func() any {
		return &reqScratch{
			paramsBuf: make([]byte, 0, 256),
		}
	},
}

// Weft JSON-RPC method names shared between pkg/client and pkg/server.
const (
	MethodWhoAmI        = "whoami"
	MethodServerStatus  = "server.status"
	MethodServerPorts   = "server.ports"
	MethodServerVersion = "server.version"
	MethodServerStop    = "server.stop"
	MethodConfigReload  = "config.reload"

	MethodBootstrap      = "bootstrap"
	MethodSessionList    = "session.list"
	MethodSessionCreate  = "session.create"
	MethodSessionDestroy = "session.destroy"
	MethodSessionView    = "session.view"
	MethodSessionAttach  = "session.attach"
	MethodSessionAttachA = "session.attach_all"
	MethodSessionDetach  = "session.detach"
	MethodSessionRename  = "session.rename"
	MethodSessionMove    = "session.move"

	MethodWindowNew       = "window.new"
	MethodWindowClose     = "window.close"
	MethodWindowFocus     = "window.focus"
	MethodWindowFocusNext = "window.focus_next"
	MethodWindowFocusPrev = "window.focus_prev"
	MethodWindowRename    = "window.rename"
	MethodWindowMove      = "window.move"
	MethodWindowTransfer  = "window.transfer"

	MethodSplitNew           = "split.new"
	MethodSplitBalance       = "split.balance"
	MethodBlockNew           = "block.new"
	MethodBlockClose         = "block.close"
	MethodBlockFocus         = "block.focus"
	MethodPaneFocusDirection = "pane.focus_direction"
	MethodPaneFocusNext      = "pane.focus_next"
	MethodPaneFocusPrev      = "pane.focus_prev"
	MethodPaneResize         = "pane.resize"
	MethodBlockZoom          = "block.zoom"
	MethodBlockSwap          = "block.swap"
	MethodBlockMove          = "block.move"
	MethodBlockDetach        = "block.detach"
	MethodBlockFloat         = "block.float"
	MethodBlockRename        = "block.rename"
	MethodBlockDescribe      = "block.describe"
	MethodBlockList          = "block.list"
	MethodBlockTypes         = "block.types"

	MethodLayerNew      = "layer.new"
	MethodLayerResize   = "layer.resize"
	MethodLayerRaise    = "layer.raise"
	MethodLayerLower    = "layer.lower"
	MethodLayerSetState = "layer.set_state"
	MethodLayerClose    = "layer.close"

	MethodTerminalWrite         = "terminal.write"
	MethodTerminalSendKey       = "terminal.send_key"
	MethodTerminalFormat        = "terminal.format"
	MethodTerminalClear         = "terminal.clear"
	MethodTerminalReset         = "terminal.reset"
	MethodTerminalResize        = "terminal.resize"
	MethodTerminalSize          = "terminal.size"
	MethodTerminalModes         = "terminal.modes"
	MethodTerminalPwd           = "terminal.pwd"
	MethodTerminalTitle         = "terminal.title"
	MethodTerminalPorts         = "terminal.ports"
	MethodTerminalProcess       = "terminal.process"
	MethodTerminalProgramStatus = "terminal.program_status"
	MethodTerminalResumeRecords = "terminal.resume_records"

	MethodClientList     = "client.list"
	MethodClientInspect  = "client.inspect"
	MethodClientSetLabel = "client.set_label"
	MethodClientAction   = "client.action"
	MethodClientPerform  = "client.perform"
	MethodClientReply    = "client.reply"
	MethodClientKeymap   = "client.keymap"

	MethodUndoClose           = "history.undo_close"
	MethodFocusHistoryReverse = "history.focus_reverse"

	MethodHostList   = "host.list"
	MethodHostPut    = "host.put"
	MethodHostRemove = "host.remove"

	MethodDataConnect = "data.connect"
	MethodAPIList     = "api.list"
	MethodAPIDescribe = "api.describe"
)

// DialOptions configures how Client connects to a Weft server.
type DialOptions struct {
	// ClientInfo identifies this client to the server.
	ClientInfo protocol.ClientInfo
	// Timeout bounds dialing and, when non-zero, serves as the default per-RPC
	// timeout when a caller passes a context without a deadline.
	Timeout time.Duration
	// Token is an optional bearer authentication token for remote TCP/WS servers.
	Token string
	// OnClientPerform optionally handles incoming server-dispatched client actions.
	OnClientPerform func(req ClientPerformRequest) (any, error)
	// DataDialer optionally overrides how binary data streams are opened.
	// Dial populates this automatically for Unix, TCP, WebSocket, and SSH.
	DataDialer func(ctx context.Context, ticket, proto string) (DataConn, error)
}

// ClientPerformRequest represents an incoming action dispatched by the server
// to this client (via reverse RPC request or client.perform event).
type ClientPerformRequest struct {
	RequestID string         `json:"request_id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Action    string         `json:"action"`
	Args      map[string]any `json:"args,omitempty"`
}

// Client is a concurrency-safe, multi-transport JSON-RPC and data stream client
// for the Weft server daemon.
type Client struct {
	transport  ControlTransport
	dataDialer func(ctx context.Context, ticket, proto string) (DataConn, error)
	opts       DialOptions
	addr       string

	ctx    context.Context
	cancel context.CancelFunc

	reqSeq atomic.Uint64
	subSeq atomic.Uint64

	mu       sync.Mutex
	pending  map[string]chan *protocol.Message
	closed   chan struct{}
	closeErr error
	isClosed bool

	subMu       sync.Mutex
	subscribers map[uint64]chan protocol.Event

	cbMu            sync.RWMutex
	onClientPerform func(req ClientPerformRequest) (any, error)

	closeOnce sync.Once
	readDone  chan struct{}
}

// Dial connects to a Weft server at addr using the appropriate transport
// (unix://, /path, tcp://, host:port, ws://, wss://, ssh://).
// If addr is empty on native platforms, DefaultSocketPath() is used.
func Dial(ctx context.Context, addr string, opts DialOptions) (*Client, error) {
	dialCtx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			dialCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
			defer cancel()
		}
	}

	transport, dataDialer, resolvedAddr, err := dialTransport(dialCtx, addr, opts)
	if err != nil {
		return nil, err
	}
	if opts.DataDialer == nil {
		opts.DataDialer = dataDialer
	}
	c := NewFromTransport(transport, opts)
	c.addr = resolvedAddr
	// TCP has no headers to carry the token, so the first request does.
	if parsed, err := ParseAddress(resolvedAddr); err == nil && parsed.Scheme == SchemeTCP && opts.Token != "" {
		if _, err := c.RawCall(dialCtx, MethodWhoAmI, "", map[string]any{"token": opts.Token}); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("client: authenticate to %s: %w", resolvedAddr, err)
		}
	}
	return c, nil
}

// NewFromTransport constructs a Client over an existing ControlTransport and
// starts the background demultiplexing read loop.
func NewFromTransport(t ControlTransport, opts DialOptions) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		transport:       t,
		dataDialer:      opts.DataDialer,
		opts:            opts,
		ctx:             ctx,
		cancel:          cancel,
		pending:         make(map[string]chan *protocol.Message),
		closed:          make(chan struct{}),
		subscribers:     make(map[uint64]chan protocol.Event),
		onClientPerform: opts.OnClientPerform,
		readDone:        make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Addr returns the resolved server address this client connected to, if dialed.
func (c *Client) Addr() string {
	return c.addr
}

// SetOnClientPerform sets or replaces the handler invoked when the server
// dispatches a client.perform action to this client.
func (c *Client) SetOnClientPerform(fn func(req ClientPerformRequest) (any, error)) {
	c.cbMu.Lock()
	c.onClientPerform = fn
	c.cbMu.Unlock()
}

// Done returns a channel that is closed when the client connection ends.
func (c *Client) Done() <-chan struct{} {
	return c.closed
}

// Err returns the terminal error after the client connection has closed, or nil
// while open.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeErr
}

// Close closes the underlying transport, wakes all pending RPC callers, and
// closes all active event subscription channels.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.cancel()
		err = c.transport.Close()
		c.finish(ErrClientClosed)
		<-c.readDone
	})
	return err
}

func (c *Client) finish(err error) {
	if err == nil {
		err = ErrClientClosed
	}

	c.mu.Lock()
	if !c.isClosed {
		c.isClosed = true
		c.closeErr = err
		for id, ch := range c.pending {
			delete(c.pending, id)
			close(ch)
		}
		close(c.closed)
	}
	c.mu.Unlock()

	c.subMu.Lock()
	for id, ch := range c.subscribers {
		delete(c.subscribers, id)
		close(ch)
	}
	c.subMu.Unlock()
}

func (c *Client) closedError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closeErr != nil {
		return c.closeErr
	}
	return ErrClientClosed
}

// SubscribeEvents returns a channel receiving server-pushed protocol.Event
// notifications and an idempotent unsubscribe function. Slow subscribers drop
// events rather than blocking RPC responses.
func (c *Client) SubscribeEvents() (<-chan protocol.Event, func()) {
	ch := make(chan protocol.Event, 64)

	c.mu.Lock()
	alreadyClosed := c.isClosed
	c.mu.Unlock()
	if alreadyClosed {
		close(ch)
		return ch, func() {}
	}

	id := c.subSeq.Add(1)
	c.subMu.Lock()
	// Re-check closed state under lock so we never register after finish().
	c.mu.Lock()
	alreadyClosed = c.isClosed
	c.mu.Unlock()
	if alreadyClosed {
		c.subMu.Unlock()
		close(ch)
		return ch, func() {}
	}
	c.subscribers[id] = ch
	c.subMu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			c.subMu.Lock()
			if subCh, ok := c.subscribers[id]; ok {
				delete(c.subscribers, id)
				close(subCh)
			}
			c.subMu.Unlock()
		})
	}
	return ch, unsub
}

func (c *Client) readLoop() {
	defer close(c.readDone)
	for {
		msg, err := c.transport.RecvMessage(c.ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.finish(ErrClientClosed)
			} else {
				c.finish(err)
			}
			return
		}
		if msg == nil {
			continue
		}

		switch msg.Type {
		case protocol.MessageTypeResponse:
			c.mu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}

		case protocol.MessageTypeEvent:
			if msg.Event != nil {
				c.broadcastEvent(*msg.Event)
				if msg.Event.Type == MethodClientPerform {
					c.handleClientPerformEvent(*msg.Event)
				}
			}

		case protocol.MessageTypeRequest:
			if msg.Method == MethodClientPerform {
				c.handleClientPerformRequest(msg)
			}
		}
	}
}

func (c *Client) broadcastEvent(ev protocol.Event) {
	c.subMu.Lock()
	for _, ch := range c.subscribers {
		select {
		case ch <- ev:
		default:
			// Drop for slow subscriber to keep control loop non-blocking.
		}
	}
	c.subMu.Unlock()
}

func (c *Client) handleClientPerformEvent(ev protocol.Event) {
	c.cbMu.RLock()
	fn := c.onClientPerform
	c.cbMu.RUnlock()
	if fn == nil {
		return
	}
	var req ClientPerformRequest
	if len(ev.Data) > 0 {
		_ = segjson.Unmarshal(ev.Data, &req)
	}
	if req.SessionID == "" {
		req.SessionID = ev.SessionID
	}
	go func() {
		res, err := fn(req)
		if req.RequestID != "" {
			_ = c.ClientReply(c.ctx, req.RequestID, res, err)
		}
	}()
}

func (c *Client) handleClientPerformRequest(msg *protocol.Message) {
	c.cbMu.RLock()
	fn := c.onClientPerform
	c.cbMu.RUnlock()

	var req ClientPerformRequest
	if len(msg.Params) > 0 {
		_ = segjson.Unmarshal(msg.Params, &req)
	}
	if req.RequestID == "" {
		req.RequestID = msg.ID
	}
	if req.SessionID == "" {
		req.SessionID = msg.SessionID
	}

	go func() {
		var resp *protocol.Message
		if fn == nil {
			resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeUnsupported, "client has no perform handler", nil))
		} else {
			res, err := fn(req)
			if err != nil {
				var rpcErr *protocol.RPCError
				if errors.As(err, &rpcErr) {
					resp = protocol.NewErrorResponse(msg.ID, rpcErr)
				} else {
					resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil))
				}
			} else {
				var buildErr error
				resp, buildErr = protocol.NewResponse(msg.ID, res)
				if buildErr != nil {
					resp = protocol.NewErrorResponse(msg.ID, protocol.NewRPCError(protocol.ErrCodeInternal, buildErr.Error(), nil))
				}
			}
		}
		_ = c.transport.SendMessage(c.ctx, resp)
	}()
}

// RawCall invokes any Weft RPC method and returns its raw JSON result payload.
// If the server returns a structured protocol error, the returned error is a
// *protocol.RPCError.
func (c *Client) RawCall(ctx context.Context, method, sessionID string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.opts.Timeout > 0 {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, c.opts.Timeout)
			defer cancel()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var idBuf [24]byte
	id := string(strconv.AppendUint(append(idBuf[:0], "req-"...), c.reqSeq.Add(1), 10))

	var req *protocol.Message
	var scratch *reqScratch
	switch c.transport.(type) {
	case *ndjsonTransport, *wsControlTransport:
		scratch = reqScratchPool.Get().(*reqScratch)
		scratch.msg = protocol.Message{
			Type:      protocol.MessageTypeRequest,
			ID:        id,
			Method:    method,
			SessionID: sessionID,
		}
		if params != nil {
			buf, err := segjson.Append(scratch.paramsBuf[:0], params, segjson.EscapeHTML|segjson.SortMapKeys)
			if err != nil {
				if cap(buf) <= 64*1024 {
					scratch.paramsBuf = buf[:0]
					reqScratchPool.Put(scratch)
				}
				return nil, fmt.Errorf("marshal request params: %w", err)
			}
			scratch.paramsBuf = buf
			scratch.msg.Params = buf
		}
		req = &scratch.msg
	default:
		var err error
		req, err = protocol.NewRequest(id, method, sessionID, params)
		if err != nil {
			return nil, err
		}
	}

	releaseScratch := func() {
		if scratch != nil {
			scratch.msg = protocol.Message{}
			if cap(scratch.paramsBuf) <= 64*1024 {
				scratch.paramsBuf = scratch.paramsBuf[:0]
				reqScratchPool.Put(scratch)
			}
			scratch = nil
		}
	}

	ch := respChanPool.Get().(chan *protocol.Message)
	c.mu.Lock()
	if c.isClosed {
		err := c.closeErr
		c.mu.Unlock()
		respChanPool.Put(ch)
		releaseScratch()
		if err == nil {
			err = ErrClientClosed
		}
		return nil, err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	sendErr := c.transport.SendMessage(ctx, req)
	releaseScratch()
	if sendErr != nil {
		c.mu.Lock()
		_, stillPending := c.pending[id]
		if stillPending {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		if stillPending {
			respChanPool.Put(ch)
		}
		return nil, sendErr
	}

	handleResp := func(resp *protocol.Message, ok bool) (json.RawMessage, error) {
		if !ok || resp == nil {
			return nil, c.closedError()
		}
		// readLoop already removed id from c.pending and sent resp; ch is empty and unclosed.
		respChanPool.Put(ch)
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}

	select {
	case resp, ok := <-ch:
		return handleResp(resp, ok)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		// Prefer an already-buffered response when the server closes the stream
		// immediately after replying (e.g. shutdown or single-shot RPCs).
		select {
		case resp, ok := <-ch:
			return handleResp(resp, ok)
		default:
			c.mu.Lock()
			delete(c.pending, id)
			c.mu.Unlock()
			return nil, c.closedError()
		}
	}
}

func callInto[T any](c *Client, ctx context.Context, method, sessionID string, params any) (*T, error) {
	raw, err := c.RawCall(ctx, method, sessionID, params)
	if err != nil {
		return nil, err
	}
	var out T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return &out, nil
	}
	if err := segjson.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("client: decode %s response: %w", method, err)
	}
	return &out, nil
}

// callSlice decodes a JSON array or a wrapper object {"<field>": [...]}.
func callSlice[T any](c *Client, ctx context.Context, method, sessionID string, params any, field string) ([]T, error) {
	raw, err := c.RawCall(ctx, method, sessionID, params)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var out []T
		if err := segjson.Unmarshal(trimmed, &out); err != nil {
			return nil, fmt.Errorf("client: decode %s response: %w", method, err)
		}
		return out, nil
	}
	wrapper := make(map[string]json.RawMessage, 2)
	if err := segjson.Unmarshal(trimmed, &wrapper); err != nil {
		return nil, fmt.Errorf("client: decode %s response: %w", method, err)
	}
	inner, ok := wrapper[field]
	if !ok {
		return nil, nil
	}
	var out []T
	if err := segjson.Unmarshal(inner, &out); err != nil {
		return nil, fmt.Errorf("client: decode %s.%s response: %w", method, field, err)
	}
	return out, nil
}

func callStringField(c *Client, ctx context.Context, method, sessionID string, params any, field string) (string, error) {
	raw, err := c.RawCall(ctx, method, sessionID, params)
	if err != nil {
		return "", err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := segjson.Unmarshal(trimmed, &s); err != nil {
			return "", fmt.Errorf("client: decode %s response: %w", method, err)
		}
		return s, nil
	}
	obj := make(map[string]json.RawMessage, 2)
	if err := segjson.Unmarshal(trimmed, &obj); err != nil {
		return "", fmt.Errorf("client: decode %s response: %w", method, err)
	}
	inner, ok := obj[field]
	if !ok {
		return "", nil
	}
	var s string
	if err := segjson.Unmarshal(inner, &s); err != nil {
		return "", fmt.Errorf("client: decode %s.%s response: %w", method, field, err)
	}
	return s, nil
}

// --- RPC Request / Response Parameter Types ---

// BootstrapParams configures the initial session bootstrap RPC.
type BootstrapParams struct {
	SessionID       string               `json:"session_id,omitempty"`
	Label           string               `json:"label,omitempty"`
	ClientInfo      *protocol.ClientInfo `json:"client_info,omitempty"`
	CreateIfMissing bool                 `json:"create_if_missing,omitempty"`
	Command         []string             `json:"command,omitempty"`
	Dir             string               `json:"dir,omitempty"`
	Env             map[string]string    `json:"env,omitempty"`
	Token           string               `json:"token,omitempty"`
}

// BootstrapResult is returned by Bootstrap.
type BootstrapResult struct {
	ClientID      string                    `json:"client_id"`
	Session       *protocol.SessionView     `json:"session,omitempty"`
	Sessions      []protocol.SessionSummary `json:"sessions,omitempty"`
	Keymap        *protocol.KeymapResponse  `json:"keymap,omitempty"`
	ServerVersion *protocol.ServerVersion   `json:"server_version,omitempty"`
}

// CreateSessionParams configures session.create.
type CreateSessionParams struct {
	Label   string            `json:"label,omitempty"`
	Command []string          `json:"command,omitempty"`
	Dir     string            `json:"dir,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	HostID  string            `json:"host_id,omitempty"`
	Creator string            `json:"creator,omitempty"`
	Cols    int               `json:"cols,omitempty"`
	Rows    int               `json:"rows,omitempty"`
}

// NewWindowParams configures window.new.
type NewWindowParams struct {
	Label   string            `json:"label,omitempty"`
	Command []string          `json:"command,omitempty"`
	Dir     string            `json:"dir,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	HostID  string            `json:"host_id,omitempty"`
	Creator string            `json:"creator,omitempty"`
	Focus   *bool             `json:"focus,omitempty"`
}

// NewSplitParams configures split.new.
type NewSplitParams struct {
	WindowID      string            `json:"window_id,omitempty"`
	TargetBlockID string            `json:"target_block_id,omitempty"`
	Axis          string            `json:"axis,omitempty"`
	Direction     string            `json:"direction,omitempty"`
	Ratio         float64           `json:"ratio,omitempty"`
	Before        bool              `json:"before,omitempty"`
	Label         string            `json:"label,omitempty"`
	Command       []string          `json:"command,omitempty"`
	Dir           string            `json:"dir,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	HostID        string            `json:"host_id,omitempty"`
	Creator       string            `json:"creator,omitempty"`
	Flavor        string            `json:"flavor,omitempty"`
	Args          map[string]any    `json:"args,omitempty"`
	Focus         *bool             `json:"focus,omitempty"`
}

// NewBlockParams configures block.new.
type NewBlockParams struct {
	WindowID      string            `json:"window_id,omitempty"`
	LayerID       string            `json:"layer_id,omitempty"`
	TargetBlockID string            `json:"target_block_id,omitempty"`
	Axis          string            `json:"axis,omitempty"`
	Label         string            `json:"label,omitempty"`
	Creator       string            `json:"creator,omitempty"`
	Flavor        string            `json:"flavor,omitempty"`
	HostID        string            `json:"host_id,omitempty"`
	Command       []string          `json:"command,omitempty"`
	Dir           string            `json:"dir,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Args          map[string]any    `json:"args,omitempty"`
	Cols          int               `json:"cols,omitempty"`
	Rows          int               `json:"rows,omitempty"`
	Focus         *bool             `json:"focus,omitempty"`
}

// ResizePaneParams configures pane.resize.
type ResizePaneParams struct {
	WindowID  string   `json:"window_id,omitempty"`
	BlockID   string   `json:"block_id,omitempty"`
	Direction string   `json:"direction,omitempty"`
	Delta     float64  `json:"delta,omitempty"`
	Ratio     *float64 `json:"ratio,omitempty"`
	Path      *string  `json:"path,omitempty"`
}

// MoveBlockParams configures block.move.
type MoveBlockParams struct {
	BlockID        string `json:"block_id"`
	TargetBlockID  string `json:"target_block_id,omitempty"`
	TargetWindowID string `json:"target_window_id,omitempty"`
	TargetLayerID  string `json:"target_layer_id,omitempty"`
	Direction      string `json:"direction,omitempty"`
	Axis           string `json:"axis,omitempty"`
	Before         bool   `json:"before,omitempty"`
}

// FloatBlockParams configures block.float.
type FloatBlockParams struct {
	BlockID string      `json:"block_id"`
	Bounds  *[4]float64 `json:"bounds,omitempty"`
}

// NewLayerParams configures layer.new.
type NewLayerParams struct {
	WindowID string            `json:"window_id,omitempty"`
	Kind     string            `json:"kind,omitempty"`
	Bounds   *[4]float64       `json:"bounds,omitempty"`
	Label    string            `json:"label,omitempty"`
	Command  []string          `json:"command,omitempty"`
	Dir      string            `json:"dir,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Creator  string            `json:"creator,omitempty"`
}

// TerminalFormatParams configures terminal.format (screen/scrollback capture).
type TerminalFormatParams struct {
	Format     string `json:"format,omitempty"` // "plain", "ansi", "vt", "json"
	Lines      int    `json:"lines,omitempty"`
	Scrollback bool   `json:"scrollback,omitempty"`
	Trim       bool   `json:"trim,omitempty"`
}

// TerminalFormatResult holds formatted terminal output returned by terminal.format.
type TerminalFormatResult struct {
	BlockID string `json:"block_id,omitempty"`
	Format  string `json:"format,omitempty"`
	Content string `json:"content"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	CursorX int    `json:"cursor_x,omitempty"`
	CursorY int    `json:"cursor_y,omitempty"`
}

// --- Server & Config RPCs ---

func (c *Client) WhoAmI(ctx context.Context) (*protocol.WhoAmI, error) {
	return callInto[protocol.WhoAmI](c, ctx, MethodWhoAmI, "", nil)
}

func (c *Client) ServerStatus(ctx context.Context) (*protocol.ServerStatus, error) {
	return callInto[protocol.ServerStatus](c, ctx, MethodServerStatus, "", nil)
}

func (c *Client) ServerVersion(ctx context.Context) (*protocol.ServerVersion, error) {
	return callInto[protocol.ServerVersion](c, ctx, MethodServerVersion, "", nil)
}

func (c *Client) ServerStop(ctx context.Context) error {
	_, err := c.RawCall(ctx, MethodServerStop, "", nil)
	return err
}

func (c *Client) ConfigReload(ctx context.Context) error {
	_, err := c.RawCall(ctx, MethodConfigReload, "", nil)
	return err
}

// --- Session RPCs ---

func (c *Client) Bootstrap(ctx context.Context, params BootstrapParams) (*BootstrapResult, error) {
	if params.ClientInfo == nil && (c.opts.ClientInfo.Name != "" || c.opts.ClientInfo.Platform != "" || c.opts.ClientInfo.Kind != "") {
		info := c.opts.ClientInfo
		params.ClientInfo = &info
	}
	if params.Token == "" && c.opts.Token != "" {
		params.Token = c.opts.Token
	}
	return callInto[BootstrapResult](c, ctx, MethodBootstrap, params.SessionID, params)
}

func (c *Client) ListSessions(ctx context.Context) ([]protocol.SessionSummary, error) {
	return callSlice[protocol.SessionSummary](c, ctx, MethodSessionList, "", nil, "sessions")
}

func (c *Client) CreateSession(ctx context.Context, params CreateSessionParams) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodSessionCreate, "", params)
}

func (c *Client) DestroySession(ctx context.Context, sessionID string) error {
	_, err := c.RawCall(ctx, MethodSessionDestroy, sessionID, map[string]any{"session_id": sessionID})
	return err
}

func (c *Client) ViewSession(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodSessionView, sessionID, map[string]any{"session_id": sessionID})
}

func (c *Client) AttachSession(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	params := map[string]any{"session_id": sessionID}
	if c.opts.ClientInfo.Name != "" || c.opts.ClientInfo.Platform != "" || c.opts.ClientInfo.Kind != "" {
		params["client_info"] = c.opts.ClientInfo
	}
	return callInto[protocol.SessionView](c, ctx, MethodSessionAttach, sessionID, params)
}

func (c *Client) AttachAll(ctx context.Context) ([]protocol.SessionView, error) {
	var params map[string]any
	if c.opts.ClientInfo.Name != "" || c.opts.ClientInfo.Platform != "" || c.opts.ClientInfo.Kind != "" {
		params = map[string]any{"client_info": c.opts.ClientInfo}
	}
	return callSlice[protocol.SessionView](c, ctx, MethodSessionAttachA, "", params, "sessions")
}

func (c *Client) DetachSession(ctx context.Context, sessionID string) error {
	_, err := c.RawCall(ctx, MethodSessionDetach, sessionID, map[string]any{"session_id": sessionID})
	return err
}

func (c *Client) RenameSession(ctx context.Context, sessionID, label string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodSessionRename, sessionID, map[string]any{
		"session_id": sessionID,
		"label":      label,
	})
}

func (c *Client) MoveSession(ctx context.Context, sessionID string, index int) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodSessionMove, sessionID, map[string]any{
		"session_id": sessionID,
		"index":      index,
	})
}

// --- Window RPCs ---

func (c *Client) NewWindow(ctx context.Context, sessionID string, params NewWindowParams) (*protocol.WindowView, error) {
	return callInto[protocol.WindowView](c, ctx, MethodWindowNew, sessionID, params)
}

func (c *Client) CloseWindow(ctx context.Context, sessionID, windowID string) error {
	_, err := c.RawCall(ctx, MethodWindowClose, sessionID, map[string]any{"window_id": windowID})
	return err
}

func (c *Client) FocusWindow(ctx context.Context, sessionID, windowID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowFocus, sessionID, map[string]any{"window_id": windowID})
}

func (c *Client) FocusNextWindow(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowFocusNext, sessionID, nil)
}

func (c *Client) FocusPrevWindow(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowFocusPrev, sessionID, nil)
}

func (c *Client) RenameWindow(ctx context.Context, sessionID, windowID, label string) (*protocol.WindowView, error) {
	return callInto[protocol.WindowView](c, ctx, MethodWindowRename, sessionID, map[string]any{
		"window_id": windowID,
		"label":     label,
	})
}

func (c *Client) MoveWindow(ctx context.Context, sessionID, windowID string, index int) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowMove, sessionID, map[string]any{
		"window_id": windowID,
		"index":     index,
	})
}

func (c *Client) TransferWindow(ctx context.Context, sessionID, windowID, targetSessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowTransfer, sessionID, map[string]any{
		"window_id":         windowID,
		"target_session_id": targetSessionID,
	})
}

// TransferWindowAt places the tab and selects it if requested in one server operation.
func (c *Client) TransferWindowAt(ctx context.Context, sessionID, windowID, targetSessionID string, index int, focus bool) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodWindowTransfer, sessionID, map[string]any{
		"window_id": windowID, "target_session_id": targetSessionID, "index": index, "focus": focus,
	})
}

// --- Split, Pane, Block & Layer RPCs ---

func (c *Client) NewSplit(ctx context.Context, sessionID string, params NewSplitParams) (*protocol.BlockView, error) {
	return callInto[protocol.BlockView](c, ctx, MethodSplitNew, sessionID, params)
}

func (c *Client) NewBlock(ctx context.Context, sessionID string, params NewBlockParams) (*protocol.BlockView, error) {
	return callInto[protocol.BlockView](c, ctx, MethodBlockNew, sessionID, params)
}

func (c *Client) CloseBlock(ctx context.Context, sessionID, blockID string) error {
	_, err := c.RawCall(ctx, MethodBlockClose, sessionID, map[string]any{"block_id": blockID})
	return err
}

func (c *Client) FocusBlock(ctx context.Context, sessionID, blockID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodBlockFocus, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) FocusDirection(ctx context.Context, sessionID, direction string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodPaneFocusDirection, sessionID, map[string]any{"direction": direction})
}

func (c *Client) FocusNextPane(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodPaneFocusNext, sessionID, nil)
}

func (c *Client) FocusPrevPane(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodPaneFocusPrev, sessionID, nil)
}

func (c *Client) ResizePane(ctx context.Context, sessionID string, params ResizePaneParams) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodPaneResize, sessionID, params)
}

func (c *Client) BalanceSplits(ctx context.Context, sessionID, windowID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodSplitBalance, sessionID, map[string]any{"window_id": windowID})
}

func (c *Client) ZoomBlock(ctx context.Context, sessionID, blockID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodBlockZoom, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) SwapBlocks(ctx context.Context, sessionID, firstBlockID, secondBlockID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodBlockSwap, sessionID, map[string]any{
		"first_block_id":  firstBlockID,
		"second_block_id": secondBlockID,
	})
}

func (c *Client) MoveBlock(ctx context.Context, sessionID string, params MoveBlockParams) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodBlockMove, sessionID, params)
}

func (c *Client) DetachBlock(ctx context.Context, sessionID, blockID string) (*protocol.WindowView, error) {
	return callInto[protocol.WindowView](c, ctx, MethodBlockDetach, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) FloatBlock(ctx context.Context, sessionID string, params FloatBlockParams) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodBlockFloat, sessionID, params)
}

func (c *Client) NewLayer(ctx context.Context, sessionID string, params NewLayerParams) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodLayerNew, sessionID, params)
}

func (c *Client) ResizeLayer(ctx context.Context, sessionID, layerID string, bounds [4]float64) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodLayerResize, sessionID, map[string]any{
		"layer_id": layerID,
		"bounds":   bounds,
	})
}

func (c *Client) RaiseLayer(ctx context.Context, sessionID, layerID string) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodLayerRaise, sessionID, map[string]any{"layer_id": layerID})
}

func (c *Client) LowerLayer(ctx context.Context, sessionID, layerID string) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodLayerLower, sessionID, map[string]any{"layer_id": layerID})
}

func (c *Client) SetLayerState(ctx context.Context, sessionID, layerID string, minimized bool) (*protocol.LayerView, error) {
	return callInto[protocol.LayerView](c, ctx, MethodLayerSetState, sessionID, map[string]any{
		"layer_id":  layerID,
		"minimized": minimized,
	})
}

func (c *Client) CloseLayer(ctx context.Context, sessionID, layerID string) error {
	_, err := c.RawCall(ctx, MethodLayerClose, sessionID, map[string]any{"layer_id": layerID})
	return err
}

func (c *Client) RenameBlock(ctx context.Context, sessionID, blockID, label string) (*protocol.BlockView, error) {
	return callInto[protocol.BlockView](c, ctx, MethodBlockRename, sessionID, map[string]any{
		"block_id": blockID,
		"label":    label,
	})
}

func (c *Client) DescribeBlock(ctx context.Context, sessionID, blockID string) (*protocol.BlockView, error) {
	return callInto[protocol.BlockView](c, ctx, MethodBlockDescribe, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) ListBlocks(ctx context.Context, sessionID string) ([]protocol.BlockView, error) {
	return callSlice[protocol.BlockView](c, ctx, MethodBlockList, sessionID, nil, "blocks")
}

func (c *Client) BlockTypes(ctx context.Context) ([]protocol.BlockCreatorInfo, error) {
	return callSlice[protocol.BlockCreatorInfo](c, ctx, MethodBlockTypes, "", nil, "types")
}

// --- Terminal RPCs ---

func (c *Client) TerminalWrite(ctx context.Context, sessionID, blockID string, data []byte) error {
	params := map[string]any{"block_id": blockID}
	if utf8.Valid(data) {
		params["data"] = string(data)
	} else {
		params["data"] = base64.StdEncoding.EncodeToString(data)
		params["base64"] = true
	}
	_, err := c.RawCall(ctx, MethodTerminalWrite, sessionID, params)
	return err
}

func (c *Client) TerminalSendKey(ctx context.Context, sessionID, blockID, key string) error {
	_, err := c.RawCall(ctx, MethodTerminalSendKey, sessionID, map[string]any{
		"block_id": blockID,
		"key":      key,
	})
	return err
}

func (c *Client) TerminalFormat(ctx context.Context, sessionID, blockID string, params TerminalFormatParams) (*TerminalFormatResult, error) {
	payload := map[string]any{"block_id": blockID}
	if params.Format != "" {
		payload["format"] = params.Format
	}
	if params.Lines > 0 {
		payload["lines"] = params.Lines
	}
	if params.Scrollback {
		payload["scrollback"] = true
	}
	if params.Trim {
		payload["trim"] = true
	}
	return callInto[TerminalFormatResult](c, ctx, MethodTerminalFormat, sessionID, payload)
}

func (c *Client) TerminalClear(ctx context.Context, sessionID, blockID string) error {
	_, err := c.RawCall(ctx, MethodTerminalClear, sessionID, map[string]any{"block_id": blockID})
	return err
}

func (c *Client) TerminalReset(ctx context.Context, sessionID, blockID string) error {
	_, err := c.RawCall(ctx, MethodTerminalReset, sessionID, map[string]any{"block_id": blockID})
	return err
}

func (c *Client) TerminalResize(ctx context.Context, sessionID, blockID string, cols, rows, cellW, cellH int) error {
	params := map[string]any{
		"block_id": blockID,
		"cols":     cols,
		"rows":     rows,
	}
	if cellW > 0 {
		params["cell_w"] = cellW
	}
	if cellH > 0 {
		params["cell_h"] = cellH
	}
	_, err := c.RawCall(ctx, MethodTerminalResize, sessionID, params)
	return err
}

func (c *Client) TerminalSize(ctx context.Context, sessionID, blockID string) (*protocol.ResizePayload, error) {
	return callInto[protocol.ResizePayload](c, ctx, MethodTerminalSize, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) TerminalModes(ctx context.Context, sessionID, blockID string) (*protocol.TerminalModes, error) {
	return callInto[protocol.TerminalModes](c, ctx, MethodTerminalModes, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) TerminalPwd(ctx context.Context, sessionID, blockID string) (string, error) {
	return callStringField(c, ctx, MethodTerminalPwd, sessionID, map[string]any{"block_id": blockID}, "pwd")
}

func (c *Client) TerminalTitle(ctx context.Context, sessionID, blockID string) (string, error) {
	return callStringField(c, ctx, MethodTerminalTitle, sessionID, map[string]any{"block_id": blockID}, "title")
}

func (c *Client) ServerPorts(ctx context.Context, sessionID string) ([]protocol.PortInfo, error) {
	return callSlice[protocol.PortInfo](c, ctx, MethodServerPorts, sessionID, nil, "ports")
}

func (c *Client) TerminalPorts(ctx context.Context, sessionID, blockID string) ([]protocol.PortInfo, error) {
	return callSlice[protocol.PortInfo](c, ctx, MethodTerminalPorts, sessionID, map[string]any{"block_id": blockID}, "ports")
}

func (c *Client) TerminalProcess(ctx context.Context, sessionID, blockID string) ([]protocol.ProcessInfo, error) {
	return callSlice[protocol.ProcessInfo](c, ctx, MethodTerminalProcess, sessionID, map[string]any{"block_id": blockID}, "processes")
}

func (c *Client) TerminalProgramStatus(ctx context.Context, sessionID, blockID string) (*protocol.ProgramStatus, error) {
	return callInto[protocol.ProgramStatus](c, ctx, MethodTerminalProgramStatus, sessionID, map[string]any{"block_id": blockID})
}

func (c *Client) TerminalResumeRecords(ctx context.Context, sessionID, blockID string) ([]protocol.ResumeRecord, error) {
	return callSlice[protocol.ResumeRecord](c, ctx, MethodTerminalResumeRecords, sessionID, map[string]any{"block_id": blockID}, "records")
}

// --- Client & History RPCs ---

func (c *Client) ListClients(ctx context.Context) ([]protocol.ClientRecord, error) {
	return callSlice[protocol.ClientRecord](c, ctx, MethodClientList, "", nil, "clients")
}

func (c *Client) InspectClient(ctx context.Context, clientID string) (*protocol.ClientRecord, error) {
	return callInto[protocol.ClientRecord](c, ctx, MethodClientInspect, "", map[string]any{"client_id": clientID})
}

func (c *Client) SetClientLabel(ctx context.Context, clientID, label string) (*protocol.ClientRecord, error) {
	return callInto[protocol.ClientRecord](c, ctx, MethodClientSetLabel, "", map[string]any{
		"client_id": clientID,
		"label":     label,
	})
}

func (c *Client) ClientAction(ctx context.Context, sessionID, action string, args map[string]any) (json.RawMessage, error) {
	params := map[string]any{"action": action}
	if args != nil {
		params["args"] = args
	}
	return c.RawCall(ctx, MethodClientAction, sessionID, params)
}

func (c *Client) ClientPerform(ctx context.Context, clientID, sessionID, action string, args map[string]any) (json.RawMessage, error) {
	params := map[string]any{
		"client_id": clientID,
		"action":    action,
	}
	if args != nil {
		params["args"] = args
	}
	return c.RawCall(ctx, MethodClientPerform, sessionID, params)
}

// ClientReply sends the result or error of an incoming client.perform request
// back to the server.
func (c *Client) ClientReply(ctx context.Context, requestID string, result any, replyErr error) error {
	params := map[string]any{
		"request_id": requestID,
	}
	if replyErr != nil {
		var rpcErr *protocol.RPCError
		if errors.As(replyErr, &rpcErr) {
			params["error"] = rpcErr
		} else {
			params["error"] = protocol.NewRPCError(protocol.ErrCodeInternal, replyErr.Error(), nil)
		}
	} else if result != nil {
		params["result"] = result
	}
	_, err := c.RawCall(ctx, MethodClientReply, "", params)
	return err
}

func (c *Client) ClientKeymap(ctx context.Context, sessionID string) (*protocol.KeymapResponse, error) {
	return callInto[protocol.KeymapResponse](c, ctx, MethodClientKeymap, sessionID, nil)
}

func (c *Client) UndoClose(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodUndoClose, sessionID, nil)
}

func (c *Client) FocusHistoryReverse(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return callInto[protocol.SessionView](c, ctx, MethodFocusHistoryReverse, sessionID, nil)
}

// --- Host RPCs ---

func (c *Client) ListHosts(ctx context.Context) ([]protocol.HostConfig, error) {
	return callSlice[protocol.HostConfig](c, ctx, MethodHostList, "", nil, "hosts")
}

func (c *Client) PutHost(ctx context.Context, host protocol.HostConfig) (*protocol.HostConfig, error) {
	return callInto[protocol.HostConfig](c, ctx, MethodHostPut, "", host)
}

func (c *Client) RemoveHost(ctx context.Context, hostID string) error {
	_, err := c.RawCall(ctx, MethodHostRemove, "", map[string]any{"host_id": hostID})
	return err
}

// --- Data Streams & API Introspection RPCs ---

// DataConnect requests a one-time stream ticket from the server for blockID and
// stream subprotocol (e.g. protocol.ProtocolTerminalMirrorV1 or protocol.ProtocolDataBytesV1).
func (c *Client) DataConnect(ctx context.Context, blockID, proto string) (string, error) {
	return callStringField(c, ctx, MethodDataConnect, "", map[string]any{
		"block_id": blockID,
		"protocol": proto,
	}, "ticket")
}

func (c *Client) APIList(ctx context.Context) ([]protocol.MethodDoc, error) {
	return callSlice[protocol.MethodDoc](c, ctx, MethodAPIList, "", nil, "methods")
}

func (c *Client) APIDescribe(ctx context.Context, method string) (*protocol.MethodDoc, error) {
	return callInto[protocol.MethodDoc](c, ctx, MethodAPIDescribe, "", map[string]any{"method": method})
}

func (c *Client) openDataConn(ctx context.Context, ticket, proto string) (DataConn, error) {
	if c.dataDialer == nil {
		return nil, errors.New("client: no data stream dialer configured")
	}
	dialCtx := ctx
	if c.opts.Timeout > 0 {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			dialCtx, cancel = context.WithTimeout(ctx, c.opts.Timeout)
			defer cancel()
		}
	}
	return c.dataDialer(dialCtx, ticket, proto)
}
