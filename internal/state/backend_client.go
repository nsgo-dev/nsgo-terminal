package state

import (
	"context"
	"io"
	"runtime"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/base/terminal"
	segjson "github.com/segmentio/encoding/json"
)

// ClientBackend connects to a remote or daemon Weft server via pkg/client + MirrorConn.
type ClientBackend struct {
	addr     string
	cli      *client.Client
	clientID string
}

// DialClientBackend dials addr (unix://, tcp://, ws://, wss://, ssh://) and returns a live ClientBackend.
func DialClientBackend(ctx context.Context, addr, token string) (*ClientBackend, error) {
	cli, err := client.Dial(ctx, addr, client.DialOptions{
		Timeout: 5 * time.Second,
		Token:   token,
		ClientInfo: protocol.ClientInfo{
			Name:     "Weft",
			Version:  "1.0.0",
			Platform: runtime.GOOS + "/" + runtime.GOARCH,
			Kind:     "gui",
		},
	})
	if err != nil {
		return nil, err
	}
	// Over TCP the server refuses a missing token only at the first request.
	me, err := cli.WhoAmI(ctx)
	if err != nil {
		_ = cli.Close()
		return nil, err
	}
	return &ClientBackend{addr: cli.Addr(), cli: cli, clientID: me.ClientID}, nil
}

func (b *ClientBackend) ClientID() string { return b.clientID }

func (b *ClientBackend) Kind() string    { return "remote" }
func (b *ClientBackend) Address() string { return b.addr }

func (b *ClientBackend) Connected() bool {
	if b.cli == nil {
		return false
	}
	select {
	case <-b.cli.Done():
		return false
	default:
		return true
	}
}

func (b *ClientBackend) Close() error {
	if b.cli != nil {
		return b.cli.Close()
	}
	return nil
}

func (b *ClientBackend) Client() *client.Client { return b.cli }

// SetOnClientPerform registers the handler for server-to-client client.perform RPCs
// (used by `weft open` and `weft do -C`).
func (b *ClientBackend) SetOnClientPerform(fn func(req client.ClientPerformRequest) (any, error)) {
	if b.cli != nil {
		b.cli.SetOnClientPerform(fn)
	}
}

func (b *ClientBackend) OpenBlockTerminal(ctx context.Context, blockID string, settings Settings, cb BlockCallbacks) (*terminal.Terminal, error) {
	mc, err := b.cli.OpenMirror(ctx, blockID)
	if err != nil {
		return nil, err
	}
	sb := settings.ScrollbackMB
	if sb <= 0 {
		sb = 10
	}
	var (
		termMu sync.Mutex
		term   *terminal.Terminal
		ready  = make(chan struct{})
	)
	mc.SetResizeHandler(func(cols, rows int) {
		<-ready
		termMu.Lock()
		t := term
		termMu.Unlock()
		if t != nil {
			t.Resize(cols, rows)
		}
	})

	var conn io.ReadWriteCloser = mc
	if cb.OnOutput != nil {
		conn = &tapConn{
			inner: mc,
			onOutput: func(p []byte) {
				cb.OnOutput(blockID, p)
			},
		}
	}

	opts := terminal.Options{
		Conn:         conn,
		ResizeByConn: true,
		Scrollback:   sb << 20,
		Cursor:       settings.TerminalCursorStyle(),
		CursorBlink:  settings.CursorBlink,
		OnTitle: func(title string) {
			if cb.OnTitle != nil {
				cb.OnTitle(blockID, title)
			}
			if cb.OnDir != nil {
				termMu.Lock()
				t := term
				termMu.Unlock()
				if t != nil {
					if d := t.Dir(); d != "" {
						cb.OnDir(blockID, d)
					}
				}
			}
		},
		// Omit OnExit for mirrored Conn streams: io.EOF carries no exit code (always 0)
		// and races with the server's authoritative block.exited event containing real exit_code.
		OnSearch: func(s terminal.SearchStatus) {
			if cb.OnSearch != nil {
				cb.OnSearch(blockID, s)
			}
		},
	}
	created, err := terminal.New(opts)
	termMu.Lock()
	term = created
	termMu.Unlock()
	close(ready)
	if err != nil {
		_ = mc.Close()
		return nil, err
	}
	return created, nil
}

