package state

import (
	"fmt"
	"strings"
	"testing"
)

func buildQuickSelectScrollback(lines int, withMatches bool) string {
	var sb strings.Builder
	for i := range lines {
		if withMatches && i%120 == 0 {
			fmt.Fprintf(&sb, "commit %07xabcdef1234567890 in /Users/dev/workspace/repo/pkg/handler_%d.go:42 -> https://github.com/org/repo/pull/%d from 192.168.1.%d req=550e8400-e29b-41d4-a716-44665544%04d\n", i, i, i, i%250+1, i%9999)
		} else {
			fmt.Fprintf(&sb, "2026-12-26T12:00:%02dZ INFO worker processed batch number %d cleanly with zero warnings\n", i%60, i)
		}
	}
	return sb.String()
}

func BenchmarkExtractQuickSelectItemsLarge(b *testing.B) {
	text := buildQuickSelectScrollback(5000, true)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		items := ExtractQuickSelectItems(text, 24)
		if len(items) == 0 {
			b.Fatal("expected items")
		}
	}
}

func BenchmarkExtractQuickSelectItemsPlain(b *testing.B) {
	text := buildQuickSelectScrollback(5000, false)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = ExtractQuickSelectItems(text, 24)
	}
}
