package agent

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func BenchmarkDetectorFeedOutputPlain256KB(b *testing.B) {
	line := []byte("\x1b[38;5;244m2026-12-26\x1b[0m \x1b[1;32mINFO\x1b[0m compiling package github.com/example/service/internal/handler elapsed=14ms\r\n")
	data := bytes.Repeat(line, (256*1024)/len(line)+1)[:256*1024]
	d := NewDetector(func(protocol.ProgramStatus) {})
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.FeedOutput(data)
	}
}

func BenchmarkDetectorFeedOutputActiveAgent4KB(b *testing.B) {
	line := []byte("\x1b[36m•\x1b[0m Reading pkg/workspace/layout.go lines 1..200 and analyzing split geometry...\r\n")
	chunk := bytes.Repeat(line, (4*1024)/len(line)+1)[:4*1024]
	d := NewDetector(func(protocol.ProgramStatus) {})
	d.FeedCommandMark(MarkOutputStart, "claude", 0, false)
	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.FeedOutput(chunk)
	}
}

func BenchmarkDetectorFeedTitleSpinner(b *testing.B) {
	d := NewDetector(func(protocol.ProgramStatus) {})
	d.FeedCommandMark(MarkOutputStart, "claude", 0, false)
	titles := []string{"⠋ Claude Code", "⠙ Claude Code", "⠹ Claude Code", "⠸ Claude Code"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		d.FeedTitle(titles[i&3])
		i++
	}
}
