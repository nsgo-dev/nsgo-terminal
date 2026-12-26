package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
)

// Pairing JSON-RPC method names shared between pkg/client and pkg/server.
const (
	MethodPairingOpen    = "server.pairing.open"
	MethodPairingStatus  = "server.pairing.status"
	MethodPairingConfirm = "server.pairing.confirm"
	MethodPairingReject  = "server.pairing.reject"
	MethodPairingClose   = "server.pairing.close"
	MethodPairingList    = "server.pairing.list"
	MethodPairingRemove  = "server.pairing.remove"
)

const (
	pairingPollInterval = 400 * time.Millisecond
	maxPairingHTTPBody  = 1 << 20 // 1 MiB
)

// PairingOpen opens (or refreshes) a time-bounded device pairing session on the server.
func (c *Client) PairingOpen(ctx context.Context, ttl time.Duration) (*protocol.PairingSession, error) {
	var params map[string]any
	if ttl > 0 {
		secs := int(ttl.Seconds())
		if secs <= 0 {
			secs = 1
		}
		params = map[string]any{
			"ttl_seconds": secs,
			"ttl":         ttl.String(),
		}
	}
	return callInto[protocol.PairingSession](c, ctx, MethodPairingOpen, "", params)
}

// PairingStatus returns the server's current pairing state, pending request, and paired devices.
func (c *Client) PairingStatus(ctx context.Context) (*protocol.PairingStatus, error) {
	return callInto[protocol.PairingStatus](c, ctx, MethodPairingStatus, "", nil)
}

// PairingConfirm approves a pending pairing request and returns the newly minted PairedDevice.
// When requestID is empty, the server confirms the active pending request.
func (c *Client) PairingConfirm(ctx context.Context, requestID string) (*protocol.PairedDevice, error) {
	var params map[string]any
	if strings.TrimSpace(requestID) != "" {
		params = map[string]any{"request_id": strings.TrimSpace(requestID)}
	}
	return callInto[protocol.PairedDevice](c, ctx, MethodPairingConfirm, "", params)
}

// PairingReject rejects a pending pairing request.
// When requestID is empty, the server rejects the active pending request.
func (c *Client) PairingReject(ctx context.Context, requestID string) error {
	var params map[string]any
	if strings.TrimSpace(requestID) != "" {
		params = map[string]any{"request_id": strings.TrimSpace(requestID)}
	}
	_, err := c.RawCall(ctx, MethodPairingReject, "", params)
	return err
}

// PairingClose closes any currently open pairing window on the server.
func (c *Client) PairingClose(ctx context.Context) error {
	_, err := c.RawCall(ctx, MethodPairingClose, "", nil)
	return err
}

// PairingList returns all paired devices registered on the server.
func (c *Client) PairingList(ctx context.Context) ([]protocol.PairedDevice, error) {
	return callSlice[protocol.PairedDevice](c, ctx, MethodPairingList, "", nil, "devices")
}

// PairingRemove revokes a paired device and disconnects any live sessions using its token.
func (c *Client) PairingRemove(ctx context.Context, deviceID string) error {
	_, err := c.RawCall(ctx, MethodPairingRemove, "", map[string]any{
		"device_id": deviceID,
	})
	return err
}

// --- Standalone HTTP Pairing Client (Native + js/wasm) ---

