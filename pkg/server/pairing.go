package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

const (
	defaultPairingTTL          = 5 * time.Minute
	maxPairingTTL              = 30 * time.Minute
	pairingTokenRetrievalTTL   = 60 * time.Second
	pairingPollRetention       = 10 * time.Minute
	maxPairingHTTPRequestBytes = 64 * 1024
)

type activePairingSession struct {
	session    protocol.PairingSession
	secret     string
	codeDigits string
}

type pairPollRecord struct {
	request        protocol.PendingPairRequest
	status         string
	deviceID       string
	token          string
	endpoint       string
	hostName       string
	errMsg         string
	sessionExpires time.Time
	tokenExpiresAt time.Time
	updatedAt      time.Time
}

type pairingManager struct {
	mu       sync.Mutex
	stateDir string
	devices  map[string]protocol.PairedDevice
	active   *activePairingSession
	pending  *protocol.PendingPairRequest
	polls    map[string]*pairPollRecord
}

func newPairingManager(stateDir string) *pairingManager {
	m := &pairingManager{
		stateDir: strings.TrimSpace(stateDir),
		devices:  make(map[string]protocol.PairedDevice),
		polls:    make(map[string]*pairPollRecord),
	}
	m.load()
	return m
}

func (m *pairingManager) filePath() string {
	if m.stateDir == "" {
		return ""
	}
	return filepath.Join(m.stateDir, "paired_devices.json")
}

func (m *pairingManager) load() {
	path := m.filePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var list []protocol.PairedDevice
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, dev := range list {
		if dev.DeviceID != "" && dev.Token != "" {
			m.devices[dev.DeviceID] = dev
		}
	}
}

func (m *pairingManager) saveLocked() error {
	path := m.filePath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	list := make([]protocol.PairedDevice, 0, len(m.devices))
	for _, d := range m.devices {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].PairedAt.Equal(list[j].PairedAt) {
			return list[i].DeviceID < list[j].DeviceID
		}
		return list[i].PairedAt.Before(list[j].PairedAt)
	})
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (m *pairingManager) expireActiveLocked(now time.Time) bool {
	if m.active == nil || !now.After(m.active.session.ExpiresAt) {
		return false
	}
	if m.pending != nil {
		if rec, ok := m.polls[m.pending.RequestID]; ok && rec.status == protocol.PairStatusPending {
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing session expired"
			rec.updatedAt = now
		}
	}
	m.active = nil
	m.pending = nil
	return true
}

func (m *pairingManager) open(wsAddr string, ttl time.Duration) (protocol.PairingSession, error) {
	if ttl <= 0 {
		ttl = defaultPairingTTL
	}
	if ttl > maxPairingTTL {
		ttl = maxPairingTTL
	}

	challengeID, err := randomHex(16)
	if err != nil {
		return protocol.PairingSession{}, fmt.Errorf("generate pairing challenge: %w", err)
	}
	secret, err := randomHex(32)
	if err != nil {
		return protocol.PairingSession{}, fmt.Errorf("generate pairing secret: %w", err)
	}
	codeDigits, err := randomSixDigitCode()
	if err != nil {
		return protocol.PairingSession{}, fmt.Errorf("generate pairing code: %w", err)
	}
	formattedCode := protocol.FormatPairingCode(codeDigits)

	primary, alts := BestLANEndpoint(wsAddr)
	hostName, _ := os.Hostname()
	now := time.Now().UTC()
	sess := protocol.PairingSession{
		ChallengeID:  challengeID,
		Code:         formattedCode,
		Endpoint:     primary,
		AltEndpoints: alts,
		HostName:     hostName,
		PairingURI:   protocol.FormatPairingURI(primary, challengeID, secret, formattedCode, hostName),
		OpenedAt:     now,
		ExpiresAt:    now.Add(ttl),
	}

	m.mu.Lock()
	if m.pending != nil {
		if rec, ok := m.polls[m.pending.RequestID]; ok && rec.status == protocol.PairStatusPending {
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing session replaced"
			rec.updatedAt = now
		}
	}
	m.active = &activePairingSession{
		session:    sess,
		secret:     secret,
		codeDigits: codeDigits,
	}
	m.pending = nil
	m.mu.Unlock()

	return sess, nil
}

