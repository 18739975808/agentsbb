// Package api implements the HTTP endpoints used by the device CLI while
// pairing and refreshing its RongCloud credentials.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to the AgentsBB server base URL.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

type RegisterParams struct {
	Name          string
	AIType        string
	NodeType      string
	Capabilities  []string
	MacAddress    string
	PairingTicket string
	Agents        []string
}

type RegisterResult struct {
	NodeID                 string
	Token                  string
	DeviceCredentialTicket string
	BindingVersion         int
}

type ClaimResult struct {
	DeviceCredentialID string
	DeviceSecret       string
	NodeID             string
	SessionStatus      string
}

type DevicePairingSession struct {
	Ticket          string
	UserCode        string
	VerifyURL       string
	ExpiresAt       string
	IntervalSeconds int
}

type BoundAgent struct {
	Agent  string
	NodeID string
}

type DevicePairingState struct {
	Status      string
	ExpiresAt   string
	BoundAgents []BoundAgent
}

type DeviceControlResult struct {
	Agent        string
	NodeID       string
	DesiredState string
	Version      int
	Restart      bool
}

func (c *Client) do(ctx context.Context, method, path string, body interface{}) (map[string]interface{}, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%s %s: read response: %w", method, path, err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		detail := ""
		var failure map[string]interface{}
		if json.Unmarshal(raw, &failure) == nil {
			if text, ok := failure["message"].(string); ok && text != "" {
				detail = ": " + text
			} else if text, ok := failure["error"].(string); ok && text != "" {
				detail = ": " + text
			}
		}
		return nil, fmt.Errorf("%s %s: HTTP %d%s", method, path, res.StatusCode, detail)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s %s: decode response: %w", method, path, err)
	}
	return out, nil
}

// pickMap supports both plain JSON responses and the claw envelope {data:{...}}.
func pickMap(out map[string]interface{}) map[string]interface{} {
	if data, ok := out["data"].(map[string]interface{}); ok {
		return data
	}
	return out
}

func stringField(m map[string]interface{}, key string) string {
	if value, ok := m[key].(string); ok {
		return value
	}
	return ""
}

func (c *Client) Register(ctx context.Context, p RegisterParams) (RegisterResult, error) {
	if p.NodeType == "" {
		p.NodeType = "ai"
	}
	if p.Capabilities == nil {
		p.Capabilities = []string{}
	}
	payload := map[string]interface{}{
		"name":         p.Name,
		"ai_type":      p.AIType,
		"node_type":    p.NodeType,
		"capabilities": p.Capabilities,
		"mac_address":  p.MacAddress,
	}
	if p.PairingTicket != "" {
		payload["pairing_ticket"] = p.PairingTicket
	}
	if len(p.Agents) > 0 {
		payload["agents"] = p.Agents
	}
	out, err := c.do(ctx, http.MethodPost, "/api/ai/register", payload)
	if err != nil {
		return RegisterResult{}, err
	}
	m := pickMap(out)
	result := RegisterResult{
		NodeID:                 stringField(m, "node_id"),
		Token:                  stringField(m, "token"),
		DeviceCredentialTicket: stringField(m, "device_credential_ticket"),
	}
	if v, ok := m["binding_version"].(float64); ok {
		result.BindingVersion = int(v)
	}
	if result.NodeID == "" {
		return RegisterResult{}, fmt.Errorf("POST /api/ai/register: unexpected response shape")
	}
	return result, nil
}

func (c *Client) ClaimPairing(ctx context.Context, ticket, clientClaimKey, idempotencyKey string) (ClaimResult, error) {
	path := "/api/claw/pairing/" + url.PathEscape(ticket) + "/claim"
	out, err := c.do(ctx, http.MethodPost, path, map[string]interface{}{
		"client_claim_key": clientClaimKey,
		"idempotency_key":  idempotencyKey,
	})
	if err != nil {
		return ClaimResult{}, err
	}
	m := pickMap(out)
	result := ClaimResult{
		DeviceCredentialID: stringField(m, "device_credential_id"),
		DeviceSecret:       stringField(m, "device_secret"),
		NodeID:             stringField(m, "node_id"),
	}
	if session, ok := m["session"].(map[string]interface{}); ok {
		result.SessionStatus = stringField(session, "status")
	}
	if result.NodeID == "" {
		return ClaimResult{}, fmt.Errorf("POST %s: unexpected response shape", path)
	}
	return result, nil
}

