// Package rendezvous is an HTTP client for the rendezvous server's /stun
// and /register endpoints (see docs/design.md and www/lib/handlers).
package rendezvous

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL:    baseURL,
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
	}
}

type stunResponse struct {
	StunServers []string `json:"stun_servers"`
}

// GetStunServers fetches the list of STUN servers via GET /stun.
func (c *Client) GetStunServers() ([]string, error) {
	resp, err := c.HTTPClient.Get(c.BaseURL + "/stun")
	if err != nil {
		return nil, fmt.Errorf("GET /stun: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /stun: unexpected status %d", resp.StatusCode)
	}

	var body stunResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("GET /stun: decode response: %w", err)
	}
	return body.StunServers, nil
}

// Peer is one entry in a /register response's peer list. Addresses is the
// peer's full list of candidate addresses (local LAN + public), used to
// work around NAT hairpinning -- see docs/design.md's "NAT hairpinning"
// section.
type Peer struct {
	User      string   `json:"user"`
	ClientID  string   `json:"client_id"`
	Addresses []string `json:"addresses"`
}

type registerRequest struct {
	User      string   `json:"user"`
	Password  string   `json:"password"`
	Mode      string   `json:"mode"`
	ClientID  string   `json:"client_id"`
	Addresses []string `json:"addresses"`
}

type registerResponse struct {
	Peers []Peer `json:"peers"`
	Error string `json:"error"`
}

// Register calls POST /register with this instance's own candidate
// addresses and returns the opposite-mode peer list.
func (c *Client) Register(user, password, mode, clientID string, addresses []string) ([]Peer, error) {
	body, err := json.Marshal(registerRequest{
		User:      user,
		Password:  password,
		Mode:      mode,
		ClientID:  clientID,
		Addresses: addresses,
	})
	if err != nil {
		return nil, fmt.Errorf("POST /register: encode request: %w", err)
	}

	resp, err := c.HTTPClient.Post(c.BaseURL+"/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("POST /register: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("POST /register: read response: %w", err)
	}

	var parsed registerResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("POST /register: decode response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		if parsed.Error != "" {
			return nil, fmt.Errorf("POST /register: %s (status %d)", parsed.Error, resp.StatusCode)
		}
		return nil, fmt.Errorf("POST /register: unexpected status %d", resp.StatusCode)
	}

	return parsed.Peers, nil
}
