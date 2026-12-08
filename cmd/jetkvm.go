package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/roboalchemist/kvm-cli/pkg/auth"
	"github.com/roboalchemist/kvm-cli/pkg/elements"
	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
	"github.com/roboalchemist/kvm-cli/pkg/output"
	"github.com/roboalchemist/kvm-cli/pkg/scratch"
	"github.com/spf13/cobra"
)

// ---- flags -----------------------------------------------------------------

var (
	// jetkvmRPCParams is the raw JSON params object for 'jetkvm rpc'.
	jetkvmRPCParams string
	// jetkvmRPCPairs holds repeated --param key=value options.
	jetkvmRPCPairs []string
	// jetkvmEventSeconds bounds 'jetkvm events'.
	jetkvmEventSeconds int
	// jetkvmEventCount bounds 'jetkvm events' by event count.
	jetkvmEventCount int
)

// ---- shared client helpers -------------------------------------------------

var (
	jetkvmClientMu  sync.Mutex
	jetkvmClientVal *jetkvm.Client
	jetkvmClientErr error
	jetkvmClientSet bool
)

// jetkvmCredentials resolves the URL and password through the shared
// credential chain, skipping the username the Mini does not have.
func jetkvmCredentials(cmd *cobra.Command) (auth.Credentials, error) {
	url, _, password := AuthFlagValues(cmd)
	return auth.ResolveJetKVM(url, password)
}

// jetkvmClient resolves credentials and returns an authenticated client,
// caching it for the life of the process so a command that makes several calls
// logs in once.
func jetkvmClient(cmd *cobra.Command) (*jetkvm.Client, error) {
	jetkvmClientMu.Lock()
	defer jetkvmClientMu.Unlock()
	if jetkvmClientSet {
		return jetkvmClientVal, jetkvmClientErr
	}
	jetkvmClientSet = true
	creds, err := jetkvmCredentials(cmd)
	if err != nil {
		jetkvmClientErr = err
		return nil, err
	}
	client, err := withQuietStderrClient(func() (*jetkvm.Client, error) {
		return auth.GetJetKVMClient(creds)
	})
	if err != nil {
		jetkvmClientErr = cliJetKVMError(err)
		return nil, jetkvmClientErr
	}
	if flagDebug {
		client.SetDebug(DebugLog)
	}
	jetkvmClientVal = client
	return client, nil
}

// withQuietStderrClient suppresses pkg/auth's informational TLS warnings under
// --quiet/--silent, mirroring withQuietStderr for the GLKVM client.
func withQuietStderrClient(fn func() (*jetkvm.Client, error)) (*jetkvm.Client, error) {
	if !quietMode() {
		return fn()
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return fn()
	}
	orig := os.Stderr
	os.Stderr = devNull
	client, fnErr := fn()
	os.Stderr = orig
	_ = devNull.Close()
	return client, fnErr
}

// cliJetKVMError maps JetKVM client failures to stable output codes.
func cliJetKVMError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *jetkvm.APIError
	if ok := asAPIError(err, &apiErr); ok {
		msg := strings.Join(strings.Fields(apiErr.Body), " ")
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", apiErr.Status)
		}
		return output.WrapCodedError(cliErrorCode(apiErr.Status), err, msg)
	}
	var rpcErr *jetkvm.RPCError
	if ok := asRPCError(err, &rpcErr); ok {
		code := "DEVICE_ERROR"
		if rpcErr.Code == -32602 || rpcErr.Code == -32600 || rpcErr.Code == -32700 {
			code = "USAGE"
		}
		return output.WrapCodedError(code, err, rpcErr.Error())
	}
	if strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "no such host") ||
		strings.Contains(err.Error(), "i/o timeout") || strings.Contains(err.Error(), "context deadline exceeded") {
		return output.WrapCodedError("NETWORK_ERROR", err, err.Error())
	}
	return err
}

