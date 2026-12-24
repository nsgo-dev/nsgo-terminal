package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultPairSessionTTL = 5 * time.Minute

// SavedPairedHost stores a previously paired desktop Weft host and its bearer token
// in cross-platform NSGo app storage (iOS, Android, macOS, Windows, Linux, Web).
type SavedPairedHost struct {
	DeviceID string    `json:"device_id"`
	Name     string    `json:"name"`
	Endpoint string    `json:"endpoint"`
	Token    string    `json:"token"`
	PairedAt time.Time `json:"paired_at"`
}

func (s *Store) isDesktopEnv() bool {
	if s.cx == nil {
		return true
	}
	return core.Untracked(s.cx, s.cx.Env().Desktop)
}

func (s *Store) clientBackend() *ClientBackend {
	s.mu.Lock()
	b := s.backend
	s.mu.Unlock()
	cb, _ := b.(*ClientBackend)
	return cb
}

// IsRemoteConnected reports whether the Store is actively connected to a remote/daemon Weft server.
func (s *Store) IsRemoteConnected() bool {
	cb := s.clientBackend()
	return cb != nil && cb.Connected()
}

// OpenPairModal opens the desktop QR Pairing modal and automatically starts a pairing
// session on the connected Weft server if none is currently open.
func (s *Store) OpenPairModal() {
	s.PaletteOpen.Set(false)
	s.SettingsOpen.Set(false)
	s.PairingError.Set("")
	s.PairModalOpen.Set(true)

	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		if core.Untracked(s.cx, s.PairingStatus.Get) == nil {
			s.PairingError.Set("Connect to a " + s.AppName() + " server with WebSocket enabled to pair mobile devices.")
		}
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		st, err := cb.PairingStatus(ctx)
		if err != nil {
			s.post(func() {
				s.PairingError.Set(err.Error())
			})
			return
		}
		if st.Session == nil && st.Pending == nil {
			if _, openErr := cb.PairingOpen(ctx, defaultPairSessionTTL); openErr != nil {
				s.post(func() {
					s.PairingStatus.Set(st)
					s.PairingError.Set(openErr.Error())
				})
				return
			}
			if refreshed, refErr := cb.PairingStatus(ctx); refErr == nil {
				st = refreshed
			}
		}
		s.post(func() {
			s.PairingError.Set("")
			s.PairingStatus.Set(st)
		})
	}()
}

// ClosePairModal dismisses the desktop QR Pairing modal.
func (s *Store) ClosePairModal() {
	s.PairModalOpen.Set(false)
}

// RefreshPairingStatus fetches the server's latest pairing window, pending request,
// and paired device list into PairingStatus.
func (s *Store) RefreshPairingStatus() {
	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		st, err := cb.PairingStatus(ctx)
		s.post(func() {
			if err != nil {
				s.PairingError.Set(err.Error())
				return
			}
			s.PairingError.Set("")
			s.PairingStatus.Set(st)
		})
	}()
}

// OpenPairingSession opens or regenerates a time-bounded QR pairing session on the server.
func (s *Store) OpenPairingSession() {
	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		s.PairingError.Set("Connect to a " + s.AppName() + " server with WebSocket enabled to generate a QR code.")
		return
	}
	s.PairingError.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if _, err := cb.PairingOpen(ctx, defaultPairSessionTTL); err != nil {
			s.post(func() {
				s.PairingError.Set(err.Error())
			})
			return
		}
		st, err := cb.PairingStatus(ctx)
		s.post(func() {
			if err != nil {
				s.PairingError.Set(err.Error())
				return
			}
			s.PairingError.Set("")
			s.PairingStatus.Set(st)
		})
	}()
}

// ConfirmPairing approves a pending mobile pairing request on the server.
func (s *Store) ConfirmPairing(requestID string) {
	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		dev, err := cb.PairingConfirm(ctx, requestID)
		s.post(func() {
			if err != nil {
				s.PairingError.Set(err.Error())
				return
			}
			s.PairingError.Set("")
			tr := s.Strings()
			if dev != nil && dev.Name != "" {
				s.Notify(tr.PairingApproved + ": " + dev.Name)
			} else {
				s.Notify(tr.PairingApproved)
			}
			s.RefreshPairingStatus()
		})
	}()
}

// RejectPairing declines a pending mobile pairing request on the server.
func (s *Store) RejectPairing(requestID string) {
	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		err := cb.PairingReject(ctx, requestID)
		s.post(func() {
			if err != nil {
				s.PairingError.Set(err.Error())
				return
			}
			s.PairingError.Set("")
			s.Notify(s.Strings().PairingRejected)
			s.RefreshPairingStatus()
		})
	}()
}

// RevokePairedDevice removes a paired device's authorization and closes its live sessions.
func (s *Store) RevokePairedDevice(deviceID string) {
	cb := s.clientBackend()
	if cb == nil || !cb.Connected() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		err := cb.PairingRemove(ctx, deviceID)
		s.post(func() {
			if err != nil {
				s.PairingError.Set(err.Error())
				return
			}
			s.PairingError.Set("")
			s.RefreshPairingStatus()
		})
	}()
}