func (m *pairingManager) status(wsAddr string) (protocol.PairingStatus, bool) {
	now := time.Now().UTC()
	primary, _ := BestLANEndpoint(wsAddr)

	m.mu.Lock()
	expired := m.expireActiveLocked(now)
	st := protocol.PairingStatus{
		Open:        m.active != nil,
		WSAddr:      wsAddr,
		LANEndpoint: primary,
		Devices:     m.publicDevicesLocked(),
	}
	if m.active != nil {
		cp := m.active.session
		if len(cp.AltEndpoints) > 0 {
			cp.AltEndpoints = append([]string(nil), cp.AltEndpoints...)
		}
		st.Session = &cp
	}
	if m.pending != nil {
		cp := *m.pending
		st.Pending = &cp
	}
	m.mu.Unlock()
	return st, expired
}

func (m *pairingManager) publicDevicesLocked() []protocol.PairedDevice {
	list := make([]protocol.PairedDevice, 0, len(m.devices))
	for _, d := range m.devices {
		list = append(list, d.Redacted())
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].PairedAt.Equal(list[j].PairedAt) {
			return list[i].DeviceID < list[j].DeviceID
		}
		return list[i].PairedAt.Before(list[j].PairedAt)
	})
	return list
}

func (m *pairingManager) listDevices() []protocol.PairedDevice {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.publicDevicesLocked()
}

func (m *pairingManager) submitRequest(payload protocol.PairRequestPayload, remoteAddr string) (protocol.PairRequestResponse, protocol.PendingPairRequest, int, bool, error) {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	expired := m.expireActiveLocked(now)
	if m.active == nil {
		if expired {
			return protocol.PairRequestResponse{}, protocol.PendingPairRequest{}, http.StatusForbidden, true, fmt.Errorf("pairing session expired")
		}
		return protocol.PairRequestResponse{}, protocol.PendingPairRequest{}, http.StatusNotFound, false, fmt.Errorf("pairing is not open")
	}

	authorized := false
	if payload.ChallengeID != "" && payload.Secret != "" {
		if subtle.ConstantTimeCompare([]byte(payload.ChallengeID), []byte(m.active.session.ChallengeID)) == 1 &&
			subtle.ConstantTimeCompare([]byte(payload.Secret), []byte(m.active.secret)) == 1 {
			authorized = true
		}
	}
	if !authorized && strings.TrimSpace(payload.Code) != "" {
		norm := protocol.NormalizePairingCode(payload.Code)
		if len(norm) == len(m.active.codeDigits) &&
			subtle.ConstantTimeCompare([]byte(norm), []byte(m.active.codeDigits)) == 1 {
			authorized = true
		}
	}
	if !authorized {
		return protocol.PairRequestResponse{}, protocol.PendingPairRequest{}, http.StatusForbidden, false, fmt.Errorf("invalid pairing credentials")
	}

	reqID, err := randomHex(16)
	if err != nil {
		return protocol.PairRequestResponse{}, protocol.PendingPairRequest{}, http.StatusInternalServerError, false, fmt.Errorf("generate request id: %w", err)
	}
	reqID = "pairreq:" + reqID

	devName := strings.TrimSpace(payload.DeviceName)
	if devName == "" {
		devName = "Mobile Device"
	}
	platform := strings.TrimSpace(payload.Platform)

	pending := protocol.PendingPairRequest{
		RequestID:   reqID,
		DeviceName:  devName,
		Platform:    platform,
		Code:        m.active.session.Code,
		RemoteAddr:  remoteAddr,
		RequestedAt: now,
	}

	if m.pending != nil {
		if prev, ok := m.polls[m.pending.RequestID]; ok && prev.status == protocol.PairStatusPending {
			prev.status = protocol.PairStatusExpired
			prev.errMsg = "superseded by newer pairing request"
			prev.updatedAt = now
		}
	}

	m.pending = &pending
	m.polls[reqID] = &pairPollRecord{
		request:        pending,
		status:         protocol.PairStatusPending,
		endpoint:       m.active.session.Endpoint,
		hostName:       m.active.session.HostName,
		sessionExpires: m.active.session.ExpiresAt,
		updatedAt:      now,
	}

	resp := protocol.PairRequestResponse{
		RequestID: reqID,
		Code:      m.active.session.Code,
		HostName:  m.active.session.HostName,
		Endpoint:  m.active.session.Endpoint,
	}
	return resp, pending, http.StatusOK, false, nil
}

