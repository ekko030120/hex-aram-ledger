package lcu

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// HTTPError represents a non-2xx HTTP response from the local LCU API.
type HTTPError struct {
	StatusCode int
	Endpoint   string
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("LCU HTTP %d on %s", e.StatusCode, e.Endpoint)
}

// NewLoopbackTransport returns an http.Transport strictly bound to direct loopback
// (Proxy: nil so Clash/v2rayN/accelerators never hijack 127.0.0.1) with self-signed TLS
// allowed exclusively for local Riot loopback servers.
func NewLoopbackTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil, // STRICT no_proxy for 127.0.0.1
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // Riot local self-signed cert on 127.0.0.1 only
		},
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        8,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 3 * time.Second,
	}
}

// Client talks to the official read-only local League Client REST API (127.0.0.1).
type Client struct {
	creds      Credentials
	authHeader string
	httpClient *http.Client
	baseURL    string
}

func NewClient(creds Credentials, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	proto := creds.Protocol
	if proto != "http" && proto != "https" {
		proto = "https"
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("riot:"+creds.Password))
	return &Client{
		creds:      creds,
		authHeader: auth,
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: NewLoopbackTransport(),
		},
		baseURL: fmt.Sprintf("%s://127.0.0.1:%d", proto, creds.Port),
	}
}

// NewClientWithBaseURL allows tests to target an httptest.Server URL directly.
func NewClientWithBaseURL(baseURL string, creds Credentials, timeout time.Duration) *Client {
	c := NewClient(creds, timeout)
	c.baseURL = strings.TrimRight(baseURL, "/")
	return c
}

func (c *Client) Credentials() Credentials {
	return c.creds
}

func (c *Client) AuthHeader() string {
	return c.authHeader
}

// CloseIdleConnections releases idle loopback sockets held by this client's transport.
func (c *Client) CloseIdleConnections() {
	if c == nil || c.httpClient == nil {
		return
	}
	if tr, ok := c.httpClient.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

// DecodeJSONUseNumber decodes JSON with dec.UseNumber() enabled so 64-bit integer IDs
// (such as summonerId and gameId) never lose precision through float64.
func DecodeJSONUseNumber(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

// GetRaw performs a read-only GET request to an LCU endpoint.
func (c *Client) GetRaw(ctx context.Context, endpoint string) ([]byte, error) {
	url := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.authHeader)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			Endpoint:   endpoint,
			Body:       snippet,
		}
	}
	return raw, nil
}

// GetJSON performs a read-only GET and decodes JSON into dst with UseNumber() precision.
func (c *Client) GetJSON(ctx context.Context, endpoint string, dst any) error {
	raw, err := c.GetRaw(ctx, endpoint)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return DecodeJSONUseNumber(raw, dst)
}

// GetBinary performs a read-only GET for LCU image/asset resources (profile icons, champion icons, splashes).
func (c *Client) GetBinary(ctx context.Context, endpoint string) ([]byte, string, error) {
	url := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", c.authHeader)
	req.Header.Set("Accept", "*/*")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", &HTTPError{
			StatusCode: resp.StatusCode,
			Endpoint:   endpoint,
		}
	}
	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if ct == "" {
		ct = http.DetectContentType(raw)
	}
	return raw, ct, nil
}

// FetchProfileIcon fetches a summoner profile icon JPG/PNG from the local LCU game-data assets.
func (c *Client) FetchProfileIcon(ctx context.Context, iconID int) ([]byte, string, error) {
	if iconID <= 0 {
		return nil, "", fmt.Errorf("invalid profile icon id")
	}
	return c.GetBinary(ctx, fmt.Sprintf("/lol-game-data/assets/v1/profile-icons/%d.jpg", iconID))
}