// SavePairedHost inserts or updates a paired desktop host in both the reactive signal
// and NSGo persistent app storage.
func (s *Store) SavePairedHost(host SavedPairedHost) {
	host.Endpoint = strings.TrimSpace(host.Endpoint)
	host.Name = strings.TrimSpace(host.Name)
	if host.Name == "" {
		host.Name = host.Endpoint
	}
	if host.PairedAt.IsZero() {
		host.PairedAt = time.Now().UTC()
	}

	cur := append([]SavedPairedHost(nil), core.Untracked(s.cx, s.PairedHosts.Get)...)
	replaced := false
	for i, existing := range cur {
		if (host.DeviceID != "" && existing.DeviceID == host.DeviceID) ||
			(host.Endpoint != "" && existing.Endpoint == host.Endpoint) {
			cur[i] = host
			replaced = true
			break
		}
	}
	if !replaced {
		cur = append([]SavedPairedHost{host}, cur...)
	}
	s.PairedHosts.Set(cur)
	if s.persistedHosts != nil {
		_ = s.persistedHosts.Set(cur)
	}
}

// RemovePairedHost removes a saved desktop host from local storage by DeviceID (or Endpoint).
func (s *Store) RemovePairedHost(deviceID string) {
	cur := core.Untracked(s.cx, s.PairedHosts.Get)
	kept := make([]SavedPairedHost, 0, len(cur))
	for _, h := range cur {
		if h.DeviceID != deviceID && h.Endpoint != deviceID {
			kept = append(kept, h)
		}
	}
	s.PairedHosts.Set(kept)
	if s.persistedHosts != nil {
		_ = s.persistedHosts.Set(kept)
	}
}