func pairingHTTPBaseURL(wsEndpoint string) (string, error) {
	raw := strings.TrimSpace(wsEndpoint)
	if raw == "" {
		return "", errors.New("client: empty pairing endpoint")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("client: invalid pairing endpoint %q", wsEndpoint)
	}
	switch strings.ToLower(u.Scheme) {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("client: unsupported pairing endpoint scheme %q", u.Scheme)
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, WSPathRPC)
	p = strings.TrimSuffix(p, WSPathData)
	u.Path = strings.TrimRight(p, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// RequestPairing submits a pairing request to POST /pair/request on the target Weft server.
func RequestPairing(ctx context.Context, wsEndpoint string, payload protocol.PairRequestPayload) (*protocol.PairRequestResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	base, err := pairingHTTPBaseURL(wsEndpoint)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("client: marshal pair request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/pair/request", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("client: build pair request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("client: post /pair/request: %w%s", err, refusedHint())
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPairingHTTPBody))
	if err != nil {
		return nil, fmt.Errorf("client: read /pair/request response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodePairingHTTPError(resp.StatusCode, raw)
	}

	var out protocol.PairRequestResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("client: decode /pair/request response: %w", err)
	}
	return &out, nil
}

// PollPairing polls GET /pair/poll?request_id=... for approval status and minted token.
func PollPairing(ctx context.Context, wsEndpoint, requestID string) (*protocol.PairPollResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(requestID) == "" {
		return nil, errors.New("client: empty pairing request_id")
	}
	base, err := pairingHTTPBaseURL(wsEndpoint)
	if err != nil {
		return nil, err
	}
	pollURL := base + "/pair/poll?request_id=" + url.QueryEscape(strings.TrimSpace(requestID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
	if err != nil {
		return nil, fmt.Errorf("client: build pair poll request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("client: get /pair/poll: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPairingHTTPBody))
	if err != nil {
		return nil, fmt.Errorf("client: read /pair/poll response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodePairingHTTPError(resp.StatusCode, raw)
	}

	var out protocol.PairPollResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("client: decode /pair/poll response: %w", err)
	}
	return &out, nil
}

// PairWithURI parses a weft://pair?... URI, initiates a pairing request, invokes
// onPending once queued, and polls every 400ms until approved, rejected, expired,
// or ctx is cancelled.
func PairWithURI(
	ctx context.Context,
	rawURI, deviceName, platform string,
	onPending func(protocol.PairRequestResponse),
) (*protocol.PairPollResponse, error) {
	parsed, err := protocol.ParsePairingURI(rawURI)
	if err != nil {
		return nil, err
	}
	payload := protocol.PairRequestPayload{
		ChallengeID: parsed.ChallengeID,
		Secret:      parsed.Secret,
		Code:        parsed.Code,
		DeviceName:  deviceName,
		Platform:    platform,
	}
	return pairAndPoll(ctx, parsed.URL, payload, onPending)
}

// PairWithCode initiates pairing against hostPortOrURL using a 6-digit verification
// code, invokes onPending once queued, and polls every 400ms until approved,
// rejected, expired, or ctx is cancelled.
func PairWithCode(
	ctx context.Context,
	hostPortOrURL, code, deviceName, platform string,
	onPending func(protocol.PairRequestResponse),
) (*protocol.PairPollResponse, error) {
	parsed, err := protocol.ParsePairingURI(hostPortOrURL)
	if err != nil {
		return nil, err
	}
	payload := protocol.PairRequestPayload{
		Code:       code,
		DeviceName: deviceName,
		Platform:   platform,
	}
	return pairAndPoll(ctx, parsed.URL, payload, onPending)
}

func pairAndPoll(
	ctx context.Context,
	wsEndpoint string,
	payload protocol.PairRequestPayload,
	onPending func(protocol.PairRequestResponse),
) (*protocol.PairPollResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqResp, err := RequestPairing(ctx, wsEndpoint, payload)
	if err != nil {
		return nil, err
	}
	if onPending != nil {
		onPending(*reqResp)
	}

	ticker := time.NewTicker(pairingPollInterval)
	defer ticker.Stop()

	for {
		pollResp, err := PollPairing(ctx, wsEndpoint, reqResp.RequestID)
		if err != nil {
			return nil, err
		}
		switch pollResp.Status {
		case protocol.PairStatusApproved:
			return pollResp, nil
		case protocol.PairStatusRejected:
			msg := pollResp.Error
			if msg == "" {
				msg = "pairing request rejected"
			}
			return pollResp, errors.New(msg)
		case protocol.PairStatusExpired:
			msg := pollResp.Error
			if msg == "" {
				msg = "pairing session expired"
			}
			return pollResp, errors.New(msg)
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func decodePairingHTTPError(status int, body []byte) error {
	var errObj struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &errObj) == nil && strings.TrimSpace(errObj.Error) != "" {
		return fmt.Errorf("pairing failed (HTTP %d): %s", status, errObj.Error)
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("pairing failed (HTTP %d): %s", status, msg)
}
