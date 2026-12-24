package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func runCLI(t *testing.T, srv *fakeWeftServer, args ...string) (int, string, string) {
	t.Helper()
	app, stdout, stderr := newTestApp(t, srv, nil)
	code := app.Run(context.Background(), args)
	return code, stdout.String(), stderr.String()
}

func TestPairCLIFlow(t *testing.T) {
	srv := newFakeWeftServer(t)

	// 1. weft pair open --ttl 3m prints half-block QR, verification code, endpoint, and URI.
	code, out, errOut := runCLI(t, srv, "pair", "open", "--ttl", "3m")
	if code != ExitOK {
		t.Fatalf("pair open exit=%d stderr=%q", code, errOut)
	}
	if !strings.ContainsAny(out, "▀▄█") {
		t.Fatalf("expected Unicode half-block QR in output, got:\n%s", out)
	}
	for _, want := range []string{"482-913", "ws://192.168.1.42:7502", "weft://pair?"} {
		if !strings.Contains(out, want) {
			t.Fatalf("pair open output missing %q:\n%s", want, out)
		}
	}

	// JSON output for pair open.
	code, out, errOut = runCLI(t, srv, "pair", "open", "--json")
	if code != ExitOK {
		t.Fatalf("pair open --json exit=%d stderr=%q", code, errOut)
	}
	var sess protocol.PairingSession
	if err := json.Unmarshal([]byte(out), &sess); err != nil {
		t.Fatalf("decode pair open json: %v\n%s", err, out)
	}
	if sess.Code != "482-913" || !strings.HasPrefix(sess.PairingURI, "weft://pair?") {
		t.Fatalf("unexpected pairing session json: %+v", sess)
	}

	// Simulate an incoming mobile request.
	srv.mu.Lock()
	srv.pairingPending = &protocol.PendingPairRequest{
		RequestID:   "pairreq:abc123",
		DeviceName:  "Pixel 9",
		Platform:    "android/arm64",
		Code:        "482-913",
		RemoteAddr:  "192.168.1.99:55112",
		RequestedAt: time.Now().UTC(),
	}
	srv.mu.Unlock()

	// 2. weft server pair status (alias) shows open state and pending request.
	code, out, errOut = runCLI(t, srv, "server", "pair", "status")
	if code != ExitOK {
		t.Fatalf("server pair status exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"open", "pairreq:abc123", "Pixel 9"} {
		if !strings.Contains(out, want) {
			t.Fatalf("pair status output missing %q:\n%s", want, out)
		}
	}

	// 3. weft pair confirm --json approves the pending device.
	code, out, errOut = runCLI(t, srv, "pair", "confirm", "pairreq:abc123", "--json")
	if code != ExitOK {
		t.Fatalf("pair confirm exit=%d stderr=%q", code, errOut)
	}
	var dev protocol.PairedDevice
	if err := json.Unmarshal([]byte(out), &dev); err != nil {
		t.Fatalf("decode pair confirm json: %v\n%s", err, out)
	}
	if !strings.HasPrefix(dev.DeviceID, protocol.PrefixDevice) || dev.Name != "Pixel 9" {
		t.Fatalf("unexpected confirmed device: %+v", dev)
	}

	// 4. weft pair ls shows the paired device.
	code, out, errOut = runCLI(t, srv, "pair", "ls")
	if code != ExitOK {
		t.Fatalf("pair ls exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, dev.DeviceID) || !strings.Contains(out, "Pixel 9") {
		t.Fatalf("pair ls missing device:\n%s", out)
	}

	// 5. weft pair remove DEVICE_ID revokes the device.
	code, out, errOut = runCLI(t, srv, "pair", "remove", dev.DeviceID)
	if code != ExitOK {
		t.Fatalf("pair remove exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, dev.DeviceID) {
		t.Fatalf("pair remove output missing device id: %s", out)
	}

	// List should now report no paired devices.
	code, out, errOut = runCLI(t, srv, "pair", "ls")
	if code != ExitOK {
		t.Fatalf("pair ls after remove exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "No paired devices.") {
		t.Fatalf("expected empty list message, got:\n%s", out)
	}

	// 6. Test reject and close subcommands.
	code, _, errOut = runCLI(t, srv, "pair", "open")
	if code != ExitOK {
		t.Fatalf("pair open (2) exit=%d stderr=%q", code, errOut)
	}
	srv.mu.Lock()
	srv.pairingPending = &protocol.PendingPairRequest{
		RequestID:  "pairreq:rejectme",
		DeviceName: "Unknown Phone",
		Platform:   "ios/arm64",
		Code:       "482-913",
	}
	srv.mu.Unlock()

	code, out, errOut = runCLI(t, srv, "pair", "reject")
	if code != ExitOK {
		t.Fatalf("pair reject exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "rejected") {
		t.Fatalf("unexpected pair reject output: %s", out)
	}

	code, out, errOut = runCLI(t, srv, "pair", "close")
	if code != ExitOK {
		t.Fatalf("pair close exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "closed") {
		t.Fatalf("unexpected pair close output: %s", out)
	}
}
