//go:build !js

package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// DefaultSocketPath returns the default local Unix domain socket path for Weft.
// It honors WEFT_SOCKET when set, otherwise uses <UserCacheDir>/weft/server.sock.
func DefaultSocketPath() string {
	if sock := strings.TrimSpace(os.Getenv("WEFT_SOCKET")); sock != "" {
		return sock
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "weft", "server.sock")
}

func dialTransport(ctx context.Context, addr string, opts DialOptions) (ControlTransport, func(context.Context, string, string) (DataConn, error), string, error) {
	if strings.TrimSpace(addr) == "" {
		addr = DefaultSocketPath()
	}
	parsed, err := ParseAddress(addr)
	if err != nil {
		return nil, nil, "", err
	}

	switch parsed.Scheme {
	case SchemeUnix:
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", parsed.Path)
		if err != nil {
			return nil, nil, "", fmt.Errorf("client: dial unix %s: %w", parsed.Path, err)
		}
		dataDialer := func(dctx context.Context, ticket, proto string) (DataConn, error) {
			c, err := (&net.Dialer{}).DialContext(dctx, "unix", parsed.Path)
			if err != nil {
				return nil, fmt.Errorf("client: dial unix data %s: %w", parsed.Path, err)
			}
			if err := WriteDataHandshake(c, DataHandshake{
				Type:     DataHandshakeType,
				Ticket:   ticket,
				Protocol: proto,
				Token:    opts.Token,
			}); err != nil {
				_ = c.Close()
				return nil, err
			}
			return NewFramedDataConn(c), nil
		}
		return NewNDJSONTransport(conn), dataDialer, parsed.Raw, nil

	case SchemeTCP:
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", parsed.Host)
		if err != nil {
			return nil, nil, "", fmt.Errorf("client: dial tcp %s: %w", parsed.Host, err)
		}
		dataDialer := func(dctx context.Context, ticket, proto string) (DataConn, error) {
			c, err := (&net.Dialer{}).DialContext(dctx, "tcp", parsed.Host)
			if err != nil {
				return nil, fmt.Errorf("client: dial tcp data %s: %w", parsed.Host, err)
			}
			if err := WriteDataHandshake(c, DataHandshake{
				Type:     DataHandshakeType,
				Ticket:   ticket,
				Protocol: proto,
				Token:    opts.Token,
			}); err != nil {
				_ = c.Close()
				return nil, err
			}
			return NewFramedDataConn(c), nil
		}
		return NewNDJSONTransport(conn), dataDialer, parsed.Raw, nil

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

	case SchemeSSH:
		conn, err := dialSSHStdio(ctx, parsed)
		if err != nil {
			return nil, nil, "", err
		}
		dataDialer := func(dctx context.Context, ticket, proto string) (DataConn, error) {
			c, err := dialSSHStdio(dctx, parsed)
			if err != nil {
				return nil, err
			}
			if err := WriteDataHandshake(c, DataHandshake{
				Type:     DataHandshakeType,
				Ticket:   ticket,
				Protocol: proto,
				Token:    opts.Token,
			}); err != nil {
				_ = c.Close()
				return nil, err
			}
			return NewFramedDataConn(c), nil
		}
		return NewNDJSONTransport(conn), dataDialer, parsed.Raw, nil

	default:
		return nil, nil, "", fmt.Errorf("%w: %s", ErrUnsupportedTransport, parsed.Scheme)
	}
}

// refusedHint is empty because native clients can read why a server refused them.
func refusedHint() string { return "" }

func dialWebSocket(ctx context.Context, rawURL, token string) (*websocket.Conn, error) {
	var wsOpts *websocket.DialOptions
	if token != "" {
		wsOpts = &websocket.DialOptions{
			HTTPHeader: http.Header{
				"Authorization": []string{"Bearer " + token},
			},
		}
	}
	conn, resp, err := websocket.Dial(ctx, rawURL, wsOpts)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && resp.Body != nil {
			if reason, _ := io.ReadAll(io.LimitReader(resp.Body, 1024)); len(bytes.TrimSpace(reason)) > 0 {
				return nil, fmt.Errorf("client: %s refused the connection: %s", withoutQuery(rawURL), bytes.TrimSpace(reason))
			}
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("client: dial websocket %s: %w", withoutQuery(rawURL), err)
	}
	conn.SetReadLimit(protocol.MaxFrameSize + protocol.FrameHeaderSize)
	return conn, nil
}

// sshStdioConn bridges a Weft stream over `ssh -T [user@]host weft server stdio`
// and guarantees clean process termination and reaping on Close.
type sshStdioConn struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    *boundedBuffer
	waitCh    chan error
	closeOnce sync.Once
	closeErr  error
}

func dialSSHStdio(ctx context.Context, parsed ParsedAddr) (io.ReadWriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	args := []string{"-T"}
	if parsed.Port != "" {
		args = append(args, "-p", parsed.Port)
	}
	target := parsed.Host
	if parsed.User != "" {
		target = parsed.User + "@" + parsed.Host
	}
	args = append(args, target, "weft", "server", "stdio")

	cmd := exec.Command("ssh", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("client: ssh stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("client: ssh stdout pipe: %w", err)
	}
	stderr := &boundedBuffer{limit: 4096}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("client: start ssh %s: %w", target, err)
	}

	c := &sshStdioConn{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		waitCh: make(chan error, 1),
	}
	go func() {
		c.waitCh <- cmd.Wait()
	}()
	return c, nil
}

func (c *sshStdioConn) Read(p []byte) (int, error) {
	n, err := c.stdout.Read(p)
	if err != nil && errors.Is(err, io.EOF) {
		if msg := strings.TrimSpace(c.stderr.String()); msg != "" {
			return n, fmt.Errorf("client: ssh stream closed: %s: %w", msg, io.EOF)
		}
	}
	return n, err
}

func (c *sshStdioConn) Write(p []byte) (int, error) {
	return c.stdin.Write(p)
}

func (c *sshStdioConn) Close() error {
	c.closeOnce.Do(func() {
		_ = c.stdin.Close()
		_ = c.stdout.Close()

		select {
		case <-c.waitCh:
			return
		case <-time.After(300 * time.Millisecond):
		}

		if c.cmd.Process != nil {
			_ = c.cmd.Process.Signal(os.Interrupt)
		}
		select {
		case <-c.waitCh:
			return
		case <-time.After(300 * time.Millisecond):
		}

		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-c.waitCh
	})
	return c.closeErr
}

type boundedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
