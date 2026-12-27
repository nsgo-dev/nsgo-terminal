package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func BenchmarkWriteFrameSmall(b *testing.B) {
	payload := bytes.Repeat([]byte("a"), 1024)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := WriteFrame(io.Discard, FrameData, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteReadFrame4KB(b *testing.B) {
	payload := bytes.Repeat([]byte("x"), 4096)
	var buf bytes.Buffer
	buf.Grow(4096 + FrameHeaderSize)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := WriteFrame(&buf, FrameData, payload); err != nil {
			b.Fatal(err)
		}
		if _, _, err := ReadFrame(&buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteReadFrame32KB(b *testing.B) {
	payload := bytes.Repeat([]byte("x"), 32*1024)
	var buf bytes.Buffer
	buf.Grow(32*1024 + FrameHeaderSize)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := WriteFrame(&buf, FrameData, payload); err != nil {
			b.Fatal(err)
		}
		if _, _, err := ReadFrame(&buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteResizeFrame(b *testing.B) {
	p := ResizePayload{Cols: 132, Rows: 43, CellW: 9, CellH: 18}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := WriteResizeFrame(io.Discard, p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseResizePayload(b *testing.B) {
	raw := []byte(`{"cols":132,"rows":43,"cell_w":9,"cell_h":18}`)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r, err := ParseResizePayload(raw)
		if err != nil || r.Cols != 132 || r.Rows != 43 {
			b.Fatalf("ParseResizePayload: %+v %v", r, err)
		}
	}
}

func BenchmarkWriteReadMessage(b *testing.B) {
	msg := NewEventMessage(&Event{
		Seq:       42,
		Type:      "block.status_changed",
		SessionID: "session:0193",
		WindowID:  "window:0193",
		BlockID:   "block:0193",
		Timestamp: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
		Data:      json.RawMessage(`{"state":"working","label":"Claude","message":"Running tests"}`),
	})
	var buf bytes.Buffer
	buf.Grow(512)
	br := bufio.NewReaderSize(&buf, 4096)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := WriteMessage(&buf, msg); err != nil {
			b.Fatal(err)
		}
		br.Reset(&buf)
		if _, err := ReadMessage(br); err != nil {
			b.Fatal(err)
		}
	}
}
