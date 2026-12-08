package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
)

// The JetKVM Mini's absolute mouse report always carries coordinates, and the
// device does not report the pointer position back. So a click sent as its own
// CLI invocation would jump to (0,0) unless the last position is remembered.
// kvm-cli keeps a tiny per-device state file for exactly that.

// jetkvmPointerState is the persisted pointer position.
type jetkvmPointerState struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

// jetkvmPointerPath returns the per-device pointer state path.
func jetkvmPointerPath(baseURL string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(baseURL))
	name := "jetkvm-pointer-" + hex.EncodeToString(sum[:6]) + ".json"
	return filepath.Join(dir, "kvm-cli", name), nil
}

// loadJetKVMPointer returns the remembered pointer position for a device.
func loadJetKVMPointer(baseURL string) (int32, int32, bool) {
	path, err := jetkvmPointerPath(baseURL)
	if err != nil {
		return 0, 0, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false
	}
	var st jetkvmPointerState
	if err := json.Unmarshal(data, &st); err != nil {
		return 0, 0, false
	}
	return st.X, st.Y, true
}

// saveJetKVMPointer records the pointer position for a device. Failures are
// silent: the state is an optimisation, not required for correctness.
func saveJetKVMPointer(baseURL string, x, y int32) {
	path, err := jetkvmPointerPath(baseURL)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(jetkvmPointerState{X: x, Y: y})
	if err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// jetkvmPointerBase returns the device URL used as the state key.
func jetkvmPointerBase(client *jetkvm.Client) string {
	if client == nil {
		return ""
	}
	return client.BaseURL()
}
