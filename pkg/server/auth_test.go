package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

const (
	testToken     = "static-token-42"
	foreignOrigin = "https://evil.example"
	trustedOrigin = "https://weft.example.com"
)

// dialRaw opens a WebSocket as any program or browser could, and returns the refusal's status and text when there is one.
func dialRaw(t *testing.T, srv *Server, path string, header http.Header, host string) (*websocket.Conn, int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws://"+srv.WSAddr()+path, &websocket.DialOptions{HTTPHeader: header, Host: host})
	if err == nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn, http.StatusSwitchingProtocols, ""
	}
	if resp == nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	return nil, resp.StatusCode, string(body)
}

func pairDevice(t *testing.T, srv *Server) protocol.PairedDevice {
	t.Helper()
	sess, err := srv.pairing.open(srv.WSAddr(), time.Minute)
	if err != nil {
		t.Fatalf("open pairing: %v", err)
	}
	req, _, _, _, err := srv.pairing.submitRequest(protocol.PairRequestPayload{Code: sess.Code, DeviceName: "Phone"}, "192.168.1.44:50000")
	if err != nil {
		t.Fatalf("request pairing: %v", err)
	}
	dev, err := srv.pairing.confirm(req.RequestID)
	if err != nil {
		t.Fatalf("confirm pairing: %v", err)
	}
	return dev
}

func TestWebSocketNeedsCredentialAndTrustedOrigin(t *testing.T) {
	for _, static := range []string{"", testToken} {
		srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", Token: static, AllowedOrigins: []string{trustedOrigin}})
		device := pairDevice(t, srv)
		_, port, _ := net.SplitHostPort(srv.WSAddr())

		for _, tc := range []struct {
			name, token, origin, host string
			want                      int
		}{
			{"loopback without a token", "", "", "", http.StatusUnauthorized},
			{"wrong token", "wrong", "", "", http.StatusUnauthorized},
			{"device token", device.Token, "", "", http.StatusSwitchingProtocols},
			{"foreign origin without a token", "", foreignOrigin, "", http.StatusForbidden},
			{"foreign origin with a token", device.Token, foreignOrigin, "", http.StatusForbidden},
			{"opaque origin with a token", device.Token, "null", "", http.StatusForbidden},
			{"another local web server with a token", device.Token, "http://localhost:3000", "", http.StatusForbidden},
			{"rebound DNS name with a token", device.Token, "http://evil.example:" + port, "evil.example:" + port, http.StatusForbidden},
			{"the server's own address as origin", device.Token, "http://" + srv.WSAddr(), "", http.StatusForbidden},
			{"trusted origin without a token", "", trustedOrigin, "", http.StatusUnauthorized},
			{"trusted origin with a token", device.Token, trustedOrigin, "", http.StatusSwitchingProtocols},
		} {
			for _, path := range []string{client.WSPathRPC, client.WSPathData} {
				header := http.Header{}
				if tc.origin != "" {
					header.Set("Origin", tc.origin)
				}
				if tc.token != "" {
					header.Set("Authorization", "Bearer "+tc.token)
				}
				_, status, body := dialRaw(t, srv, path, header, tc.host)
				if status != tc.want {
					t.Errorf("static token %q, %s, %s: status %d %q, want %d", static, path, tc.name, status, body, tc.want)
				}
				// Browsers can send the token only in the query.
				if tc.token != "" {
					header.Del("Authorization")
					if _, status, body = dialRaw(t, srv, path+"?token="+tc.token, header, tc.host); status != tc.want {
						t.Errorf("static token %q, %s, %s in the query: status %d %q, want %d", static, path, tc.name, status, body, tc.want)
					}
				}
			}
		}

		want := http.StatusUnauthorized
		if static != "" {
			want = http.StatusSwitchingProtocols
		}
		if _, status, _ := dialRaw(t, srv, client.WSPathRPC, http.Header{"Authorization": {"Bearer " + testToken}}, ""); status != want {
			t.Errorf("static token %q: status %d for that token, want %d", static, status, want)
		}
	}
}

