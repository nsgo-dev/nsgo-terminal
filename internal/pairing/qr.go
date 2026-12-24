package pairing

import (
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"rsc.io/qr"
)

const (
	defaultQRSize = core.Points(220)
	qrQuietZone   = 4
)

var (
	qrWhite = core.RGB(0xFFFFFF)
	qrBlack = core.RGB(0x000000)
)

// RenderQRMatrix encodes data into a square QR matrix at Medium error correction.
// The returned predicate reports whether module (x, y) in [0, size) is dark.
func RenderQRMatrix(data string) (size int, black func(x, y int) bool, err error) {
	if data == "" {
		return 0, nil, errors.New("pairing: empty QR data")
	}
	code, err := qr.Encode(data, qr.M)
	if err != nil {
		return 0, nil, err
	}
	return code.Size, code.Black, nil
}

// QRView renders a scannable QR code on a rounded pure-white card with a
// 4-module quiet zone using NSGo's core.Canvas.
type QRView struct {
	Data   string
	Size   core.Points
	TestID string
}

// Render implements core.Node.
func (v QRView) Render(_ *core.Scope) core.Node {
	size := v.Size
	if size <= 0 {
		size = defaultQRSize
	}
	matrixSize, isBlack, encodeErr := RenderQRMatrix(v.Data)

	return core.Canvas{
		TestID: v.TestID,
		Label:  "Pairing QR Code",
		Style: core.Style{
			Width:  core.Pt(size),
			Height: core.Pt(size),
		},
		Draw: func(d *core.Drawing, bounds core.Size) {
			w, h := bounds.Width, bounds.Height
			if w <= 0 {
				w = size
			}
			if h <= 0 {
				h = size
			}
			side := float32(min(w, h))
			if side <= 0 {
				return
			}
			ox := float32((w - core.Points(side)) / 2)
			oy := float32((h - core.Points(side)) / 2)
			radius := min(side*0.06, 16)

			// Draw pure white rounded card background.
			d.BeginPath()
			d.SetFillColor(qrWhite)
			d.RoundRect(ox, oy, side, side, radius)
			d.Fill()

			if encodeErr != nil || matrixSize <= 0 || isBlack == nil {
				return
			}

			total := matrixSize + 2*qrQuietZone
			cell := float32(math.Floor(float64(side)*2/float64(total))) / 2
			if cell <= 0 {
				cell = side / float32(total)
			}

			qrExtent := float32(matrixSize) * cell
			startX := ox + float32(math.Round(float64(side-qrExtent)))/2
			startY := oy + float32(math.Round(float64(side-qrExtent)))/2

			// Draw crisp black modules merged by horizontal runs to avoid subpixel seams.
			d.SetFillColor(qrBlack)
			for y := 0; y < matrixSize; y++ {
				y0 := startY + float32(y)*cell
				for x := 0; x < matrixSize; {
					if !isBlack(x, y) {
						x++
						continue
					}
					runStart := x
					for x < matrixSize && isBlack(x, y) {
						x++
					}
					x0 := startX + float32(runStart)*cell
					runW := float32(x-runStart) * cell
					d.FillRect(x0, y0, runW, cell)
				}
			}
		},
	}
}
