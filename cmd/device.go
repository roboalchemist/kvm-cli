package cmd

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/roboalchemist/kvm-cli/pkg/auth"
	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
	"github.com/spf13/cobra"
)

// Device families understood by the shared commands (info, screenshot, hid,
// auth). The explicit --type values bypass detection; "auto" probes the device.
const (
	deviceTypeAuto   = "auto"
	deviceTypeGLKVM  = "glkvm"
	deviceTypeJetKVM = "jetkvm"
)

var (
	jetkvmProbeOnce   sync.Once
	jetkvmProbeResult bool
)

// deviceIsJetKVM reports whether the configured device is a JetKVM Mini.
//
// With --type jetkvm or --type glkvm the answer is explicit. In auto mode one
// probe of GET /device/status decides: the JetKVM Mini answers with a document
// containing "sku" or "isSetup"; a GLKVM answers 404 for that path. The probe is
// best effort and never fails a command: an unreachable device falls through to
// the GLKVM code path, preserving the existing error behaviour.
func deviceIsJetKVM(cmd *cobra.Command) bool {
	switch strings.ToLower(strings.TrimSpace(flagDeviceType)) {
	case deviceTypeJetKVM:
		return true
	case deviceTypeGLKVM:
		return false
	}
	jetkvmProbeOnce.Do(func() {
		url, _, password := AuthFlagValues(cmd)
		creds, err := auth.ResolveJetKVMPassive(url, password)
		if err != nil || strings.TrimSpace(creds.URL) == "" {
			return
		}
		client := jetkvm.NewClient(creds.URL, "", creds.Password, jetkvm.Options{
			Timeout:  3 * time.Second,
			Insecure: creds.Insecure,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		jetkvmProbeResult = client.IsJetKVM(ctx)
		if jetkvmProbeResult {
			Verbosef("detected a JetKVM device at %s", creds.URL)
		}
	})
	return jetkvmProbeResult
}