func TestRefusalSaysWhatToDo(t *testing.T) {
	srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := client.Dial(ctx, "ws://"+srv.WSAddr(), client.DialOptions{})
	if err == nil {
		t.Fatal("WebSocket dial without a token succeeded")
	}
	tcp, tcpErr := client.Dial(ctx, "tcp://"+srv.TCPAddr(), client.DialOptions{})
	if tcpErr != nil {
		t.Fatalf("dial tcp: %v", tcpErr)
	}
	defer tcp.Close()
	_, tcpErr = tcp.ListSessions(ctx)
	if tcpErr == nil {
		t.Fatal("TCP request without a token succeeded")
	}
	for _, msg := range []string{err.Error(), tcpErr.Error()} {
		for _, want := range []string{"authentication required", "WEFT_TOKEN", "pair", "Unix socket"} {
			if !strings.Contains(msg, want) {
				t.Errorf("refusal %q does not mention %q", msg, want)
			}
		}
	}

	if _, _, body := dialRaw(t, srv, client.WSPathRPC, http.Header{"Origin": {foreignOrigin}}, ""); !strings.Contains(body, "--allow-origin") {
		t.Errorf("refused origin: %q does not mention --allow-origin", body)
	}
}

func TestTCPNeedsCredential(t *testing.T) {
	for _, static := range []string{"", testToken} {
		srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", Token: static})
		device := pairDevice(t, srv)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		for _, token := range []string{"", "wrong"} {
			for _, method := range []string{client.MethodSessionCreate, client.MethodBootstrap, client.MethodWhoAmI} {
				raw, err := net.Dial("tcp", srv.TCPAddr())
				if err != nil {
					t.Fatal(err)
				}
				msg, _ := protocol.NewRequest("1", method, "", map[string]any{"token": token, "create_if_missing": true})
				if err := protocol.WriteMessage(raw, msg); err != nil {
					t.Fatal(err)
				}
				resp, err := protocol.ReadMessage(bufio.NewReader(raw))
				_ = raw.Close()
				if err != nil {
					t.Fatalf("%s: %v", method, err)
				}
				if resp.Error == nil || resp.Error.Code != protocol.ErrCodePermissionDenied {
					t.Errorf("static token %q: %s with token %q answered %+v, want permission_denied", static, method, token, resp)
				}
			}
			if frame := dataHandshake(t, srv, token); !strings.Contains(frame, "authentication") {
				t.Errorf("static token %q: data stream with token %q answered %q", static, token, frame)
			}
		}
		if n := srv.Status().SessionCount; n != 0 {
			t.Errorf("static token %q: %d sessions created without a credential", static, n)
		}

		tokens := []string{device.Token}
		if static != "" {
			tokens = append(tokens, static)
		}
		for _, token := range tokens {
			// The first request of a client need not be bootstrap: the CLI asks right away for what it needs.
			c, err := client.Dial(ctx, "tcp://"+srv.TCPAddr(), client.DialOptions{Token: token})
			if err != nil {
				t.Fatalf("static token %q: dial tcp with a valid token: %v", static, err)
			}
			if _, err := c.ListSessions(ctx); err != nil {
				t.Errorf("static token %q: list sessions with a valid token: %v", static, err)
			}
			_ = c.Close()
			if frame := dataHandshake(t, srv, token); !strings.Contains(frame, "ticket") {
				t.Errorf("static token %q: data stream with a valid token answered %q, want an unknown ticket", static, frame)
			}
		}
		if _, err := client.Dial(ctx, "tcp://"+srv.TCPAddr(), client.DialOptions{Token: "wrong"}); err == nil {
			t.Errorf("static token %q: dial tcp with a wrong token succeeded", static)
		}
	}
}

