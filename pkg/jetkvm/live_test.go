//go:build integration

// Package jetkvm integration tests run against a real JetKVM Mini.
//
//	KVM_URL=http://192.168.0.248 KVM_PASSWORD=... go test -tags=integration ./pkg/jetkvm -run TestLive -v
//
// The tests are skipped unless KVM_URL and KVM_PASSWORD are set.
package jetkvm

import (
	"context"
	"os"
	"testing"
	"time"
)

func liveClient(t *testing.T) *Client {
	t.Helper()
	url := os.Getenv("KVM_URL")
	password := os.Getenv("KVM_PASSWORD")
	if url == "" || password == "" {
		t.Skip("KVM_URL and KVM_PASSWORD must be set for integration tests")
	}
	return NewClient(url, "", password, Options{Timeout: 15 * time.Second})
}

func TestLiveHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := liveClient(t)

	if err := c.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}
	if !c.IsJetKVM(ctx) {
		t.Fatalf("device did not answer /device/status as JetKVM")
	}
	st, err := c.DeviceStatus(ctx)
	if err != nil {
		t.Fatalf("device status: %v", err)
	}
	t.Logf("status: %+v", st)
	dev, err := c.Device(ctx)
	if err != nil {
		t.Fatalf("device: %v", err)
	}
	t.Logf("device: %+v", dev)
	diag, err := c.Diagnostics(ctx)
	if err != nil {
		t.Fatalf("diagnostics: %v", err)
	}
	t.Logf("firmware: %+v", diag.Firmware)
	stats, err := c.WebRTCStats(ctx)
	if err != nil {
		t.Fatalf("webrtc stats: %v", err)
	}
	if _, ok := stats["firmware"]; !ok {
		t.Errorf("webrtc stats missing firmware field")
	}
}

func TestLiveSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := liveClient(t)

	s, err := c.Connect(ctx, SessionOptions{Debugf: t.Logf})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	for _, method := range []string{"ping", "getLocalVersion", "getDeviceID", "getDeviceCapabilities", "getVideoState", "getNetworkState"} {
		raw, err := s.Call(ctx, method, nil)
		if err != nil {
			t.Errorf("%s: %v", method, err)
			continue
		}
		t.Logf("%s -> %s", method, truncate(string(raw), 160))
	}

	if err := s.WaitHIDReady(ctx); err != nil {
		t.Fatalf("hid handshake: %v", err)
	}
	t.Logf("hid state: %+v", s.HIDState())

	usage, ok := KeyUsage("ShiftLeft")
	if !ok {
		t.Fatal("ShiftLeft missing from key table")
	}
	if err := s.KeyPress(ctx, usage, true); err != nil {
		t.Fatalf("keypress down: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := s.KeyPress(ctx, usage, false); err != nil {
		t.Fatalf("keypress up: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	t.Logf("hid state after shift: %+v", s.HIDState())

	jpg, err := s.Screenshot(ctx)
	if err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	if len(jpg) < 100 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		t.Fatalf("screenshot is not a JPEG: %d bytes, first=%x", len(jpg), jpg[:2])
	}
	vs := s.VideoStats()
	t.Logf("screenshot: %d bytes (frames=%d keyframes=%d)", len(jpg), vs.Frames, vs.Keyframes)
}