// ConnectRemote dials a remote Weft server with a paired device bearer token, switches
// the active backend cleanly, bootstraps live desktop sessions/windows/blocks via MirrorConn,
// and navigates mobile clients to the Terminal tab.
func (s *Store) ConnectRemote(endpoint, token, hostName string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return errors.New("empty server endpoint")
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "ws://" + endpoint
	}
	hostName = strings.TrimSpace(hostName)
	if hostName == "" {
		hostName = endpoint
	}

	s.post(func() {
		s.ConnectionStatus.Set("connecting")
		s.MobilePairError.Set("")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	cb, err := DialClientBackend(ctx, endpoint, token)
	if err != nil {
		s.post(func() {
			s.ConnectionStatus.Set("disconnected")
			s.MobilePairError.Set(err.Error())
		})
		return err
	}

	views, err := cb.Bootstrap(ctx)
	if err != nil {
		_ = cb.Close()
		s.post(func() {
			s.ConnectionStatus.Set("disconnected")
			s.MobilePairError.Set(err.Error())
		})
		return err
	}

	s.post(func() {
		s.stopAutoReconnect()
		s.setLastRemoteTarget(endpoint, token, hostName)
		s.useBackend(cb, endpoint)
		s.ConnectedHostName.Set(hostName)
		s.ConnectionStatus.Set("connected")
		s.MobilePairError.Set("")

		if len(views) > 0 {
			s.applyRemoteViews(views)
		} else {
			s.disposeAllBlocks()
			s.Sessions = nil
			s.CreateSession("Main")
		}
		s.MobileTab.Set("terminal")
		s.Notify(s.Strings().ConnectedTo + " " + hostName)
		s.bump()
	})
	return nil
}

// DisconnectRemote disconnects from the active remote Weft server and switches cleanly
// back to the local/demo backend.
func (s *Store) DisconnectRemote() {
	s.stopAutoReconnect()
	s.setLastRemoteTarget("", "", "")
	s.CancelMobilePair()
	s.disposeAllBlocks()
	s.Sessions = nil

	useDemo := s.opts.DemoMode || !s.isDesktopEnv()
	s.useBackend(s.newLocalBackend(useDemo), "local")
	s.ConnectedHostID.Set("local")
	if useDemo {
		s.ConnectedHostName.Set(s.Strings().DemoShell)
	} else {
		s.ConnectedHostName.Set(s.Strings().LocalHost)
	}
	s.ConnectionStatus.Set("disconnected")
	s.CreateSession("Main")
	s.bump()
}

// StartMobilePairURI initiates QR/link pairing against a weft://pair?... URI in the background.
func (s *Store) StartMobilePairURI(rawURI string) {
	rawURI = strings.TrimSpace(rawURI)
	if rawURI == "" {
		s.MobilePairError.Set("Enter a pairing link or host address.")
		return
	}
	parsed, parseErr := protocol.ParsePairingURI(rawURI)
	if parseErr != nil {
		s.MobilePairError.Set(parseErr.Error())
		return
	}

	ctx := s.beginMobilePair()
	deviceName, platform := s.mobileDeviceIdentity()

	go func() {
		res, err := client.PairWithURI(ctx, rawURI, deviceName, platform, func(req protocol.PairRequestResponse) {
			s.post(func() {
				s.MobilePairCode.Set(req.Code)
				host := req.HostName
				if host == "" {
					host = parsed.HostName
				}
				if host == "" {
					host = parsed.URL
				}
				s.MobilePairHost.Set(host)
			})
		})
		s.finishMobilePair(ctx, res, err, parsed.URL, parsed.HostName)
	}()
}

// StartMobilePairCode initiates manual pairing against hostPort with a 6-digit verification code.
func (s *Store) StartMobilePairCode(hostPort, code string) {
	hostPort = strings.TrimSpace(hostPort)
	code = strings.TrimSpace(code)
	if hostPort == "" {
		s.MobilePairError.Set("Enter a host address (e.g. 192.168.1.10:7502).")
		return
	}
	if protocol.NormalizePairingCode(code) == "" {
		s.MobilePairError.Set("Enter the 6-digit verification code shown on desktop.")
		return
	}
	parsed, parseErr := protocol.ParsePairingURI(hostPort)
	if parseErr != nil {
		s.MobilePairError.Set(parseErr.Error())
		return
	}

	ctx := s.beginMobilePair()
	deviceName, platform := s.mobileDeviceIdentity()

	go func() {
		res, err := client.PairWithCode(ctx, hostPort, code, deviceName, platform, func(req protocol.PairRequestResponse) {
			s.post(func() {
				s.MobilePairCode.Set(req.Code)
				host := req.HostName
				if host == "" {
					host = parsed.URL
				}
				s.MobilePairHost.Set(host)
			})
		})
		s.finishMobilePair(ctx, res, err, parsed.URL, parsed.HostName)
	}()
}

// CancelMobilePair cancels any in-flight mobile pairing request.
func (s *Store) CancelMobilePair() {
	s.mu.Lock()
	cancel := s.pairCancel
	s.pairCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.MobilePairBusy.Set(false)
	s.MobilePairCode.Set("")
	s.MobilePairHost.Set("")
}

// HandleOpenLink handles incoming weft:// deep links (e.g. from iOS/Android camera QR scans).
func (s *Store) HandleOpenLink(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if strings.HasPrefix(strings.ToLower(rawURL), "weft://pair") {
		s.MobileTab.Set("devices")
		s.StartMobilePairURI(rawURL)
	}
}

func (s *Store) beginMobilePair() context.Context {
	s.mu.Lock()
	if s.pairCancel != nil {
		s.pairCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.pairCancel = cancel
	s.mu.Unlock()

	s.MobilePairBusy.Set(true)
	s.MobilePairError.Set("")
	s.MobilePairCode.Set("")
	s.MobilePairHost.Set("")
	return ctx
}

func (s *Store) finishMobilePair(ctx context.Context, res *protocol.PairPollResponse, err error, fallbackEndpoint, fallbackHost string) {
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			s.post(func() {
				s.MobilePairBusy.Set(false)
			})
			return
		}
		s.post(func() {
			s.MobilePairBusy.Set(false)
			s.MobilePairError.Set(err.Error())
		})
		return
	}
	if res == nil || res.Status != protocol.PairStatusApproved || res.Token == "" {
		msg := "pairing did not complete"
		if res != nil && res.Error != "" {
			msg = res.Error
		}
		s.post(func() {
			s.MobilePairBusy.Set(false)
			s.MobilePairError.Set(msg)
		})
		return
	}

	endpoint := strings.TrimSpace(res.Endpoint)
	if endpoint == "" {
		endpoint = fallbackEndpoint
	}
	hostName := strings.TrimSpace(res.HostName)
	if hostName == "" {
		hostName = fallbackHost
	}
	if hostName == "" {
		hostName = endpoint
	}

	saved := SavedPairedHost{
		DeviceID: res.DeviceID,
		Name:     hostName,
		Endpoint: endpoint,
		Token:    res.Token,
		PairedAt: time.Now().UTC(),
	}
	s.post(func() {
		s.SavePairedHost(saved)
	})

	connErr := s.ConnectRemote(endpoint, res.Token, hostName)
	s.post(func() {
		s.MobilePairBusy.Set(false)
		if connErr != nil {
			s.MobilePairError.Set(fmt.Sprintf("Paired, but failed to connect: %v", connErr))
			return
		}
		s.MobilePairCode.Set("")
		s.MobilePairHost.Set("")
		s.MobilePairError.Set("")
	})
}

func (s *Store) mobileDeviceIdentity() (deviceName, platform string) {
	platform = runtime.GOOS + "/" + runtime.GOARCH
	switch runtime.GOOS {
	case "ios":
		deviceName = s.AppName() + " iOS"
	case "android":
		deviceName = s.AppName() + " Android"
	case "js":
		deviceName = s.AppName() + " Web"
	default:
		deviceName = s.AppName() + " Mobile"
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		deviceName = strings.TrimSpace(hn)
	}
	return deviceName, platform
}
