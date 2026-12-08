package jetkvm

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// newFakeDevice builds an httptest server that mimics the JetKVM HTTP surface.
func newFakeDevice(t *testing.T, password string) (*httptest.Server, *int) {
	t.Helper()
	mux := http.NewServeMux()
	logins := 0

	mux.HandleFunc("/auth/login-local", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != password {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Invalid password"}`))
			return
		}
		logins++
		http.SetCookie(w, &http.Cookie{Name: "authToken", Value: "session-token", Path: "/", HttpOnly: true})
		_, _ = w.Write([]byte(`{}`))
	})

	requireAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie("authToken"); err != nil || c.Value != "session-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"Authentication required"}`))
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/device/status", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"isSetup":true,"factoryResetPending":false,"sku":"jetkvm-mini-wireless"}`))
	})
	mux.HandleFunc("/device", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"authMode":"password","deviceId":"80f1b2dbb865"}`))
	}))
	mux.HandleFunc("/diagnostics", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		f, _ := zw.Create("diagnostics.json")
		_, _ = f.Write([]byte(`{"schemaVersion":1,"deviceId":"80f1b2dbb865","firmware":{"project":"jetkvm-mini","version":"0.5.24"}}`))
		_ = zw.Close()
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(buf.Bytes())
	}))
	mux.HandleFunc("/webrtc/stats", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"started":true,"peerConnected":false}`))
	}))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &logins
}

func TestClientHTTP(t *testing.T) {
	srv, logins := newFakeDevice(t, "secret")
	c := NewClient(srv.URL, "", "secret", Options{})
	ctx := context.Background()

	if !c.IsJetKVM(ctx) {
		t.Fatal("IsJetKVM = false for a JetKVM-shaped device")
	}
	if err := c.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}
	dev, err := c.Device(ctx)
	if err != nil {
		t.Fatalf("device: %v", err)
	}
	if dev.DeviceID != "80f1b2dbb865" || dev.AuthMode != "password" {
		t.Fatalf("unexpected device: %+v", dev)
	}
	if c.DeviceID() != "80f1b2dbb865" {
		t.Fatalf("cached device id = %q", c.DeviceID())
	}
	diag, err := c.Diagnostics(ctx)
	if err != nil {
		t.Fatalf("diagnostics: %v", err)
	}
	if diag.Firmware.Version != "0.5.24" {
		t.Fatalf("firmware version = %q", diag.Firmware.Version)
	}
	stats, err := c.WebRTCStats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if _, ok := stats["started"]; !ok {
		t.Fatalf("stats missing started: %v", stats)
	}
	// EnsureLogin must not log in twice now that the cookie is set.
	if err := c.EnsureLogin(ctx); err != nil {
		t.Fatalf("ensure login: %v", err)
	}
	if *logins != 1 {
		t.Fatalf("logins = %d, want 1", *logins)
	}
}

func TestClientRejectsBadPassword(t *testing.T) {
	srv, _ := newFakeDevice(t, "secret")
	c := NewClient(srv.URL, "", "wrong", Options{})
	err := c.Login(context.Background())
	if err == nil {
		t.Fatal("login with a wrong password succeeded")
	}
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("error = %v, want ErrUnauthorized", err)
	}
}

func TestClientUnauthorizedClearsSession(t *testing.T) {
	srv, _ := newFakeDevice(t, "secret")
	c := NewClient(srv.URL, "", "secret", Options{})
	ctx := context.Background()
	if err := c.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}
	// A wrong token is rejected; the client must invalidate its cached session
	// and log in again on the next call.
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	c.httpClient.Jar.SetCookies(u, []*http.Cookie{{Name: "authToken", Value: "bogus", Path: "/"}})
	if _, err := c.WebRTCStats(ctx); err == nil {
		t.Fatal("stats with a bogus cookie succeeded")
	}
	if _, err := c.WebRTCStats(ctx); err != nil {
		t.Fatalf("stats after re-login: %v", err)
	}
}

// asTestAPIError is errors.As specialised to *APIError without importing errors
// (keeps the test file's imports small).
func asTestAPIError(err error, target **APIError) bool {
	for err != nil {
		if e, ok := err.(*APIError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestNormalizeBaseURL(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"  ":                      "",
		"192.168.0.248":           "http://192.168.0.248",
		"http://192.168.0.248/":   "http://192.168.0.248",
		"https://kvm.example.com": "https://kvm.example.com",
	}
	for in, want := range cases {
		if got := normalizeBaseURL(in); got != want {
			t.Errorf("normalizeBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripCandidates(t *testing.T) {
	sdp := "v=0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=candidate:1 1 udp 1 1.2.3.4 5000 typ host\r\na=end-of-candidates\r\na=sctp-port:5000\r\n"
	got := stripCandidates(sdp)
	if want := "v=0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=sctp-port:5000\r\n"; got != want {
		t.Fatalf("stripCandidates = %q, want %q", got, want)
	}
}

func TestSignalableCandidate(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"candidate:1 1 udp 2130706431 192.168.3.214 59544 typ host", true},
		{"candidate:1 1 udp 2130706431 a1b2c3d4-0000-0000-0000-000000000000.local 59544 typ host", true},
		{"candidate:1 1 udp 2130706431 fd87::1 59544 typ host", false},
		{"candidate:1 2 udp 2130706431 192.168.3.214 59544 typ host", false},
		{"candidate:1 1 tcp 2130706431 192.168.3.214 59544 typ host", false},
		{"candidate:1 1 udp 2130706431 192.168.3.214 59544 typ srflx", false},
		{"candidate:1 1 udp 2130706431 100.64.0.1 59544 typ host", true},
	}
	for _, c := range cases {
		if got := signalableCandidate(c.in); got != c.want {
			t.Errorf("signalableCandidate(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseRPCID(t *testing.T) {
	if id, ok := parseRPCID(json.RawMessage("42")); !ok || id != 42 {
		t.Fatalf("numeric id = %d, %v", id, ok)
	}
	if id, ok := parseRPCID(json.RawMessage(`"7"`)); !ok || id != 7 {
		t.Fatalf("string id = %d, %v", id, ok)
	}
	if _, ok := parseRPCID(json.RawMessage(`"x"`)); ok {
		t.Fatal("non-numeric string id accepted")
	}
}

func TestURLQueryEscape(t *testing.T) {
	if got := urlQueryEscape("a b+c/d"); got != "a%20b%2Bc%2Fd" {
		t.Fatalf("urlQueryEscape = %q", got)
	}
}
