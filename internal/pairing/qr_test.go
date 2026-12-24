package pairing

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

func TestRenderQRMatrix(t *testing.T) {
	const payload = "weft://pair?host=192.168.1.42:7500&code=123456&fp=abcdef0123456789"
	size, black, err := RenderQRMatrix(payload)
	if err != nil {
		t.Fatalf("RenderQRMatrix failed: %v", err)
	}
	if size < 21 {
		t.Fatalf("expected QR matrix size >= 21, got %d", size)
	}
	if black == nil {
		t.Fatal("expected non-nil black predicate")
	}

	// Verify top-left finder pattern center (3, 3) is dark and out-of-bounds is light.
	if !black(3, 3) {
		t.Fatal("expected finder pattern center (3,3) to be black")
	}
	if black(-1, 0) || black(size, size) {
		t.Fatal("expected out-of-bounds coordinates to return false")
	}

	darkCount := 0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if black(x, y) {
				darkCount++
			}
		}
	}
	if darkCount == 0 || darkCount == size*size {
		t.Fatalf("expected mixed dark/light QR modules, got %d/%d dark", darkCount, size*size)
	}
}

func TestRenderQRMatrixEmptyError(t *testing.T) {
	if _, _, err := RenderQRMatrix(""); err == nil {
		t.Fatal("expected error for empty QR payload")
	}
}

func TestQRViewCanvasDrawing(t *testing.T) {
	const payload = "weft://pair?host=192.168.1.42:7500&code=654321"
	a := nsgotest.Start(
		t,
		func(_ *core.Scope) core.Node {
			return QRView{
				Data:   payload,
				Size:   240,
				TestID: "pairing-qr",
			}
		},
		nsgotest.Size(320, 320),
	)

	v := a.Find("id:pairing-qr")
	if v == nil {
		t.Fatal("expected pairing-qr canvas view")
	}
	if len(v.Ops) == 0 {
		t.Fatal("expected non-empty canvas draw ops")
	}

	hasWhiteCard := false
	blackRects := 0
	for _, op := range v.Ops {
		switch op.Kind {
		case core.DrawRoundRect:
			hasWhiteCard = true
		case core.DrawRect:
			if op.W > 0 && op.H > 0 {
				blackRects++
			}
		}
	}
	if !hasWhiteCard {
		t.Fatal("expected white rounded card DrawRoundRect op")
	}
	if blackRects < 20 {
		t.Fatalf("expected QR module rect ops, got %d", blackRects)
	}
}