func (b *ClientBackend) Bootstrap(ctx context.Context) ([]protocol.SessionView, error) {
	views, err := b.cli.AttachAll(ctx)
	if err == nil && len(views) > 0 {
		return views, nil
	}
	res, err := b.cli.Bootstrap(ctx, client.BootstrapParams{})
	if err == nil && res != nil && res.Session != nil {
		return []protocol.SessionView{*res.Session}, nil
	}
	if err == nil && res != nil && len(res.Sessions) > 0 {
		if v, verr := b.cli.ViewSession(ctx, res.Sessions[0].SessionID); verr == nil && v != nil {
			return []protocol.SessionView{*v}, nil
		}
	}
	// Empty server: create an initial persistent session so GUI and CLI share it immediately.
	created, cerr := b.cli.CreateSession(ctx, client.CreateSessionParams{Label: "Main"})
	if cerr != nil {
		return nil, cerr
	}
	if created != nil {
		return []protocol.SessionView{*created}, nil
	}
	return nil, nil
}

func (b *ClientBackend) SubscribeEvents() (<-chan protocol.Event, func()) {
	return b.cli.SubscribeEvents()
}

func (b *ClientBackend) SyncCreateSession(ctx context.Context, label string) (*protocol.SessionView, error) {
	return b.cli.CreateSession(ctx, client.CreateSessionParams{Label: label})
}

func (b *ClientBackend) SyncDestroySession(ctx context.Context, sessionID string) error {
	return b.cli.DestroySession(ctx, sessionID)
}

func (b *ClientBackend) SyncRenameSession(ctx context.Context, sessionID, label string) error {
	_, err := b.cli.RenameSession(ctx, sessionID, label)
	return err
}

func (b *ClientBackend) SyncNewWindow(ctx context.Context, sessionID, label string) (*protocol.WindowView, error) {
	return b.cli.NewWindow(ctx, sessionID, client.NewWindowParams{Label: label})
}

func (b *ClientBackend) SyncCloseWindow(ctx context.Context, sessionID, windowID string) error {
	return b.cli.CloseWindow(ctx, sessionID, windowID)
}

func (b *ClientBackend) SyncFocusWindow(ctx context.Context, sessionID, windowID string) error {
	_, err := b.cli.FocusWindow(ctx, sessionID, windowID)
	return err
}

func (b *ClientBackend) SyncRenameWindow(ctx context.Context, sessionID, windowID, label string) error {
	_, err := b.cli.RenameWindow(ctx, sessionID, windowID, label)
	return err
}

func (b *ClientBackend) SyncSplit(ctx context.Context, sessionID, blockID, direction string) (*protocol.BlockView, error) {
	return b.cli.NewSplit(ctx, sessionID, client.NewSplitParams{TargetBlockID: blockID, Direction: direction})
}

func (b *ClientBackend) SyncCloseBlock(ctx context.Context, sessionID, blockID string) error {
	return b.cli.CloseBlock(ctx, sessionID, blockID)
}

func (b *ClientBackend) SyncFocusBlock(ctx context.Context, sessionID, blockID string) error {
	_, err := b.cli.FocusBlock(ctx, sessionID, blockID)
	return err
}

func (b *ClientBackend) SyncSwapBlocks(ctx context.Context, sessionID, firstBlockID, secondBlockID string) error {
	_, err := b.cli.SwapBlocks(ctx, sessionID, firstBlockID, secondBlockID)
	return err
}

func (b *ClientBackend) SyncZoomBlock(ctx context.Context, sessionID, blockID string) error {
	_, err := b.cli.ZoomBlock(ctx, sessionID, blockID)
	return err
}

func (b *ClientBackend) SyncResizePane(ctx context.Context, sessionID, blockID, direction string, delta float64) error {
	_, err := b.cli.ResizePane(ctx, sessionID, client.ResizePaneParams{
		BlockID:   blockID,
		Direction: direction,
		Delta:     delta,
	})
	return err
}

func (b *ClientBackend) SyncSetSplitRatio(ctx context.Context, sessionID, windowID, blockID, path string, ratio float64) error {
	r := ratio
	p := path
	_, err := b.cli.ResizePane(ctx, sessionID, client.ResizePaneParams{
		WindowID: windowID,
		BlockID:  blockID,
		Ratio:    &r,
		Path:     &p,
	})
	return err
}

