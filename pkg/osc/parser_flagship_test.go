package osc

import (
	"encoding/base64"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func TestOSC99ChunkedAndBase64Notifications(t *testing.T) {
	var got []protocol.TerminalNotification
	p := NewParser(Callbacks{
		OnNotification: func(n protocol.TerminalNotification) {
			got = append(got, n)
		},
	})
	// Chunk 1: title (d=0 -> pending)
	p.Feed([]byte("\x1b]99;i=n1:d=0:p=title;Build Status\x07"))
	if len(got) != 0 {
		t.Fatalf("expected no notification before d=1, got %+v", got)
	}
	// Chunk 2: base64 body (d=1 -> emit)
	b64Body := base64.StdEncoding.EncodeToString([]byte("All 42 tests passed"))
	p.Feed([]byte("\x1b]99;i=n1:d=1:p=body:e=1;" + b64Body + "\x1b\\"))
	if len(got) != 1 {
		t.Fatalf("expected 1 OSC 99 notification, got %d", len(got))
	}
	if got[0].Title != "Build Status" || got[0].Body != "All 42 tests passed" {
		t.Fatalf("unexpected OSC 99 notification: %+v", got[0])
	}
}

func TestOSC26TerminalAgentProtocol(t *testing.T) {
	var events []AgentProtocolEvent
	p := NewParser(Callbacks{
		OnAgentProtocol: func(ev AgentProtocolEvent) {
			events = append(events, ev)
		},
	})
	p.Feed([]byte("\x1b]26;agent=claude;state=processing;session=ses_42;progress=65;message=Running tests\x07"))
	p.Feed([]byte("\x1b]26;agent=codex;state=awaiting;message=Approve edit?\x1b\\"))
	if len(events) != 2 {
		t.Fatalf("expected 2 OSC 26 events, got %d", len(events))
	}
	if events[0].Agent != "claude" || events[0].State != "processing" || events[0].SessionID != "ses_42" || events[0].Progress != 65 {
		t.Fatalf("unexpected first OSC 26 event: %+v", events[0])
	}
	if events[1].Agent != "codex" || events[1].State != "awaiting" || events[1].Message != "Approve edit?" {
		t.Fatalf("unexpected second OSC 26 event: %+v", events[1])
	}
}

func TestOSC7502ShellPID(t *testing.T) {
	var pids []int
	p := NewParser(Callbacks{
		OnShellPID: func(pid int) {
			pids = append(pids, pid)
		},
	})
	p.Feed([]byte("\x1b]7502;pid=4242\x07"))
	p.Feed([]byte("\x1b]7502;pid=0\x07"))
	p.Feed([]byte("\x1b]7502;pid=-5\x07"))
	p.Feed([]byte("\x1b]7502;pid=bad\x07"))
	p.Feed([]byte("\x1b]7502;foo=1;pid=9876\x1b\\"))
	if len(pids) != 2 || pids[0] != 4242 || pids[1] != 9876 {
		t.Fatalf("expected [4242 9876], got %v", pids)
	}
}