func dataHandshake(t *testing.T, srv *Server, token string) string {
	t.Helper()
	conn, err := net.Dial("tcp", srv.TCPAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := client.WriteDataHandshake(conn, client.DataHandshake{Ticket: "none", Token: token}); err != nil {
		t.Fatal(err)
	}
	_, payload, err := protocol.ReadFrame(bufio.NewReader(conn))
	if err != nil {
		t.Fatalf("read data frame: %v", err)
	}
	return string(payload)
}

// Broadcast events carry the pairing secret, so a connection that has not authenticated must not get them.
func TestTCPSendsNoEventsBeforeAuthentication(t *testing.T) {
	srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0"})
	conn, err := net.Dial("tcp", srv.TCPAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	msg, _ := protocol.NewRequest("1", client.MethodWhoAmI, "", nil)
	if err := protocol.WriteMessage(conn, msg); err != nil {
		t.Fatal(err)
	}
	if _, err := protocol.ReadMessage(reader); err != nil {
		t.Fatal(err)
	}
	if n := srv.Status().ClientCount; n != 0 {
		t.Errorf("%d clients listed, want none", n)
	}

	if _, err := srv.rpcPairingOpen(nil); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if got, err := protocol.ReadMessage(reader); err == nil {
		raw, _ := json.Marshal(got)
		t.Fatalf("unauthenticated connection received %s", raw)
	}
}

func TestHTTPEndpointsWithoutCredential(t *testing.T) {
	srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", Token: testToken, AllowedOrigins: []string{trustedOrigin}})
	do := func(method, path, origin, token, body string) (*http.Response, string) {
		req, _ := http.NewRequest(method, "http://"+srv.WSAddr()+path, strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, strings.TrimSpace(string(raw))
	}

	if resp, body := do("GET", "/healthz", "", "", ""); resp.StatusCode != http.StatusOK || body != `{"running":true}` {
		t.Errorf("health without a token: %d %s", resp.StatusCode, body)
	}
	if _, body := do("GET", "/healthz", "", testToken, ""); !strings.Contains(body, srv.SocketPath()) {
		t.Errorf("health with a token lacks details: %s", body)
	}

	for _, path := range []string{"/healthz", "/pair/request", "/pair/poll?request_id=x"} {
		for _, method := range []string{"GET", "POST", "OPTIONS"} {
			resp, body := do(method, path, foreignOrigin, testToken, "{}")
			if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s %s from a foreign origin: %d %s", method, path, resp.StatusCode, body)
			}
		}
		resp, _ := do("OPTIONS", path, trustedOrigin, "", "")
		if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != trustedOrigin {
			t.Errorf("preflight of %s from the trusted origin: %d %v", path, resp.StatusCode, resp.Header)
		}
	}
}

func TestPairingCodeGuessesAreLimited(t *testing.T) {
	srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := srv.pairing.open(srv.WSAddr(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	digits := protocol.NormalizePairingCode(sess.Code)
	for i := range maxPairingCodeGuesses {
		guess := fmt.Sprintf("%06d", i)
		if guess == digits {
			guess = "999999"
		}
		if _, err := client.RequestPairing(ctx, sess.Endpoint, protocol.PairRequestPayload{Code: guess}); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("guess %d: %v, want 403", i, err)
		}
	}
	if _, err := client.RequestPairing(ctx, sess.Endpoint, protocol.PairRequestPayload{Code: sess.Code}); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("right code after too many guesses: %v, want 429", err)
	}

	// Guessing must not keep the user from pairing through the QR code.
	parsed, err := protocol.ParsePairingURI(sess.PairingURI)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.RequestPairing(ctx, sess.Endpoint, protocol.PairRequestPayload{ChallengeID: parsed.ChallengeID, Secret: parsed.Secret, Code: parsed.Code}); err != nil {
		t.Fatalf("QR code after too many guesses: %v", err)
	}

	if sess, err = srv.pairing.open(srv.WSAddr(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RequestPairing(ctx, sess.Endpoint, protocol.PairRequestPayload{Code: sess.Code}); err != nil {
		t.Fatalf("code of a new pairing session: %v", err)
	}
}

func TestUnixSocketNeedsNoCredential(t *testing.T) {
	srv := startTestServer(t, Options{WSAddr: "127.0.0.1:0", Token: testToken})
	info, err := os.Stat(srv.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("socket mode %o, want 600", perm)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, "unix://"+srv.SocketPath(), client.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.CreateSession(ctx, client.CreateSessionParams{Label: "local"}); err != nil {
		t.Fatalf("create session: %v", err)
	}
}

func TestAllowedOriginsAreChecked(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Weft.Example.com/": "https://weft.example.com",
		"https://weft.example:443":  "https://weft.example",
		"http://localhost:8080":     "http://localhost:8080",
		"http://[::1]:80":           "http://[::1]",
	} {
		if got, err := normalizeOrigin(raw); err != nil || got != want {
			t.Errorf("normalizeOrigin(%q) = %q, %v, want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"*", "null", "", "weft.example.com", "https://", "https://weft.example.com/app"} {
		if _, err := New(Options{AllowedOrigins: []string{raw}}); err == nil {
			t.Errorf("New accepted the origin %q", raw)
		}
	}
}