func (m *pairingManager) poll(requestID string) (protocol.PairPollResponse, bool) {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	expired := m.expireActiveLocked(now)
	rec, ok := m.polls[strings.TrimSpace(requestID)]
	if !ok {
		return protocol.PairPollResponse{
			Status: protocol.PairStatusExpired,
			Error:  "pairing request not found or expired",
		}, expired
	}

	if rec.status == protocol.PairStatusPending && !rec.sessionExpires.IsZero() && now.After(rec.sessionExpires) {
		rec.status = protocol.PairStatusExpired
		rec.errMsg = "pairing session expired"
		rec.updatedAt = now
	}

	if rec.status == protocol.PairStatusApproved {
		if !rec.tokenExpiresAt.IsZero() && now.After(rec.tokenExpiresAt) {
			rec.token = ""
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing token retrieval window expired"
			rec.updatedAt = now
		}
	}

	return protocol.PairPollResponse{
		Status:   rec.status,
		DeviceID: rec.deviceID,
		Token:    rec.token,
		Endpoint: rec.endpoint,
		HostName: rec.hostName,
		Error:    rec.errMsg,
	}, expired
}

func (m *pairingManager) confirm(requestID string) (protocol.PairedDevice, error) {
	now := time.Now().UTC()
	tokenBytes, err := randomHex(32)
	if err != nil {
		return protocol.PairedDevice{}, fmt.Errorf("generate device token: %w", err)
	}
	mintedToken := "weft_" + tokenBytes

	m.mu.Lock()
	defer m.mu.Unlock()

	m.expireActiveLocked(now)

	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		if m.pending == nil {
			return protocol.PairedDevice{}, protocol.NewRPCError(protocol.ErrCodeNotFound, "no pending pairing request", nil)
		}
		reqID = m.pending.RequestID
	}

	rec, ok := m.polls[reqID]
	if !ok {
		return protocol.PairedDevice{}, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("pairing request %q not found", reqID), nil)
	}
	if rec.status != protocol.PairStatusPending {
		return protocol.PairedDevice{}, protocol.NewRPCError(protocol.ErrCodeConflict, fmt.Sprintf("pairing request %q is %s", reqID, rec.status), nil)
	}
	if !rec.sessionExpires.IsZero() && now.After(rec.sessionExpires) {
		rec.status = protocol.PairStatusExpired
		rec.errMsg = "pairing session expired"
		rec.updatedAt = now
		return protocol.PairedDevice{}, protocol.NewRPCError(protocol.ErrCodeConflict, "pairing session expired", nil)
	}

	dev := protocol.PairedDevice{
		DeviceID: protocol.NewDeviceID(),
		Name:     rec.request.DeviceName,
		Platform: rec.request.Platform,
		Token:    mintedToken,
		PairedAt: now,
		LastSeen: now,
	}
	m.devices[dev.DeviceID] = dev
	if err := m.saveLocked(); err != nil {
		delete(m.devices, dev.DeviceID)
		return protocol.PairedDevice{}, protocol.NewRPCError(protocol.ErrCodeInternal, fmt.Sprintf("persist paired device: %v", err), nil)
	}

	rec.status = protocol.PairStatusApproved
	rec.deviceID = dev.DeviceID
	rec.token = mintedToken
	rec.tokenExpiresAt = now.Add(pairingTokenRetrievalTTL)
	rec.updatedAt = now

	// Close the single-use pairing session after successful confirmation.
	m.pending = nil
	m.active = nil

	return dev, nil
}

