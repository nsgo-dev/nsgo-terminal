package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestReadFrameIntoAndLargeInlineWrite(t *testing.T) {
	sizes := []int{0, 1, 17, 4096, 4097, 16384, 32768, 32769, 65536}
	for _, sz := range sizes {
		want := bytes.Repeat([]byte{byte(sz%251 + 1)}, sz)
		var wire bytes.Buffer
		if err := WriteFrame(&wire, FrameData, want); err != nil {
			t.Fatalf("WriteFrame(%d): %v", sz, err)
		}

		// Case 1: dst fits payload exactly -> zero-copy into dst.
		if sz > 0 {
			backing := make([]byte, sz+8)
			for i := sz; i < len(backing); i++ {
				backing[i] = 0xAA
			}
			dst := backing[:sz]
			typ, got, err := ReadFrameInto(bytes.NewReader(wire.Bytes()), dst)
			if err != nil {
				t.Fatalf("ReadFrameInto exact (%d): %v", sz, err)
			}
			if typ != FrameData || !bytes.Equal(got, want) {
				t.Fatalf("ReadFrameInto exact (%d) mismatch", sz)
			}
			if &got[0] != &dst[0] {
				t.Fatalf("ReadFrameInto exact (%d) allocated instead of reusing dst", sz)
			}
			for i := sz; i < len(backing); i++ {
				if backing[i] != 0xAA {
					t.Fatalf("ReadFrameInto wrote past len(dst) at %d", i)
				}
			}
		}

		// Case 2: dst smaller than payload -> allocates cleanly.
		small := make([]byte, 4)
		typ, got, err := ReadFrameInto(bytes.NewReader(wire.Bytes()), small)
		if err != nil {
			t.Fatalf("ReadFrameInto small (%d): %v", sz, err)
		}
		if typ != FrameData || !bytes.Equal(got, want) {
			t.Fatalf("ReadFrameInto small (%d) mismatch", sz)
		}
	}

	var oversized [FrameHeaderSize]byte
	oversized[0] = FrameData
	oversized[1] = 0x7f
	if _, _, err := ReadFrameInto(bytes.NewReader(oversized[:]), make([]byte, 64)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge, got %v", err)
	}
}

func TestParseResizePayloadParity(t *testing.T) {
	cases := []string{
		`{"cols":80,"rows":24}`,
		`{"cols":132,"rows":43,"cell_w":9,"cell_h":18}`,
		` { "rows" : 40 , "cols" : 120 , "cell_h" : 16 , "cell_w" : 8 } `,
		`{}`,
		`{"cols":0,"rows":0}`,
		`{"cols":-1,"rows":24}`,
		`{"cols":80,"rows":24,"extra":"ignored"}`,
		`{"cols":01,"rows":24}`,
		`{"cols":80.5,"rows":24}`,
		`{"cols":1e2,"rows":24}`,
		`not json`,
		`{"cols":80,`,
	}
	for _, raw := range cases {
		var want ResizePayload
		wantErr := json.Unmarshal([]byte(raw), &want)
		got, gotErr := ParseResizePayload([]byte(raw))
		if (wantErr != nil) != (gotErr != nil) {
			t.Fatalf("ParseResizePayload(%q) err=%v, wantErr=%v", raw, gotErr, wantErr)
		}
		if wantErr == nil && got != want {
			t.Fatalf("ParseResizePayload(%q) = %+v, want %+v", raw, got, want)
		}
	}
}