func (b *ClientBackend) SyncClearBlock(ctx context.Context, sessionID, blockID string) error {
	return b.cli.TerminalClear(ctx, sessionID, blockID)
}

func (b *ClientBackend) SyncResetBlock(ctx context.Context, sessionID, blockID string) error {
	return b.cli.TerminalReset(ctx, sessionID, blockID)
}

func (b *ClientBackend) SyncBalance(ctx context.Context, sessionID, windowID string) error {
	_, err := b.cli.BalanceSplits(ctx, sessionID, windowID)
	return err
}

func (b *ClientBackend) SyncMoveWindow(ctx context.Context, sessionID, windowID string, index int) error {
	_, err := b.cli.MoveWindow(ctx, sessionID, windowID, index)
	return err
}

func (b *ClientBackend) SyncUndoClose(ctx context.Context, sessionID string) (*protocol.SessionView, error) {
	return b.cli.UndoClose(ctx, sessionID)
}

func (b *ClientBackend) SyncFloatBlock(ctx context.Context, sessionID, blockID string) (*protocol.LayerView, error) {
	return b.cli.FloatBlock(ctx, sessionID, client.FloatBlockParams{BlockID: blockID})
}

func (b *ClientBackend) SyncNewFloating(ctx context.Context, sessionID, windowID string, bounds *[4]float64) (*protocol.LayerView, error) {
	return b.cli.NewLayer(ctx, sessionID, client.NewLayerParams{WindowID: windowID, Bounds: bounds})
}

func (b *ClientBackend) SyncResizeLayer(ctx context.Context, sessionID, layerID string, bounds [4]float64) error {
	_, err := b.cli.ResizeLayer(ctx, sessionID, layerID, bounds)
	return err
}

func (b *ClientBackend) SyncCloseLayer(ctx context.Context, sessionID, layerID string) error {
	return b.cli.CloseLayer(ctx, sessionID, layerID)
}

func (b *ClientBackend) SyncMinimizeLayer(ctx context.Context, sessionID, layerID string, minimized bool) error {
	_, err := b.cli.SetLayerState(ctx, sessionID, layerID, minimized)
	return err
}

func (b *ClientBackend) SyncAttachAll(ctx context.Context) ([]protocol.SessionView, error) {
	return b.cli.AttachAll(ctx)
}

func (b *ClientBackend) SyncRawCall(ctx context.Context, method, sessionID string, params map[string]any) (any, error) {
	raw, err := b.cli.RawCall(ctx, method, sessionID, params)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var out any
	if err := segjson.Unmarshal(raw, &out); err != nil {
		return string(raw), nil
	}
	return out, nil
}

func (b *ClientBackend) SyncServerPorts(ctx context.Context, sessionID string) ([]protocol.PortInfo, error) {
	return b.cli.ServerPorts(ctx, sessionID)
}

func (b *ClientBackend) SyncListHosts(ctx context.Context) ([]protocol.HostConfig, error) {
	return b.cli.ListHosts(ctx)
}

func (b *ClientBackend) SyncPutHost(ctx context.Context, host protocol.HostConfig) error {
	_, err := b.cli.PutHost(ctx, host)
	return err
}

func (b *ClientBackend) SyncRemoveHost(ctx context.Context, hostID string) error {
	return b.cli.RemoveHost(ctx, hostID)
}

func (b *ClientBackend) PairingOpen(ctx context.Context, ttl time.Duration) (*protocol.PairingSession, error) {
	return b.cli.PairingOpen(ctx, ttl)
}

func (b *ClientBackend) PairingStatus(ctx context.Context) (*protocol.PairingStatus, error) {
	return b.cli.PairingStatus(ctx)
}

func (b *ClientBackend) PairingConfirm(ctx context.Context, requestID string) (*protocol.PairedDevice, error) {
	return b.cli.PairingConfirm(ctx, requestID)
}

func (b *ClientBackend) PairingReject(ctx context.Context, requestID string) error {
	return b.cli.PairingReject(ctx, requestID)
}

func (b *ClientBackend) PairingClose(ctx context.Context) error {
	return b.cli.PairingClose(ctx)
}

func (b *ClientBackend) PairingList(ctx context.Context) ([]protocol.PairedDevice, error) {
	return b.cli.PairingList(ctx)
}

func (b *ClientBackend) PairingRemove(ctx context.Context, deviceID string) error {
	return b.cli.PairingRemove(ctx, deviceID)
}
