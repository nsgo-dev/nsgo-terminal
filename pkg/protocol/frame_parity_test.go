package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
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

func TestRPCMessageFastPathParity(t *testing.T) {
	ts := time.Date(2026, 12, 27, 14, 22, 33, 123456789, time.UTC)
	msgs := []*Message{
		{
			Type:      MessageTypeRequest,
			ID:        "req-1",
			Method:    "terminal.resize",
			SessionID: "session:1",
			Params:    json.RawMessage(`{"block_id":"block:1","cols":120,"rows":40}`),
		},
		{
			Type:   MessageTypeResponse,
			ID:     "req-1",
			Result: json.RawMessage(`{"ok":true,"nested":[1,2,-3.5,null,false]}`),
		},
		{
			Type:  MessageTypeResponse,
			ID:    "req-2",
			Error: NewRPCError(ErrCodeNotFound, "missing <block>", map[string]any{"k": "v"}),
		},
		NewEventMessage(&Event{
			Seq:            99,
			Type:           "block.status_changed",
			SessionID:      "session:0193",
			WindowID:       "window:0193",
			BlockID:        "block:0193",
			ClientID:       "client:1",
			OriginClientID: "client:2",
			Timestamp:      ts,
			Data:           json.RawMessage(`{"state":"working","label":"Claude","message":"Running tests"}`),
		}),
		NewEventMessage(&Event{
			Seq:       100,
			Type:      "block.title_changed",
			BlockID:   "block:1",
			Timestamp: time.Date(2026, 12, 27, 14, 22, 33, 0, time.UTC),
			Data:      json.RawMessage(`{"title":"<escaped> & \"quoted\" 中文"}`),
		}),
		{
			Type:   MessageTypeRequest,
			ID:     "req-3",
			Method: "echo",
			Params: json.RawMessage(` { "spaced" : true } `),
		},
	}

	for idx, m := range msgs {
		var gotBuf bytes.Buffer
		if err := WriteMessage(&gotBuf, m); err != nil {
			t.Fatalf("case %d WriteMessage: %v", idx, err)
		}
		var wantBuf bytes.Buffer
		if err := json.NewEncoder(&wantBuf).Encode(m); err != nil {
			t.Fatalf("case %d stdlib Encode: %v", idx, err)
		}
		if !bytes.Equal(gotBuf.Bytes(), wantBuf.Bytes()) {
			t.Fatalf("case %d WriteMessage wire mismatch:\n got: %s\nwant: %s", idx, gotBuf.Bytes(), wantBuf.Bytes())
		}

		// Ensure ReadMessage produces exact parity with json.Unmarshal.
		gotMsg, err := ReadMessage(bufio.NewReader(bytes.NewReader(gotBuf.Bytes())))
		if err != nil {
			t.Fatalf("case %d ReadMessage: %v", idx, err)
		}
		var wantMsg Message
		if err := json.Unmarshal(wantBuf.Bytes(), &wantMsg); err != nil {
			t.Fatalf("case %d stdlib Unmarshal: %v", idx, err)
		}
		if !reflect.DeepEqual(gotMsg, &wantMsg) {
			t.Fatalf("case %d ReadMessage mismatch:\n got: %#v\nwant: %#v", idx, gotMsg, &wantMsg)
		}
	}

	// Malformed JSON and invalid timestamps must still return errors.
	for _, bad := range []string{
		`{"type":"request",`,
		`{"type":"event","event":{"seq":1,"type":"x","timestamp":"2026-02-30T00:00:00Z"}}`,
		`{"type":"request","params":{bad}}`,
	} {
		if _, err := ReadMessage(bufio.NewReader(bytes.NewBufferString(bad + "\n"))); err == nil {
			t.Fatalf("expected error for malformed line %q", bad)
		}
	}
}
