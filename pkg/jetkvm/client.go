// Package jetkvm provides a client for the JetKVM Mini firmware
// (github.com/jetkvm/mini), an ESP32-P4 KVM-over-IP device.
//
// Unlike the GL.iNet Comet (a PiKVM derivative with a plain REST API), the
// JetKVM Mini exposes:
//
//   - a small HTTP API for local login, device identity, diagnostics and the
//     WebRTC signalling session (/auth/login-local, /device, /device/status,
//     /diagnostics, /webrtc/session, /webrtc/events, /webrtc/signal,
//     /webrtc/stats);
//   - a WebRTC media + data transport that carries H.264 video and a JSON-RPC
//     data channel ("rpc") plus the HID channel ("hidrpc").
//
// This package speaks both. Client covers the HTTP surface; Session (created by
// Client.Connect) owns the WebRTC peer, the JSON-RPC request/response stream and
// the HID channel.
package jetkvm

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/roboalchemist/kvm-cli/pkg/redact"
)

const (
	// defaultTimeout is used when Options.Timeout is unset.
	defaultTimeout = 30 * time.Second
	// clientVersion is embedded in the default User-Agent header.
	clientVersion = "dev"
	// maxErrorBody caps how much of a failed response body is reported.
	maxErrorBody = 512
)

// ErrUnauthorized reports that the device rejected the session (HTTP 401). It
// is returned unwrapped-comparable via errors.Is.
var ErrUnauthorized = errors.New("jetkvm: authentication required")

// Options configures a Client.
type Options struct {
	// Insecure disables TLS certificate verification. The Mini presents a
	// self-signed certificate when TLS is enabled.
	Insecure bool
	// Timeout is the per-request HTTP timeout. A non-positive value uses 30s.
	Timeout time.Duration
	// UserAgent overrides the default User-Agent header.
	UserAgent string
	// Debug enables verbose request/response logging via Debugf.
	Debug bool
	// Debugf receives debug lines when Debug is set. It defaults to a writer to
	// the client's logger hook (see SetDebug).
	Debugf func(string, ...any)
}

// APIError is returned when the device answers a request with a non-2xx status.
type APIError struct {
	// Status is the HTTP status code.
	Status int
	// Body is the (redacted, truncated) response body.
	Body string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("jetkvm: HTTP %d", e.Status)
	}
	return fmt.Sprintf("jetkvm: HTTP %d: %s", e.Status, e.Body)
}

// IsUnauthorized reports whether the failure was an HTTP 401.
func (e *APIError) IsUnauthorized() bool { return e.Status == http.StatusUnauthorized }

// IsNotFound reports whether the failure was an HTTP 404.
func (e *APIError) IsNotFound() bool { return e.Status == http.StatusNotFound }

// Client is a concurrency-safe HTTP client for a JetKVM Mini.
type Client struct {
	baseURL  string
	password string
	username string

	httpClient *http.Client
	userAgent  string
	timeout    time.Duration
	insecure   bool

	debugf func(string, ...any)

	mu       sync.Mutex
	loggedIn bool
	deviceID string
}

// NewClient creates a client for the given base URL (for example
// "http://192.168.0.248"). The Mini authenticates with a password only; the
// username is accepted for credential-chain compatibility and ignored.
func NewClient(baseURL, username, password string, opts Options) *Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = "kvm-cli/" + clientVersion
	}
	jar, _ := cookiejar.New(nil)
	transport := &http.Transport{
		//nolint:gosec // The Mini commonly uses a self-signed certificate.
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: opts.Insecure},
		MaxIdleConnsPerHost: 8,
		MaxIdleConns:        100,
		IdleConnTimeout:     60 * time.Second,
		Proxy:               http.ProxyFromEnvironment,
	}
	return &Client{
		baseURL:    normalizeBaseURL(baseURL),
		username:   username,
		password:   password,
		httpClient: &http.Client{Timeout: timeout, Transport: transport, Jar: jar},
		userAgent:  ua,
		timeout:    timeout,
		insecure:   opts.Insecure,
		debugf:     opts.Debugf,
	}
}

// normalizeBaseURL trims whitespace and a trailing slash and prepends a scheme
// when the caller passed a bare host.
func normalizeBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}
	return strings.TrimRight(raw, "/")
}

// BaseURL returns the normalised base URL.
func (c *Client) BaseURL() string { return c.baseURL }

// Password returns the configured password (used by callers that build a second
// client for the same device).
func (c *Client) Password() string { return c.password }

// SetDebug installs a debug logger. A nil function disables debug output.
func (c *Client) SetDebug(fn func(string, ...any)) { c.debugf = fn }

func (c *Client) debugLog(format string, args ...any) {
	if c.debugf != nil {
		c.debugf(format, args...)
	}
}

// DeviceID returns the cached device identifier learned at login or from the
// device document (empty when neither has been fetched).
func (c *Client) DeviceID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deviceID
}