// asAPIError is errors.As specialised to jetkvm.APIError.
func asAPIError(err error, target **jetkvm.APIError) bool {
	for err != nil {
		if e, ok := err.(*jetkvm.APIError); ok {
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

// asRPCError is errors.As specialised to jetkvm.RPCError.
func asRPCError(err error, target **jetkvm.RPCError) bool {
	for err != nil {
		if e, ok := err.(*jetkvm.RPCError); ok {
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

// asJSONMap converts any value into a generic JSON map so tables can be
// flattened into dotted key/value rows instead of one wide JSON blob.
func asJSONMap(v any) map[string]any {
	data, err := json.Marshal(v)
	if err != nil {
		return map[string]any{"value": fmt.Sprint(v)}
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{"value": fmt.Sprint(v)}
	}
	return out
}

// commandContext returns the command context or Background when unset.
func commandContext(cmd *cobra.Command) context.Context {
	if cmd != nil && cmd.Context() != nil {
		return cmd.Context()
	}
	return context.Background()
}

// jetkvmSession opens a session and guarantees it is closed.
func jetkvmSession(cmd *cobra.Command, opts jetkvm.SessionOptions) (*jetkvm.Session, func(), error) {
	client, err := jetkvmClient(cmd)
	if err != nil {
		return nil, nil, err
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 20 * time.Second
	}
	if flagDebug && opts.Debugf == nil {
		opts.Debugf = DebugLog
	}
	sess, err := client.Connect(commandContext(cmd), opts)
	if err != nil {
		return nil, nil, cliJetKVMError(err)
	}
	return sess, func() { _ = sess.Close() }, nil
}

// jetkvmDo runs fn with a connected session, always closing the session.
func jetkvmDo(cmd *cobra.Command, opts jetkvm.SessionOptions, fn func(context.Context, *jetkvm.Session) error) error {
	sess, closeFn, err := jetkvmSession(cmd, opts)
	if err != nil {
		return err
	}
	defer closeFn()
	return fn(commandContext(cmd), sess)
}

// ---- command tree ----------------------------------------------------------

var jetkvmCmd = &cobra.Command{
	Use:   "jetkvm",
	Short: "Control a JetKVM Mini (ESP32-P4 KVM-over-IP)",
	Long: `Control a JetKVM Mini (https://github.com/jetkvm/mini).

The Mini speaks a different protocol from the GL.iNet Comet: a small HTTP API
for login/diagnostics/signalling, and a WebRTC session that carries H.264 video
plus JSON-RPC ("rpc") and HID ("hidrpc") data channels. These commands talk to
that protocol directly.

Credentials resolve like the rest of kvm-cli (flags > KVM_* env > GLKVM_* env >
gopass > config file > prompt) except that the Mini has no username.

Examples:
  kvm-cli --url http://192.168.0.248 jetkvm status
  kvm-cli jetkvm info --json
  kvm-cli jetkvm screenshot -o /tmp/screen.jpg
  kvm-cli jetkvm hid type "hello" --enter
  kvm-cli jetkvm rpc getVideoState
  kvm-cli jetkvm methods`,
	Example: `  # Probe the device and print a one-screen summary
  kvm-cli --url http://192.168.0.248 --password "$KVM_PASSWORD" jetkvm status

  # Capture the screen
  kvm-cli jetkvm screenshot -o /tmp/screen.jpg

  # Type text and press Enter
  kvm-cli jetkvm hid type "hello world" --enter

  # Call any JSON-RPC method (see 'jetkvm methods')
  kvm-cli jetkvm rpc getWakeOnLanDevices
  kvm-cli jetkvm rpc setJigglerState --param enabled=true`,
}

func init() {
	jetkvmCmd.AddCommand(
		jetkvmStatusCmd, jetkvmInfoCmd, jetkvmMethodsCmd, jetkvmKeysCmd,
		jetkvmRPCCmd, jetkvmEventsCmd, jetkvmScreenshotCmd, jetkvmHIDCmd,
		jetkvmVideoCmd, jetkvmNetworkCmd, jetkvmUSBCmd, jetkvmDisplayCmd,
		jetkvmStorageCmd, jetkvmMediaCmd, jetkvmPowerCmd, jetkvmTailscaleCmd,
		jetkvmMQTTCmd, jetkvmUpdateCmd, jetkvmCloudCmd, jetkvmMacrosCmd,
		jetkvmJigglerCmd, jetkvmEDIDCmd, jetkvmSystemCmd, jetkvmAuthCmd,
	)
	rootCmd.AddCommand(jetkvmCmd)
}

// ---- status / info ---------------------------------------------------------

var jetkvmStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show a quick device summary (HTTP only, no WebRTC session)",
	Long: `Show the device identity, firmware version, network state, USB/video state and
memory counters. This uses only the HTTP API (/device/status, /device,
/diagnostics), so it is fast and does not open a WebRTC session.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm status\n  kvm-cli jetkvm status --json",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := jetkvmClient(cmd)
		if err != nil {
			return err
		}
		ctx := commandContext(cmd)
		status, err := client.DeviceStatus(ctx)
		if err != nil {
			return cliJetKVMError(err)
		}
		device, err := client.Device(ctx)
		if err != nil {
			return cliJetKVMError(err)
		}
		diag, err := client.Diagnostics(ctx)
		if err != nil {
			return cliJetKVMError(err)
		}
		data := map[string]any{
			"status":   asJSONMap(status),
			"device":   asJSONMap(device),
			"firmware": asJSONMap(diag.Firmware),
			"network":  asJSONMap(diag.Net),
			"usb":      asJSONMap(diag.USBState),
			"stream":   asJSONMap(diag.Stream),
			"memory":   asJSONMap(diag.Memory),
			"uptime":   diag.UptimeSeconds,
		}
		return output.Render(
			output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
			data, GetOutputOptions())
	},
}

var jetkvmInfoCmd = &cobra.Command{
	Use:   "info",
	Short: "Show the full device document (HTTP + one WebRTC session)",
	Long: `Collect the complete device document: public status, the authenticated device
document, diagnostics (firmware, network, USB, video, memory), WebRTC transport
stats, and the live values only available over JSON-RPC (version, capabilities,
video state, network state, HID state).

Use --json for a single machine-readable object; --fields/--jq work as usual.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm info\n  kvm-cli jetkvm info --json --fields capabilities\n  kvm-cli jetkvm info --json --jq .firmware.version",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := jetkvmClient(cmd)
		if err != nil {
			return err
		}
		ctx := commandContext(cmd)
		data := map[string]any{}

		if status, err := client.DeviceStatus(ctx); err == nil {
			data["status"] = asJSONMap(status)
		}
		if device, err := client.Device(ctx); err == nil {
			data["device"] = asJSONMap(device)
		}
		if diag, err := client.Diagnostics(ctx); err == nil {
			data["diagnostics"] = asJSONMap(diag)
		}
		if stats, err := client.WebRTCStats(ctx); err == nil {
			data["transport"] = stats
		}

		sess, closeFn, err := jetkvmSession(cmd, jetkvm.SessionOptions{})
		if err == nil {
			defer closeFn()
			if v, err := sess.LocalVersion(ctx); err == nil {
				data["version"] = asJSONMap(v)
			}
			if caps, err := sess.Call(ctx, "getDeviceCapabilities", nil); err == nil {
				var list []string
				if json.Unmarshal(caps, &list) == nil {
					data["capabilities"] = list
				}
			}
			if video, err := sess.VideoState(ctx); err == nil {
				data["video"] = asJSONMap(video)
			}
			if network, err := sess.NetworkState(ctx); err == nil {
				data["network"] = asJSONMap(network)
			}
			if usb, err := sess.USBStateValue(ctx); err == nil {
				data["usb"] = asJSONMap(usb)
			}
			if hidReady := sess.WaitHIDReady(ctx); hidReady == nil {
				data["hid"] = asJSONMap(sess.HIDState())
			}
		} else {
			data["session_error"] = err.Error()
		}

		return output.Render(
			output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
			data, GetOutputOptions())
	},
}

// ---- methods / keys --------------------------------------------------------

var jetkvmMethodsCmd = &cobra.Command{
	Use:   "methods",
	Short: "List every JSON-RPC method the firmware implements",
	Long: `List the JSON-RPC method catalog extracted from the JetKVM Mini firmware
(components/control_protocol/jetkvm_control.c). Each row shows the method name,
its parameters, whether it mutates state, and a one-line summary.

Any of these can be called with 'kvm-cli jetkvm rpc METHOD'.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm methods\n  kvm-cli jetkvm methods --json\n  kvm-cli jetkvm methods --json --jq '[.[] | select(.mutates)] | length'",
	RunE: func(cmd *cobra.Command, args []string) error {
		rows := make([][]string, 0, len(jetkvm.Methods))
		for _, m := range jetkvm.Methods {
			mutates := "no"
			if m.Mutates {
				mutates = "yes"
			}
			rows = append(rows, []string{m.Name, strings.Join(m.Params, ","), mutates, m.Summary})
		}
		return output.Render(
			output.TableData{Headers: []string{"METHOD", "PARAMS", "MUTATES", "SUMMARY"}, Rows: rows},
			jetkvm.Methods, GetOutputOptions())
	},
}

var jetkvmKeysCmd = &cobra.Command{
	Use:   "keys",
	Short: "List every key code the device accepts",
	Long: `List the DOM KeyboardEvent.code names mapped to USB HID usage IDs by the Mini's
own frontend (frontend/jetkvm-ui/src/keyboardMappings.ts). 'jetkvm hid key' and
'jetkvm hid combo' accept these names plus friendly aliases.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm keys\n  kvm-cli jetkvm keys --plaintext",
	RunE: func(cmd *cobra.Command, args []string) error {
		codes := jetkvm.ValidKeyCodes()
		rows := make([][]string, 0, len(codes))
		for _, c := range codes {
			usage, _ := jetkvm.KeyUsage(c)
			rows = append(rows, []string{c, fmt.Sprintf("0x%02x", usage)})
		}
		return output.Render(
			output.TableData{Headers: []string{"KEY CODE", "HID USAGE"}, Rows: rows},
			codes, GetOutputOptions())
	},
}

// ---- rpc -------------------------------------------------------------------

var jetkvmRPCCmd = &cobra.Command{
	Use:   "rpc METHOD [JSON]",
	Short: "Call any JSON-RPC method",
	Long: `Call a JSON-RPC method on the device and print its result.

Parameters can be supplied three ways (later ones win):
  - a positional JSON object:  jetkvm rpc absMouseReport '{"x":100,"y":200,"buttons":0}'
  - --params '<json>':         jetkvm rpc absMouseReport --params '{"x":100}'
  - --param key=value (repeat): jetkvm rpc setJigglerState --param enabled=true

Values in --param are parsed as JSON when possible (true/false/null/numbers/
strings/objects), so --param enabled=true sends a boolean.

Run 'kvm-cli jetkvm methods' for the catalog.`,
	Args: cobra.RangeArgs(1, 2),
	Example: `  kvm-cli jetkvm rpc getVideoState
  kvm-cli jetkvm rpc getWakeOnLanDevices --json
  kvm-cli jetkvm rpc setStreamQualityFactor --param factor=0.5
  kvm-cli jetkvm rpc absMouseReport '{"x":16000,"y":9000,"buttons":1}'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		method := args[0]
		params := map[string]any{}
		if len(args) == 2 {
			if err := json.Unmarshal([]byte(args[1]), &params); err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid JSON params: %v", err))
			}
		}
		if strings.TrimSpace(jetkvmRPCParams) != "" {
			var fromFlag map[string]any
			if err := json.Unmarshal([]byte(jetkvmRPCParams), &fromFlag); err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid --params JSON: %v", err))
			}
			for k, v := range fromFlag {
				params[k] = v
			}
		}
		for _, pair := range jetkvmRPCPairs {
			key, raw, ok := strings.Cut(pair, "=")
			if !ok || strings.TrimSpace(key) == "" {
				return output.NewCodedError("USAGE", fmt.Sprintf("--param %q must be KEY=VALUE", pair))
			}
			params[key] = parseJSONValue(strings.TrimSpace(raw))
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			raw, err := sess.Call(ctx, method, params)
			if err != nil {
				return cliJetKVMError(err)
			}
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return fmt.Errorf("decode result: %w", err)
			}
			rows := cliFlattenRows("", map[string]any{"result": value})
			return output.Render(output.TableData{Headers: []string{"RESULT", "VALUE"}, Rows: rows}, value, GetOutputOptions())
		})
	},
}

// parseJSONValue decodes a --param value as JSON, falling back to a string.
func parseJSONValue(raw string) any {
	if raw == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err == nil {
		return v
	}
	return raw
}

// ---- events ----------------------------------------------------------------

var jetkvmEventsCmd = &cobra.Command{
	Use:   "events",
	Short: "Stream device notifications (JSON-RPC events)",
	Long: `Open a session and print the device's JSON-RPC notifications as JSON lines:
videoInputState, networkState, usbState, keyboardLedState, keysDownState,
localVersion, deviceCapabilities and so on.

By default it runs for 5 seconds; use --seconds or --count to bound it.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm events\n  kvm-cli jetkvm events --seconds 15\n  kvm-cli jetkvm events --count 5 --json",
	RunE: func(cmd *cobra.Command, args []string) error {
		seconds := jetkvmEventSeconds
		if seconds <= 0 {
			seconds = 5
		}
		ctx, cancel := context.WithTimeout(commandContext(cmd), time.Duration(seconds)*time.Second)
		defer cancel()
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(_ context.Context, sess *jetkvm.Session) error {
			seen := 0
			for {
				select {
				case <-ctx.Done():
					return nil
				case ev, ok := <-sess.Events():
					if !ok {
						return nil
					}
					payload := map[string]any{"method": ev.Method, "params": json.RawMessage(ev.Params)}
					data, err := json.Marshal(payload)
					if err != nil {
						continue
					}
					fmt.Fprintln(os.Stdout, string(data))
					seen++
					if jetkvmEventCount > 0 && seen >= jetkvmEventCount {
						return nil
					}
				}
			}
		})
	},
}

func init() {
	jetkvmRPCCmd.Flags().StringVar(&jetkvmRPCParams, "params", "", "JSON object with the method parameters")
	jetkvmRPCCmd.Flags().StringArrayVar(&jetkvmRPCPairs, "param", nil, "Parameter as KEY=VALUE (repeatable)")
	jetkvmEventsCmd.Flags().IntVar(&jetkvmEventSeconds, "seconds", 5, "How long to listen")
	jetkvmEventsCmd.Flags().IntVar(&jetkvmEventCount, "count", 0, "Stop after N events (0 = no limit)")
}

// ---- screenshot ------------------------------------------------------------

var jetkvmScreenshotCmd = &cobra.Command{
	Use:   "screenshot",
	Short: "Capture a JPEG frame from the H.264 stream",
	Long: `Capture a JPEG frame from the Mini's H.264 video stream.

The device streams H.264 over WebRTC; kvm-cli depacketizes an IDR access unit
and decodes it with ffmpeg (found on PATH, or $KVM_FFMPEG). The default output
is a timestamped file in the scratch directory; '-o -' writes the JPEG to
stdout. --region and --scale behave like the GLKVM 'screenshot' command.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm screenshot\n  kvm-cli jetkvm screenshot -o /tmp/screen.jpg\n  kvm-cli jetkvm screenshot --region 0,0,960,540 --scale 2",
	RunE: func(cmd *cobra.Command, args []string) error {
		out := strings.TrimSpace(flagShotOutput)
		if out == "" {
			dir, err := ScratchDir()
			if err != nil {
				return err
			}
			out, err = scratch.PathIn(dir, "jetkvm-screenshot", ".jpg")
			if err != nil {
				return err
			}
		}
		toStdout := out == "-"
		opts := GetOutputOptions()
		if toStdout && opts.Mode != output.ModeTable {
			return output.NewCodedError("USAGE", "-o - writes raw JPEG to stdout and cannot be combined with a structured format")
		}

		var jpg []byte
		err := jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			data, err := sess.Screenshot(ctx)
			if err != nil {
				return err
			}
			jpg = data
			return nil
		})
		if err != nil {
			return err
		}

		w, h := 0, 0
		if dw, dh, ok := jpegDimensions(jpg); ok {
			w, h = dw, dh
		}
		sourceW, sourceH := w, h
		frame, regionMeta, scale, err := shotApplyCrop(shotOptions{Region: parsedJetKVMRegion(), Scale: flagShotScale},
			shotFrame{Data: jpg, Width: w, Height: h})
		if err != nil {
			return err
		}
		jpg, w, h = frame.Data, frame.Width, frame.Height

		if toStdout {
			if _, err := os.Stdout.Write(jpg); err != nil {
				return fmt.Errorf("write jpeg to stdout: %w", err)
			}
			fmt.Fprintf(os.Stderr, "Wrote %d bytes of JPEG to stdout\n", len(jpg))
			return nil
		}
		if err := os.WriteFile(out, jpg, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", out, err)
		}
		fmt.Fprintf(os.Stderr, "Saved %s (%d bytes, %dx%d)\n", out, len(jpg), w, h)
		if opts.Mode == output.ModeTable {
			return nil
		}
		info := screenshotInfo{
			Path: out, Bytes: len(jpg), Width: w, Height: h,
			SourceWidth: sourceW, SourceHeight: sourceH,
			Region: regionMeta, Scale: scale, Frames: 1,
		}
		return output.Render(output.TableData{}, []screenshotInfo{info}, opts)
	},
}

// parsedJetKVMRegion parses the shared --region flag for the JetKVM capture path.
func parsedJetKVMRegion() *elements.Region {
	s := strings.TrimSpace(flagShotRegion)
	if s == "" {
		return nil
	}
	r, err := elements.ParseRegion(s)
	if err != nil {
		return nil
	}
	return &r
}

func init() {
	jetkvmScreenshotCmd.Flags().StringVarP(&flagShotOutput, "output", "o", "", "Output file (default: scratch dir), or - for stdout")
	jetkvmScreenshotCmd.Flags().StringVar(&flagShotRegion, "region", "", "Crop to X1,Y1,X2,Y2 source pixels")
	jetkvmScreenshotCmd.Flags().Float64Var(&flagShotScale, "scale", 0, "Upscale factor (nearest-neighbor; default 1)")
}