func (m *pairingManager) reject(requestID string) (string, error) {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	m.expireActiveLocked(now)

	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		if m.pending == nil {
			return "", protocol.NewRPCError(protocol.ErrCodeNotFound, "no pending pairing request", nil)
		}
		reqID = m.pending.RequestID
	}

	rec, ok := m.polls[reqID]
	if !ok {
		return "", protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("pairing request %q not found", reqID), nil)
	}
	if rec.status != protocol.PairStatusPending {
		return "", protocol.NewRPCError(protocol.ErrCodeConflict, fmt.Sprintf("pairing request %q is %s", reqID, rec.status), nil)
	}

	rec.status = protocol.PairStatusRejected
	rec.errMsg = "pairing request rejected"
	rec.updatedAt = now

	if m.pending != nil && m.pending.RequestID == reqID {
		m.pending = nil
	}
	return reqID, nil
}

func (m *pairingManager) closeSession() bool {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	wasOpen := m.active != nil
	if m.pending != nil {
		if rec, ok := m.polls[m.pending.RequestID]; ok && rec.status == protocol.PairStatusPending {
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing session closed"
			rec.updatedAt = now
		}
	}
	m.active = nil
	m.pending = nil
	return wasOpen
}

func (m *pairingManager) removeDevice(deviceID string) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "device_id is required", nil)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.devices[deviceID]; !ok {
		return protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("device %q not found", deviceID), nil)
	}
	delete(m.devices, deviceID)
	if err := m.saveLocked(); err != nil {
		return protocol.NewRPCError(protocol.ErrCodeInternal, fmt.Sprintf("persist paired devices: %v", err), nil)
	}
	// Clear any cached poll tokens belonging to the revoked device.
	for _, rec := range m.polls {
		if rec.deviceID == deviceID {
			rec.token = ""
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "device removed"
		}
	}
	return nil
}

func (m *pairingManager) matchToken(tok string) (protocol.PairedDevice, bool) {
	if tok == "" {
		return protocol.PairedDevice{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	var matched *protocol.PairedDevice
	for id, dev := range m.devices {
		if dev.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(dev.Token)) == 1 {
			dev.LastSeen = time.Now().UTC()
			m.devices[id] = dev
			cp := dev
			matched = &cp
			break
		}
	}
	if matched == nil {
		return protocol.PairedDevice{}, false
	}
	_ = m.saveLocked()
	return *matched, true
}

func (m *pairingManager) deviceName(deviceID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if dev, ok := m.devices[deviceID]; ok {
		return dev.Name
	}
	return ""
}

func (m *pairingManager) gcExpired() bool {
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	expired := m.expireActiveLocked(now)
	for id, rec := range m.polls {
		if rec.status == protocol.PairStatusPending && !rec.sessionExpires.IsZero() && now.After(rec.sessionExpires) {
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing session expired"
			rec.updatedAt = now
		}
		if rec.status == protocol.PairStatusApproved && !rec.tokenExpiresAt.IsZero() && now.After(rec.tokenExpiresAt) {
			rec.token = ""
			rec.status = protocol.PairStatusExpired
			rec.errMsg = "pairing token retrieval window expired"
			rec.updatedAt = now
		}
		if rec.status != protocol.PairStatusPending && now.Sub(rec.updatedAt) > pairingPollRetention {
			delete(m.polls, id)
		}
	}
	return expired
}

// BestLANEndpoint inspects local network interfaces to choose the best reachable
// WebSocket endpoint ("ws://<ip>:<port>") for the given listen address.
// If listenAddr is bound to a specific non-unspecified host (e.g. 127.0.0.1:0 or
// 192.168.1.10:7502), that exact host is preserved so clients can reach it.
// For wildcard listeners (":7502", "0.0.0.0:7502", "[::]:7502"), active
// non-loopback IPv4 addresses are ranked preferring RFC1918 LAN addresses
// (192.168.x.x, 10.x.x.x, 172.16-31.x.x), then Tailscale (100.64.0.0/10),
// falling back to 127.0.0.1.
func BestLANEndpoint(listenAddr string) (primary string, alts []string) {
	listenAddr = strings.TrimSpace(listenAddr)
	if listenAddr == "" {
		return "", nil
	}
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		return "", nil
	}
	host = strings.TrimSpace(host)
	if host != "" && host != "0.0.0.0" && host != "::" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsUnspecified() {
			return "ws://" + net.JoinHostPort(host, port), nil
		}
	}

	type candidate struct {
		ip   string
		rank int
	}
	seen := make(map[string]struct{})
	var candidates []candidate

	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				ip4 := ip.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsLinkLocalMulticast() || ip4.IsUnspecified() {
					continue
				}
				s := ip4.String()
				if _, dup := seen[s]; dup {
					continue
				}
				seen[s] = struct{}{}
				candidates = append(candidates, candidate{ip: s, rank: lanIPv4Rank(iface.Name, ip4)})
			}
		}
	}

	if len(candidates) == 0 {
		return "ws://" + net.JoinHostPort("127.0.0.1", port), nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		return candidates[i].ip < candidates[j].ip
	})

	primary = "ws://" + net.JoinHostPort(candidates[0].ip, port)
	if len(candidates) > 1 {
		alts = make([]string, 0, len(candidates)-1)
		for _, c := range candidates[1:] {
			alts = append(alts, "ws://"+net.JoinHostPort(c.ip, port))
		}
	}
	return primary, alts
}