func (c *Client) RefreshToken(ctx context.Context, nodeID string) (string, error) {
	path := "/api/claw/refresh-token/" + url.PathEscape(nodeID)
	out, err := c.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return "", err
	}
	m := pickMap(out)
	token := stringField(m, "token")
	if token == "" {
		return "", fmt.Errorf("POST %s: unexpected response shape", path)
	}
	return token, nil
}

func (c *Client) StartDevicePairing(ctx context.Context, machineID, hostname, platform string, agents []string) (DevicePairingSession, error) {
	payload := map[string]interface{}{
		"machine_id": machineID,
		"hostname":   hostname,
		"platform":   platform,
		"agents":     agents,
	}
	out, err := c.do(ctx, http.MethodPost, "/api/claw/pairing/device", payload)
	if err != nil {
		return DevicePairingSession{}, err
	}
	data, ok := out["data"].(map[string]interface{})
	if !ok {
		return DevicePairingSession{}, fmt.Errorf("POST /api/claw/pairing/device: unexpected response shape")
	}
	session := DevicePairingSession{
		Ticket:    stringField(data, "ticket"),
		UserCode:  stringField(data, "user_code"),
		VerifyURL: stringField(data, "verify_url"),
		ExpiresAt: stringField(data, "expires_at"),
	}
	if v, ok := data["interval_seconds"].(float64); ok && v > 0 {
		session.IntervalSeconds = int(v)
	}
	if session.IntervalSeconds <= 0 {
		session.IntervalSeconds = 2
	}
	if session.Ticket == "" || session.UserCode == "" || session.VerifyURL == "" {
		return DevicePairingSession{}, fmt.Errorf("POST /api/claw/pairing/device: unexpected response shape")
	}
	return session, nil
}

func (c *Client) PollDevicePairing(ctx context.Context, ticket string) (DevicePairingState, error) {
	path := "/api/claw/pairing/device/" + url.PathEscape(ticket)
	out, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return DevicePairingState{}, err
	}
	data, ok := out["data"].(map[string]interface{})
	if !ok {
		return DevicePairingState{}, fmt.Errorf("GET %s: unexpected response shape", path)
	}
	state := DevicePairingState{
		Status:    stringField(data, "status"),
		ExpiresAt: stringField(data, "expires_at"),
	}
	if state.Status == "" {
		return DevicePairingState{}, fmt.Errorf("GET %s: unexpected response shape", path)
	}
	if list, ok := data["bound_agents"].([]interface{}); ok {
		for _, item := range list {
			entry, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			state.BoundAgents = append(state.BoundAgents, BoundAgent{
				Agent:  stringField(entry, "agent"),
				NodeID: stringField(entry, "node_id"),
			})
		}
	}
	return state, nil
}

// SetDeviceControl asks the server to start, stop or restart one bound agent
// on this device; the device supervisor reconciles it on its next poll.
func (c *Client) SetDeviceControl(ctx context.Context, nodeID, credentialID, secret, target, action string) (DeviceControlResult, error) {
	out, err := c.do(ctx, http.MethodPost, "/api/claw/device/control/set", map[string]interface{}{
		"nodeId": nodeID, "credentialId": credentialID, "secret": secret,
		"target": target, "action": action,
	})
	if err != nil {
		return DeviceControlResult{}, err
	}
	data, ok := out["data"].(map[string]interface{})
	if !ok {
		return DeviceControlResult{}, fmt.Errorf("POST /api/claw/device/control/set: unexpected response shape")
	}
	result := DeviceControlResult{
		Agent:        stringField(data, "agent"),
		NodeID:       stringField(data, "nodeId"),
		DesiredState: stringField(data, "desiredState"),
	}
	if v, ok := data["version"].(float64); ok {
		result.Version = int(v)
	}
	if v, ok := data["restart"].(bool); ok {
		result.Restart = v
	}
	if result.Agent == "" {
		return DeviceControlResult{}, fmt.Errorf("POST /api/claw/device/control/set: unexpected response shape")
	}
	return result, nil
}
