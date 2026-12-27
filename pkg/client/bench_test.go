package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

type repeatingFrameStream struct {
	frame []byte
	off   int
}

func (r *repeatingFrameStream) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		copied := copy(p[n:], r.frame[r.off:])
		n += copied
		r.off += copied
		if r.off >= len(r.frame) {
			r.off = 0
		}
	}
	return n, nil
}

func (r *repeatingFrameStream) Write(p []byte) (int, error) { return len(p), nil }
func (r *repeatingFrameStream) Close() error                { return nil }

func makeEncodedDataFrame(size int) []byte {
	var buf bytes.Buffer
	payload := bytes.Repeat([]byte("A"), size)
	_ = protocol.WriteFrame(&buf, protocol.FrameData, payload)
	return buf.Bytes()
}

func BenchmarkMirrorConnRead4KB(b *testing.B) {
	stream := &repeatingFrameStream{frame: makeEncodedDataFrame(4096)}
	dc := NewFramedDataConn(stream)
	mc := NewMirrorConn(dc)
	dst := make([]byte, 32*1024)

	b.SetBytes(4096)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := mc.Read(dst)
		if err != nil || n != 4096 {
			b.Fatalf("Read = (%d, %v)", n, err)
		}
	}
}

func BenchmarkMirrorConnRead32KB(b *testing.B) {
	stream := &repeatingFrameStream{frame: makeEncodedDataFrame(32 * 1024)}
	dc := NewFramedDataConn(stream)
	mc := NewMirrorConn(dc)
	dst := make([]byte, 32*1024)

	b.SetBytes(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := mc.Read(dst)
		if err != nil || n != 32*1024 {
			b.Fatalf("Read = (%d, %v)", n, err)
		}
	}
}

func BenchmarkMirrorConnWrite4KB(b *testing.B) {
	stream := &repeatingFrameStream{frame: makeEncodedDataFrame(16)}
	dc := NewFramedDataConn(stream)
	mc := NewMirrorConn(dc)
	payload := bytes.Repeat([]byte("x"), 4096)

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := mc.Write(payload)
		if err != nil || n != len(payload) {
			b.Fatalf("Write = (%d, %v)", n, err)
		}
	}
}

func BenchmarkMirrorConnResizePixels(b *testing.B) {
	stream := &repeatingFrameStream{frame: makeEncodedDataFrame(16)}
	dc := NewFramedDataConn(stream)
	mc := NewMirrorConn(dc)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := mc.ResizePixels(132, 43, 9, 18); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkByteStreamRead32KB(b *testing.B) {
	stream := &repeatingFrameStream{frame: makeEncodedDataFrame(32 * 1024)}
	dc := NewFramedDataConn(stream)
	bs := NewByteStream(dc)
	dst := make([]byte, 32*1024)

	b.SetBytes(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n, err := bs.Read(dst)
		if err != nil || n != 32*1024 {
			b.Fatalf("Read = (%d, %v)", n, err)
		}
	}
}

func BenchmarkClientRawCallPipe(b *testing.B) {
	cConn, sConn := net.Pipe()
	defer sConn.Close()

	srvTr := NewNDJSONTransport(sConn)
	go func() {
		ctx := context.Background()
		okResult := json.RawMessage(`{"ok":true}`)
		for {
			msg, err := srvTr.RecvMessage(ctx)
			if err != nil {
				return
			}
			resp := &protocol.Message{
				Type:   protocol.MessageTypeResponse,
				ID:     msg.ID,
				Result: okResult,
			}
			if err := srvTr.SendMessage(ctx, resp); err != nil {
				return
			}
		}
	}()

	cli := NewFromTransport(NewNDJSONTransport(cConn), DialOptions{})
	defer cli.Close()
	ctx := context.Background()
	params := map[string]any{"block_id": "block:1", "cols": 120, "rows": 40}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := cli.RawCall(ctx, MethodTerminalResize, "session:1", params); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	_ = io.Discard
}