// FetchChampionIcon fetches a champion square icon from local LCU game-data assets.
func (c *Client) FetchChampionIcon(ctx context.Context, champID int) ([]byte, string, error) {
	if champID <= 0 {
		return nil, "", fmt.Errorf("invalid champion id")
	}
	return c.GetBinary(ctx, fmt.Sprintf("/lol-game-data/assets/v1/champion-icons/%d.png", champID))
}

// FetchCurrentBackdrop fetches the currently logged-in summoner's profile background splash art.
func (c *Client) FetchCurrentBackdrop(ctx context.Context) ([]byte, string, error) {
	var profile struct {
		BackgroundSkinID int `json:"backgroundSkinId"`
	}
	if err := c.GetJSON(ctx, "/lol-summoner/v1/current-summoner/summoner-profile", &profile); err != nil {
		return nil, "", err
	}
	skinID := profile.BackgroundSkinID
	if skinID <= 0 {
		return nil, "", fmt.Errorf("no backgroundSkinId set")
	}
	champID := skinID / 1000
	if champID <= 0 {
		return nil, "", fmt.Errorf("invalid backgroundSkinId: %d", skinID)
	}

	// Primary: resolve official splashPath from LCU champion metadata (covers base skins + chromas)
	var champMeta struct {
		Skins []struct {
			ID         int    `json:"id"`
			SplashPath string `json:"splashPath"`
			Chromas    []struct {
				ID int `json:"id"`
			} `json:"chromas"`
		} `json:"skins"`
	}
	if err := c.GetJSON(ctx, fmt.Sprintf("/lol-game-data/assets/v1/champions/%d.json", champID), &champMeta); err == nil {
		var matchedSplash string
		for _, s := range champMeta.Skins {
			if !strings.HasPrefix(s.SplashPath, "/lol-game-data/assets/") {
				continue
			}
			if s.ID == skinID {
				matchedSplash = s.SplashPath
				break
			}
			for _, ch := range s.Chromas {
				if ch.ID == skinID {
					matchedSplash = s.SplashPath
					break
				}
			}
			if matchedSplash != "" {
				break
			}
		}
		if matchedSplash != "" {
			if data, ct, gErr := c.GetBinary(ctx, matchedSplash); gErr == nil && len(data) > 0 {
				return data, ct, nil
			}
		}
	}

	// Fallback: direct skin splash asset path
	return c.GetBinary(ctx, fmt.Sprintf("/lol-game-data/assets/v1/champion-splashes/%d/%d.jpg", champID, skinID))
}

// isValidLCUErrorJSON verifies that a non-2xx body is a genuine Riot LCU JSON error
// payload (`errorCode` / `httpStatus`), preventing false positives from unrelated local
// services that happen to reuse a stale port.
func isValidLCUErrorJSON(body string) bool {
	trimmed := strings.TrimSpace(body)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return false
	}
	if ec, ok := m["errorCode"].(string); ok && strings.TrimSpace(ec) != "" {
		return true
	}
	if _, ok := m["httpStatus"]; ok {
		return true
	}
	return false
}

// ProbeCredentials tests whether credentials are currently live and accepted by LCU.
func ProbeCredentials(creds *Credentials) bool {
	if creds == nil || creds.Port <= 0 || creds.Password == "" {
		return false
	}
	client := NewClient(*creds, 1500*time.Millisecond)
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	return probeClient(ctx, client)
}

func probeClient(ctx context.Context, client *Client) bool {
	raw, err := client.GetRaw(ctx, "/lol-gameflow/v1/gameflow-phase")
	if err == nil {
		trimmed := bytes.TrimSpace(raw)
		return len(trimmed) > 0 && json.Valid(trimmed)
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden {
			return false
		}
		// Only accept non-2xx if body is a genuine LCU JSON error (errorCode/httpStatus)
		return isValidLCUErrorJSON(httpErr.Body)
	}
	return false
}

// IsFatalConnectionError distinguishes disconnects / stale tokens from transient 404/503 responses.
func IsFatalConnectionError(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	return true
}