func isVirtualInterface(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{"bridge", "vmnet", "veth", "docker", "br-", "virbr", "feth", "anpi", "awdl", "llw", "ap", "utun", "tun", "tap", "wg"} {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}
	return false
}

func lanIPv4Rank(ifaceName string, ip4 net.IP) int {
	ipRank := 4
	switch {
	case ip4[0] == 192 && ip4[1] == 168:
		ipRank = 0
	case ip4[0] == 10:
		ipRank = 1
	case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
		ipRank = 2
	case ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127:
		// Tailscale / CGNAT 100.64.0.0/10
		ipRank = 3
	}
	// Prefer physical Wi-Fi/Ethernet interfaces (en0, wlan0, eth0) over virtual bridges/tunnels.
	ifacePenalty := 0
	if isVirtualInterface(ifaceName) {
		// Keep Tailscale utun ahead of random virtual bridges if Tailscale IP.
		if ipRank == 3 {
			ifacePenalty = 5
		} else {
			ifacePenalty = 10
		}
	} else if strings.EqualFold(ifaceName, "en0") {
		ifacePenalty = -1
	}
	return ifacePenalty*10 + ipRank
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func randomSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// --- Server Auth, HTTP Handlers & RPC Handlers for Pairing ---

// validateAuthToken validates a bearer token against the server's static token
// and persisted paired device tokens. For paired devices, it returns the
// matching deviceID and updates LastSeen.
func (s *Server) validateAuthToken(tok string) (deviceID string, ok bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", false
	}
	if s.opts.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.opts.Token)) == 1 {
		return "", true
	}
	if s.pairing != nil {
		if dev, matched := s.pairing.matchToken(tok); matched {
			return dev.DeviceID, true
		}
	}
	return "", false
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	remoteAddr = strings.TrimSpace(remoteAddr)
	if remoteAddr == "" || remoteAddr == "stdio" {
		return true
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	if idx := strings.IndexByte(host, '%'); idx >= 0 {
		host = host[:idx]
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) disconnectDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	var cancels []func()
	var closers []io.Closer

	s.mu.Lock()
	for _, cc := range s.clients {
		if cc.deviceID == deviceID && cc.cancel != nil {
			cancels = append(cancels, cc.cancel)
		}
	}
	if set, ok := s.deviceDataConns[deviceID]; ok {
		for c := range set {
			closers = append(closers, c)
		}
		delete(s.deviceDataConns, deviceID)
	}
	s.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, c := range closers {
		_ = c.Close()
	}
}

