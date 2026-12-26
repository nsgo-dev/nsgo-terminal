//go:build js

package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"syscall/js"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// DefaultSocketPath returns an empty string on js/wasm where local Unix sockets
// are unavailable.
func DefaultSocketPath() string {
	return ""
}

func dialTransport(ctx context.Context, addr string, opts DialOptions) (ControlTransport, func(context.Context, string, string) (DataConn, error), string, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, nil, "", errors.New("client: websocket address is required on js/wasm")
	}
	parsed, err := ParseAddress(addr)
	if err != nil {
		return nil, nil, "", err
	}

	switch parsed.Scheme {
	case SchemeWS, SchemeWSS:
		rpcURL, err := wsRPCURL(parsed.URL)
		if err != nil {
			return nil, nil, "", err
		}
		wsConn, err := dialWebSocket(ctx, rpcURL, opts.Token)
		if err != nil {
			return nil, nil, "", err
		}
		dataDialer := func(dctx context.Context, ticket, proto string) (DataConn, error) {
			dataURL, err := wsDataURL(parsed.URL, ticket, proto)
			if err != nil {
				return nil, err
			}
			dc, err := dialWebSocket(dctx, dataURL, opts.Token)
			if err != nil {
				return nil, err
			}
			return NewWebSocketDataConn(dc), nil
		}
		return NewWebSocketControlTransport(wsConn), dataDialer, parsed.URL, nil

	default:
		return nil, nil, "", fmt.Errorf("%w: %s (only ws:// and wss:// are supported on js/wasm)", ErrUnsupportedTransport, parsed.Scheme)
	}
}

// refusedHint tells what to check, since browsers hide from pages why a server refused them.
func refusedHint() string {
	origin := "this page's origin"
	if loc := js.Global().Get("location"); loc.Truthy() {
		origin = loc.Get("origin").String()
	}
	return " (check the token, and that the server was started with --allow-origin " + origin + ")"
}

func dialWebSocket(ctx context.Context, rawURL, token string) (*websocket.Conn, error) {
	if token != "" {
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("token", token)
		u.RawQuery = q.Encode()
		rawURL = u.String()
	}
	conn, _, err := websocket.Dial(ctx, rawURL, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("client: dial websocket %s: %w", withoutQuery(rawURL), ctx.Err())
		}
		// The error itself quotes the URL with the token, and says no more than that the connection was closed.
		return nil, fmt.Errorf("client: %s refused the connection or cannot be reached%s", withoutQuery(rawURL), refusedHint())
	}
	conn.SetReadLimit(protocol.MaxFrameSize + protocol.FrameHeaderSize)
	return conn, nil
}
