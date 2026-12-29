package server

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Every TCP and WebSocket connection must present a token, also from this computer: a loopback address proves nothing about who connects, since other users, web pages and reverse proxies have it too. The Unix socket and SSH need none, as the operating system already decides who may use them.

var (
	errNoToken  = errors.New("authentication required: pair this device, or pass the server's token with --token or WEFT_TOKEN. On the server's own computer, use its Unix socket, which needs no token")
	errBadToken = errors.New("invalid authentication token: check it, or pair this device again")
)

// authenticate accepts the server's static token and those of paired devices, and returns the ID of the device a token belongs to.
func (s *Server) authenticate(tok string) (deviceID string, err error) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", errNoToken
	}
	if s.opts.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.opts.Token)) == 1 {
		return "", nil
	}
	if dev, ok := s.pairing.matchToken(tok); ok {
		return dev.DeviceID, nil
	}
	return "", errBadToken
}

// authorize lets a connection in that has not authenticated yet, which only TCP connections can be. The server lists it as a client, and sends it events, from then on.
func (s *Server) authorize(cc *clientConn, tok string) error {
	if cc == nil || cc.authed {
		return nil
	}
	deviceID, err := s.authenticate(tok)
	if err != nil {
		return protocol.NewRPCError(protocol.ErrCodePermissionDenied, err.Error(), nil)
	}
	s.mu.Lock()
	cc.authed = true
	cc.deviceID = deviceID
	s.registerClientLocked(cc)
	s.mu.Unlock()
	return nil
}

func (s *Server) authenticateHTTP(r *http.Request) (deviceID string, err error) {
	tok, ok := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
	if !ok {
		// Browsers cannot set headers on a WebSocket.
		tok = r.URL.Query().Get("token")
	}
	return s.authenticate(tok)
}

// guardOrigin refuses requests of web pages, which browsers mark with their origin, unless the user trusts that origin. The server serves no pages itself, so not even its own address is trusted: a page can take that on by pointing its DNS name here.
func (s *Server) guardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		if origin := r.Header.Get("Origin"); origin != "" {
			if !slices.Contains(s.origins, strings.ToLower(origin)) {
				http.Error(w, fmt.Sprintf("web pages from %q may not connect: start the server with --allow-origin and that origin to trust them", origin), http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// normalizeOrigin returns an origin as browsers write it.
func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid allowed origin %q: want scheme://host[:port], such as https://weft.example.com", raw)
	}
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host, nil
}