// Login authenticates with POST /auth/login-local and stores the session cookie.
// The Mini has no username: only the password is sent.
func (c *Client) Login(ctx context.Context) error {
	if c.password == "" {
		return errors.New("jetkvm: no password configured")
	}
	body, err := json.Marshal(map[string]string{"password": c.password})
	if err != nil {
		return fmt.Errorf("jetkvm: marshal login body: %w", err)
	}
	resp, err := c.do(ctx, http.MethodPost, "/auth/login-local", body, "")
	if err != nil {
		return fmt.Errorf("jetkvm: login: %w", err)
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusUnauthorized {
		drain(resp)
		return fmt.Errorf("jetkvm: login rejected: %w", ErrUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("jetkvm: login: %w", errorFromResponse(resp))
	}
	c.mu.Lock()
	c.loggedIn = true
	c.mu.Unlock()
	c.debugLog("jetkvm: logged in")
	return nil
}

// EnsureLogin logs in once unless a cookie-bearing request already succeeded.
// A 401 from any later call clears the flag so the next call can retry.
func (c *Client) EnsureLogin(ctx context.Context) error {
	c.mu.Lock()
	loggedIn := c.loggedIn
	c.mu.Unlock()
	if loggedIn {
		return nil
	}
	return c.Login(ctx)
}

// Logout terminates the device session and drops the cookie.
func (c *Client) Logout(ctx context.Context) error {
	if err := c.EnsureLogin(ctx); err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, "/auth/logout", nil, "")
	if err != nil {
		return fmt.Errorf("jetkvm: logout: %w", err)
	}
	defer drain(resp)
	c.invalidate()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("jetkvm: logout: %w", errorFromResponse(resp))
	}
	return nil
}

// invalidate marks the cached session state unusable.
func (c *Client) invalidate() {
	c.mu.Lock()
	c.loggedIn = false
	c.mu.Unlock()
	if c.httpClient.Jar != nil {
		u, err := url.Parse(c.baseURL)
		if err == nil {
			for _, ck := range c.httpClient.Jar.Cookies(u) {
				ck.MaxAge = -1
				c.httpClient.Jar.SetCookies(u, []*http.Cookie{ck})
			}
		}
	}
}

// DeviceStatus is the public document returned by GET /device/status.
type DeviceStatus struct {
	IsSetup             bool   `json:"isSetup"`
	FactoryResetPending bool   `json:"factoryResetPending"`
	SKU                 string `json:"sku"`
}

// DeviceStatus fetches GET /device/status. The endpoint is public, so this does
// not log in first.
func (c *Client) DeviceStatus(ctx context.Context) (*DeviceStatus, error) {
	resp, err := c.do(ctx, http.MethodGet, "/device/status", nil, "")
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp)
	}
	var out DeviceStatus
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("jetkvm: decode /device/status: %w", err)
	}
	return &out, nil
}

// Device is the document returned by GET /device.
type Device struct {
	AuthMode string `json:"authMode"`
	DeviceID string `json:"deviceId"`
	// LoopbackOnly mirrors the firmware field of the same name (only present on
	// builds that support it).
	LoopbackOnly bool `json:"loopbackOnly"`
}

// Device fetches GET /device (authenticated).
func (c *Client) Device(ctx context.Context) (*Device, error) {
	var out Device
	if err := c.getJSON(ctx, "/device", &out); err != nil {
		return nil, err
	}
	if out.DeviceID != "" {
		c.mu.Lock()
		c.deviceID = out.DeviceID
		c.mu.Unlock()
	}
	return &out, nil
}

// IsJetKVM probes GET /device/status and reports whether the endpoint answered
// with a JetKVM document. It never returns an error: an unreachable device or a
// foreign API is simply "not JetKVM".
func (c *Client) IsJetKVM(ctx context.Context) bool {
	st, err := c.DeviceStatus(ctx)
	return err == nil && (st.SKU != "" || st.IsSetup)
}

// getJSON performs an authenticated GET and decodes the JSON body.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	resp, err := c.authed(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errorFromResponse(resp)
	}
	if out == nil {
		return nil
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("jetkvm: read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("jetkvm: decode %s: %w (body: %s)", path, err, truncate(redact.String(string(data)), 200))
	}
	return nil
}

// postJSON performs an authenticated POST with a JSON body.
func (c *Client) postJSON(ctx context.Context, path string, body any, out any) error {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("jetkvm: marshal %s body: %w", path, err)
		}
		payload = b
	}
	resp, err := c.authed(ctx, http.MethodPost, path, payload, "application/json")
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errorFromResponse(resp)
	}
	if out == nil {
		return nil
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("jetkvm: read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("jetkvm: decode %s: %w", path, err)
	}
	return nil
}

// authed issues a request, logging in first when needed. A 401 invalidates the
// cached session so a later call can retry.
func (c *Client) authed(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	if err := c.EnsureLogin(ctx); err != nil {
		return nil, err
	}
	resp, err := c.do(ctx, method, path, body, contentType)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		c.invalidate()
	}
	return resp, nil
}

// do performs one HTTP request with the client's transport, cookie jar and
// user agent. The caller owns closing the body.
func (c *Client) do(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	fullURL := c.baseURL + path
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	safeURL := redact.URL(fullURL)
	c.debugLog("%s %s", method, safeURL)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, safeURL, err)
	}
	c.debugLog("%s %s -> %d", method, safeURL, resp.StatusCode)
	return resp, nil
}

// errorFromResponse builds an APIError from a failed response, redacting the
// body before it reaches the user.
func errorFromResponse(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	body := strings.TrimSpace(redact.String(string(data)))
	return &APIError{Status: resp.StatusCode, Body: body}
}

// drain consumes and closes a response body so the connection can be reused.
func drain(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