func (s *Server) trackDeviceDataConn(deviceID string, c io.Closer) func() {
	if deviceID == "" || c == nil {
		return func() {}
	}
	s.mu.Lock()
	set := s.deviceDataConns[deviceID]
	if set == nil {
		set = make(map[io.Closer]struct{})
		s.deviceDataConns[deviceID] = set
	}
	set[c] = struct{}{}
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		if set := s.deviceDataConns[deviceID]; set != nil {
			delete(set, c)
			if len(set) == 0 {
				delete(s.deviceDataConns, deviceID)
			}
		}
		s.mu.Unlock()
	}
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var payload protocol.PairRequestPayload
	dec := json.NewDecoder(io.LimitReader(r.Body, maxPairingHTTPRequestBytes))
	if err := dec.Decode(&payload); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid json payload: %v", err)})
		return
	}

	resp, pending, statusCode, expired, err := s.pairing.submitRequest(payload, r.RemoteAddr)
	if expired {
		s.publishEvent(protocol.Event{Type: protocol.EventPairingClosed})
	}
	if err != nil {
		writeJSONResponse(w, statusCode, map[string]string{"error": err.Error()})
		return
	}

	raw, _ := json.Marshal(pending)
	s.publishEvent(protocol.Event{
		Type: protocol.EventPairingRequested,
		Data: raw,
	})
	writeJSONResponse(w, http.StatusOK, resp)
}

func (s *Server) handlePairPoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResponse(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	reqID := strings.TrimSpace(r.URL.Query().Get("request_id"))
	if reqID == "" {
		writeJSONResponse(w, http.StatusBadRequest, map[string]string{"error": "request_id query parameter is required"})
		return
	}
	resp, expired := s.pairing.poll(reqID)
	if expired {
		s.publishEvent(protocol.Event{Type: protocol.EventPairingClosed})
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

// --- Pairing RPC Handlers ---

func (s *Server) rpcPairingOpen(params map[string]any) (*protocol.PairingSession, error) {
	var ttl time.Duration
	if raw := strings.TrimSpace(stringArg(params, "ttl")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid ttl %q", raw), nil)
		}
		ttl = d
	} else if secs := intArg(params, "ttl_seconds"); secs > 0 {
		ttl = time.Duration(secs) * time.Second
	}

	sess, err := s.pairing.open(s.wsAddr, ttl)
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	raw, _ := json.Marshal(sess)
	s.publishEvent(protocol.Event{
		Type: protocol.EventPairingOpened,
		Data: raw,
	})
	return &sess, nil
}

func (s *Server) rpcPairingStatus() *protocol.PairingStatus {
	st, expired := s.pairing.status(s.wsAddr)
	if expired {
		s.publishEvent(protocol.Event{Type: protocol.EventPairingClosed})
	}
	return &st
}

func (s *Server) rpcPairingConfirm(params map[string]any) (*protocol.PairedDevice, error) {
	reqID := stringArg(params, "request_id")
	dev, err := s.pairing.confirm(reqID)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(dev.Redacted())
	s.publishEvent(protocol.Event{
		Type: protocol.EventPairingConfirmed,
		Data: raw,
	})
	return &dev, nil
}

func (s *Server) rpcPairingReject(params map[string]any) (any, error) {
	reqID := stringArg(params, "request_id")
	rejectedID, err := s.pairing.reject(reqID)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(map[string]string{"request_id": rejectedID})
	s.publishEvent(protocol.Event{
		Type: protocol.EventPairingRejected,
		Data: raw,
	})
	return map[string]any{"rejected": rejectedID}, nil
}

func (s *Server) rpcPairingClose() any {
	wasOpen := s.pairing.closeSession()
	if wasOpen {
		s.publishEvent(protocol.Event{Type: protocol.EventPairingClosed})
	}
	return map[string]any{"closed": true}
}

func (s *Server) rpcPairingList() []protocol.PairedDevice {
	return s.pairing.listDevices()
}

func (s *Server) rpcPairingRemove(params map[string]any) (any, error) {
	deviceID := strings.TrimSpace(stringArg(params, "device_id"))
	if err := s.pairing.removeDevice(deviceID); err != nil {
		return nil, err
	}
	s.disconnectDevice(deviceID)
	raw, _ := json.Marshal(map[string]string{"device_id": deviceID})
	s.publishEvent(protocol.Event{
		Type: protocol.EventPairingRemoved,
		Data: raw,
	})
	return map[string]any{"removed": deviceID}, nil
}
