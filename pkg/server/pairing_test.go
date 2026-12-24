package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

func waitForEvent(t *testing.T, ch <-chan protocol.Event, wantType string, timeout time.Duration) protocol.Event {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed while waiting for %q", wantType)
			}
			if ev.Type == wantType {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for event %q", wantType)
		}
	}
}

func TestPairingEndToEndFlowAndRevocation(t *testing.T) {
	srv := startTestServer(t, Options{
		WSAddr: "127.0.0.1:0",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Host desktop/CLI connects over Unix socket.
	host, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "host-desktop", Kind: "gui"},
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("host dial unix: %v", err)
	}
	defer host.Close()

	evCh, unsub := host.SubscribeEvents()
	defer unsub()

	// Verify pairing methods are registered in help.all / api.list.
	docs, err := host.APIList(ctx)
	if err != nil {
		t.Fatalf("APIList: %v", err)
	}
	docSet := make(map[string]bool, len(docs))
	for _, d := range docs {
		docSet[d.Name] = true
	}
	for _, m := range []string{
		client.MethodPairingOpen,
		client.MethodPairingStatus,
		client.MethodPairingConfirm,
		client.MethodPairingReject,
		client.MethodPairingClose,
		client.MethodPairingList,
		client.MethodPairingRemove,
	} {
		if !docSet[m] {
			t.Fatalf("method %q missing from api.list/help.all", m)
		}
	}

	// Start a live PTY shell session on the host.
	boot, err := host.Bootstrap(ctx, client.BootstrapParams{
		Label:           "work",
		CreateIfMissing: true,
		Command:         []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("host Bootstrap: %v", err)
	}
	blkID := boot.Session.Windows[0].FocusedBlockID

	// 1. Open pairing session.
	sess, err := host.PairingOpen(ctx, 2*time.Minute)
	if err != nil {
		t.Fatalf("PairingOpen: %v", err)
	}
	if sess.ChallengeID == "" || len(sess.Code) != 7 || sess.Code[3] != '-' {
		t.Fatalf("unexpected pairing session: %+v", sess)
	}
	if sess.Endpoint != "ws://"+srv.WSAddr() {
		t.Fatalf("Endpoint = %q, want ws://%s", sess.Endpoint, srv.WSAddr())
	}
	if _, err := protocol.ParsePairingURI(sess.PairingURI); err != nil {
		t.Fatalf("ParsePairingURI(%q): %v", sess.PairingURI, err)
	}
	waitForEvent(t, evCh, protocol.EventPairingOpened, 2*time.Second)

	// 2. Mobile device scans QR and calls client.PairWithURI in a goroutine.
	type pairResult struct {
		resp *protocol.PairPollResponse
		err  error
	}
	pairDone := make(chan pairResult, 1)
	pendingCalled := make(chan protocol.PairRequestResponse, 1)

	go func() {
		resp, pairErr := client.PairWithURI(ctx, sess.PairingURI, "iPhone 16 Pro", "ios/arm64", func(r protocol.PairRequestResponse) {
			pendingCalled <- r
		})
		pairDone <- pairResult{resp: resp, err: pairErr}
	}()

	// 3. Host receives pairing.requested event and checks status.
	reqEv := waitForEvent(t, evCh, protocol.EventPairingRequested, 3*time.Second)
	var pending protocol.PendingPairRequest
	if err := json.Unmarshal(reqEv.Data, &pending); err != nil {
		t.Fatalf("unmarshal pairing.requested: %v", err)
	}
	if pending.DeviceName != "iPhone 16 Pro" || pending.Platform != "ios/arm64" {
		t.Fatalf("unexpected pending request: %+v", pending)
	}

	select {
	case reqResp := <-pendingCalled:
		if reqResp.RequestID != pending.RequestID || reqResp.Code != sess.Code {
			t.Fatalf("onPending mismatch: got %+v, want request_id=%s code=%s", reqResp, pending.RequestID, sess.Code)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for onPending callback")
	}

	st, err := host.PairingStatus(ctx)
	if err != nil {
		t.Fatalf("PairingStatus: %v", err)
	}
	if !st.Open || st.Pending == nil || st.Pending.RequestID != pending.RequestID {
		t.Fatalf("unexpected pairing status: %+v", st)
	}

	// 4. Host approves the pending request.
	minted, err := host.PairingConfirm(ctx, pending.RequestID)
	if err != nil {
		t.Fatalf("PairingConfirm: %v", err)
	}
	if !strings.HasPrefix(minted.DeviceID, protocol.PrefixDevice) || minted.Token == "" {
		t.Fatalf("unexpected minted device: %+v", minted)
	}

	confEv := waitForEvent(t, evCh, protocol.EventPairingConfirmed, 2*time.Second)
	var confDev protocol.PairedDevice
	if err := json.Unmarshal(confEv.Data, &confDev); err != nil {
		t.Fatalf("unmarshal pairing.confirmed: %v", err)
	}
	if confDev.Token != "" {
		t.Fatalf("pairing.confirmed event leaked device token")
	}

	// 5. Phone receives minted token from PairWithURI.
	var pr pairResult
	select {
	case pr = <-pairDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for PairWithURI completion")
	}
	if pr.err != nil {
		t.Fatalf("PairWithURI error: %v", pr.err)
	}
	if pr.resp == nil || pr.resp.Status != protocol.PairStatusApproved || pr.resp.DeviceID != minted.DeviceID || pr.resp.Token != minted.Token {
		t.Fatalf("unexpected PairWithURI response: %+v", pr.resp)
	}

	// Immediate poll retry must still return the minted token within the 60s window.
	retryPoll, err := client.PollPairing(ctx, sess.Endpoint, pending.RequestID)
	if err != nil {
		t.Fatalf("PollPairing retry: %v", err)
	}
	if retryPoll.Status != protocol.PairStatusApproved || retryPoll.Token != minted.Token {
		t.Fatalf("unexpected retry poll response: %+v", retryPoll)
	}

	// Verify persistence file permissions (0600) and redacted public list.
	persistPath := filepath.Join(srv.stateDir, "paired_devices.json")
	fi, err := os.Stat(persistPath)
	if err != nil {
		t.Fatalf("stat paired_devices.json: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("paired_devices.json perm = %o, want 0600", fi.Mode().Perm())
	}

	devices, err := host.PairingList(ctx)
	if err != nil {
		t.Fatalf("PairingList: %v", err)
	}
	if len(devices) != 1 || devices[0].DeviceID != minted.DeviceID || devices[0].Token != "" {
		t.Fatalf("unexpected PairingList: %+v", devices)
	}

	// 6. Phone dials /ws/rpc + MirrorConn with its minted token and sees live PTY output.
	phone, err := client.Dial(ctx, pr.resp.Endpoint, client.DialOptions{
		ClientInfo: protocol.ClientInfo{Name: "iPhone 16 Pro", Platform: "ios/arm64", Kind: "mobile"},
		Token:      pr.resp.Token,
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("phone dial ws with paired token: %v", err)
	}
	defer phone.Close()

	who, err := phone.WhoAmI(ctx)
	if err != nil {
		t.Fatalf("phone WhoAmI: %v", err)
	}
	if who.Principal == nil || who.Principal.ID != minted.DeviceID || who.Principal.Kind != "device" {
		t.Fatalf("unexpected phone principal: %+v", who.Principal)
	}

	mc, err := phone.OpenMirror(ctx, blkID)
	if err != nil {
		t.Fatalf("phone OpenMirror: %v", err)
	}
	defer mc.Close()

	phoneTerm, err := terminal.New(terminal.Options{
		Conn:         mc,
		ResizeByConn: true,
	})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	defer phoneTerm.Close()

	if err := phone.TerminalWrite(ctx, boot.Session.SessionID, blkID, []byte("echo WEFT_PAIRING_LIVE_OK\n")); err != nil {
		t.Fatalf("phone TerminalWrite: %v", err)
	}
	waitUntil(t, 5*time.Second, "live PTY output on paired mobile mirror", func() bool {
		return strings.Contains(phoneTerm.Text(), "WEFT_PAIRING_LIVE_OK")
	})

	// 7. Revoke paired device -> live connection closes immediately & reconnection is rejected.
	if err := host.PairingRemove(ctx, minted.DeviceID); err != nil {
		t.Fatalf("PairingRemove: %v", err)
	}
	waitForEvent(t, evCh, protocol.EventPairingRemoved, 2*time.Second)

	select {
	case <-phone.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("expected live phone connection to close immediately on device removal")
	}

	if _, err := client.Dial(ctx, pr.resp.Endpoint, client.DialOptions{
		Token:   pr.resp.Token,
		Timeout: 2 * time.Second,
	}); err == nil {
		t.Fatalf("expected revoked paired device token to be rejected on reconnect")
	}
}

func TestPairingCodeRejectAndInvalidCredentials(t *testing.T) {
	srv := startTestServer(t, Options{
		WSAddr: "127.0.0.1:0",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	host, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("host dial: %v", err)
	}
	defer host.Close()

	evCh, unsub := host.SubscribeEvents()
	defer unsub()

	wsEndpoint := "ws://" + srv.WSAddr()

	// Request while closed must fail (404).
	if _, err := client.RequestPairing(ctx, wsEndpoint, protocol.PairRequestPayload{
		Code:       "123-456",
		DeviceName: "Test Phone",
	}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected HTTP 404 when pairing closed, got: %v", err)
	}

	// Verify CORS preflight on /pair/request.
	req, _ := http.NewRequestWithContext(ctx, http.MethodOptions, "http://"+srv.WSAddr()+"/pair/request", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("OPTIONS /pair/request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("unexpected CORS preflight response: status=%d origin=%q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}

	// Open pairing window.
	sess, err := host.PairingOpen(ctx, 2*time.Minute)
	if err != nil {
		t.Fatalf("PairingOpen: %v", err)
	}

	// Wrong secret must be rejected (403).
	if _, err := client.RequestPairing(ctx, wsEndpoint, protocol.PairRequestPayload{
		ChallengeID: sess.ChallengeID,
		Secret:      "wrong-secret",
		DeviceName:  "Attacker",
	}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 for wrong secret, got: %v", err)
	}

	// Wrong code must be rejected (403).
	wrongCode := "000000"
	if protocol.NormalizePairingCode(sess.Code) == wrongCode {
		wrongCode = "999999"
	}
	if _, err := client.RequestPairing(ctx, wsEndpoint, protocol.PairRequestPayload{
		Code:       wrongCode,
		DeviceName: "Attacker",
	}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 for wrong code, got: %v", err)
	}

	// Valid normalized code (spaces + no hyphen) succeeds, then host rejects it.
	digits := protocol.NormalizePairingCode(sess.Code)
	spacedCode := digits[:3] + " " + digits[3:]

	type pairRes struct {
		poll *protocol.PairPollResponse
		err  error
	}
	done := make(chan pairRes, 1)
	go func() {
		p, e := client.PairWithCode(ctx, srv.WSAddr(), spacedCode, "Android Pixel", "android/arm64", nil)
		done <- pairRes{poll: p, err: e}
	}()

	waitForEvent(t, evCh, protocol.EventPairingRequested, 3*time.Second)

	if err := host.PairingReject(ctx, ""); err != nil {
		t.Fatalf("PairingReject: %v", err)
	}
	waitForEvent(t, evCh, protocol.EventPairingRejected, 2*time.Second)

	select {
	case res := <-done:
		if res.err == nil {
			t.Fatalf("expected PairWithCode error on rejection")
		}
		if res.poll == nil || res.poll.Status != protocol.PairStatusRejected {
			t.Fatalf("expected rejected status, got %+v", res.poll)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for rejected PairWithCode")
	}

	// Close pairing window.
	if err := host.PairingClose(ctx); err != nil {
		t.Fatalf("PairingClose: %v", err)
	}
	waitForEvent(t, evCh, protocol.EventPairingClosed, 2*time.Second)
}

func TestPairingPersistenceAndAuthHelpers(t *testing.T) {
	stateDir := t.TempDir()

	// Start server 1, pair a device, then shut down.
	srv1 := startTestServer(t, Options{
		WSAddr:   "127.0.0.1:0",
		StateDir: stateDir,
	})
	sess, err := srv1.pairing.open(srv1.WSAddr(), time.Minute)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	reqResp, _, _, _, err := srv1.pairing.submitRequest(protocol.PairRequestPayload{
		Code:       sess.Code,
		DeviceName: "iPad Pro",
		Platform:   "ios/arm64",
	}, "192.168.1.44:50000")
	if err != nil {
		t.Fatalf("submitRequest: %v", err)
	}
	dev, err := srv1.pairing.confirm(reqResp.RequestID)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}

	// Start server 2 with the same StateDir and verify device token persists and works.
	srv2 := startTestServer(t, Options{
		WSAddr:   "127.0.0.1:0",
		StateDir: stateDir,
	})

	// Non-loopback without token must be rejected when static Token == "".
	rNoTok := httptest.NewRequest(http.MethodGet, "/ws/rpc", nil)
	rNoTok.RemoteAddr = "192.168.1.44:50000"
	if _, ok := srv2.checkHTTPAuth(rNoTok); ok {
		t.Fatalf("expected non-loopback request without token to be rejected")
	}

	// Loopback without token remains allowed when static Token == "".
	rLoop := httptest.NewRequest(http.MethodGet, "/ws/rpc", nil)
	rLoop.RemoteAddr = "127.0.0.1:50000"
	if _, ok := srv2.checkHTTPAuth(rLoop); !ok {
		t.Fatalf("expected loopback request without token to be allowed")
	}

	// Non-loopback with persisted paired device token must succeed and return deviceID.
	rPaired := httptest.NewRequest(http.MethodGet, "/ws/rpc", nil)
	rPaired.RemoteAddr = "192.168.1.44:50000"
	rPaired.Header.Set("Authorization", "Bearer "+dev.Token)
	gotID, ok := srv2.checkHTTPAuth(rPaired)
	if !ok || gotID != dev.DeviceID {
		t.Fatalf("checkHTTPAuth paired = (%q, %v), want (%q, true)", gotID, ok, dev.DeviceID)
	}

	// BestLANEndpoint checks.
	if ep, _ := BestLANEndpoint("127.0.0.1:7502"); ep != "ws://127.0.0.1:7502" {
		t.Fatalf("BestLANEndpoint(127.0.0.1:7502) = %q", ep)
	}
	if ep, _ := BestLANEndpoint(":7502"); !strings.HasPrefix(ep, "ws://") || !strings.HasSuffix(ep, ":7502") {
		t.Fatalf("BestLANEndpoint(:7502) = %q", ep)
	}
	if ep, _ := BestLANEndpoint("0.0.0.0:7502"); !strings.HasPrefix(ep, "ws://") || !strings.HasSuffix(ep, ":7502") {
		t.Fatalf("BestLANEndpoint(0.0.0.0:7502) = %q", ep)
	}
}
