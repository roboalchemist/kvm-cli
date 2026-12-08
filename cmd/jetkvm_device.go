package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
	"github.com/roboalchemist/kvm-cli/pkg/output"
	"github.com/spf13/cobra"
)

// ---- shared helpers --------------------------------------------------------

// renderJetKVM renders one decoded JSON value.
func renderJetKVM(raw []byte, err error) error {
	if err != nil {
		return cliJetKVMError(err)
	}
	var value any
	if uerr := json.Unmarshal(raw, &value); uerr != nil {
		return fmt.Errorf("decode result: %w", uerr)
	}
	return output.Render(
		output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", map[string]any{"result": value})},
		value, GetOutputOptions())
}

// jetkvmRead builds a command that connects and calls one read-only method.
func jetkvmRead(use, short, method string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
				return renderJetKVM(sess.Call(ctx, method, nil))
			})
		},
	}
}

// parseBoolArg accepts on/off/true/false/1/0/yes/no.
func parseBoolArg(raw string) (any, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "on", "yes", "enable", "enabled":
		return true, nil
	case "0", "false", "off", "no", "disable", "disabled":
		return false, nil
	}
	return nil, fmt.Errorf("expected on/off/true/false, got %q", raw)
}

// parseJSONArg parses a JSON object argument.
func parseJSONArg(raw string) (any, error) {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	return v, nil
}

// parseNumberArg parses a number argument.
func parseNumberArg(raw string) (any, error) {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("invalid number: %v", err)
	}
	return v, nil
}

// ---- video -----------------------------------------------------------------

var jetkvmVideoCmd = &cobra.Command{
	Use:   "video",
	Short: "Inspect and configure the H.264 video pipeline",
	Long:  "Read the video mode, quality, codecs, EDID and sleep settings of the Mini.",
}

var jetkvmVideoStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show video state, quality, codec and EDID summary",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			if st, err := sess.VideoState(ctx); err == nil {
				data["state"] = st
			}
			for key, method := range map[string]string{
				"quality": "getStreamQualityFactor",
				"codec":   "getVideoCodecPreference",
				"codecs":  "getSupportedVideoCodecs",
				"sleep":   "getVideoSleepMode",
				"log":     "getVideoLogStatus",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmVideoQualityCmd = &cobra.Command{
	Use:     "quality [FACTOR]",
	Short:   "Get or set the video quality factor (0 = auto)",
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm video quality\n  kvm-cli jetkvm video quality 0.5\n  kvm-cli jetkvm video quality 0",
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getStreamQualityFactor"
		var params any
		if len(args) == 1 {
			v, err := parseNumberArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setStreamQualityFactor"
			params = map[string]any{"factor": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmVideoCodecCmd = &cobra.Command{
	Use:     "codec [CODEC]",
	Short:   "Get or set the preferred video codec",
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm video codec\n  kvm-cli jetkvm video codec h264",
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getVideoCodecPreference"
		var params any
		if len(args) == 1 {
			method = "setVideoCodecPreference"
			params = map[string]any{"codec": strings.ToLower(args[0])}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmVideoPauseCmd = &cobra.Command{
	Use:   "pause",
	Short: "Pause or resume the video stream (affects every viewer)",
	Long: `Set the device-wide video pause flag. Video is paused until this command is run
with --off (or the device reboots); the flag is not tied to one session.`,
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm video pause\n  kvm-cli jetkvm video pause --off",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setVideoStreamPaused", map[string]any{"paused": !jetkvmVideoResume}))
		})
	},
}

var jetkvmVideoResume bool

var jetkvmVideoSleepOff bool

var jetkvmVideoSleepCmd = &cobra.Command{
	Use:   "sleep [SECONDS]",
	Short: "Get or set the video sleep (idle) duration",
	Long: `Without an argument, show the video sleep setting. With a number of seconds,
set the idle delay; -1 disables video sleep.`,
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm video sleep\n  kvm-cli jetkvm video sleep 300\n  kvm-cli jetkvm video sleep -1",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		method := "getVideoSleepMode"
		var params any
		if jetkvmVideoSleepOff {
			method = "setVideoSleepMode"
			params = map[string]any{"duration": -1}
		} else if len(args) == 1 {
			n, err := strconv.Atoi(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid duration %q", args[0]))
			}
			method = "setVideoSleepMode"
			params = map[string]any{"duration": n}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// ---- network ---------------------------------------------------------------

var jetkvmNetworkCmd = &cobra.Command{
	Use:   "network",
	Short: "Inspect and configure network and Wi-Fi",
	Long:  "Read live network state, persisted settings, Wi-Fi networks, MAC mode and hostnames.",
}

var jetkvmNetworkStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show live network state and persisted settings",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			if st, err := sess.NetworkState(ctx); err == nil {
				data["state"] = st
			}
			for key, method := range map[string]string{
				"settings": "getNetworkSettings",
				"wifi":     "getWifiSettings",
				"hotspot":  "getWifiAccessPoint",
				"mac":      "getMacAddressSettings",
				"public":   "getPublicIPAddresses",
				"hosts":    "getExtraHostnames",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmNetworkWiFiCmd = &cobra.Command{
	Use:   "wifi",
	Short: "Inspect and join Wi-Fi networks",
}

var jetkvmNetworkWiFiScanCmd = &cobra.Command{
	Use:   "scan",
	Short: "Scan for visible Wi-Fi networks (blocks for a few seconds)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			raw, err := sess.Call(ctx, "scanWifiNetworks", nil)
			return renderJetKVM(raw, err)
		})
	},
}

var jetkvmNetworkWiFiConnectCmd = &cobra.Command{
	Use:   "connect SSID",
	Short: "Save a Wi-Fi network and join it",
	Long: `Save the network (saveWifiNetwork) and then join it (connectWifiNetwork). The
password is read from --password; without it the network is saved as an open
network. The password is never echoed.`,
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm network wifi connect MyNet --password 'secret'",
	RunE: func(cmd *cobra.Command, args []string) error {
		ssid := args[0]
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			if _, err := sess.Call(ctx, "saveWifiNetwork", map[string]any{"ssid": ssid, "password": jetkvmWiFiPassword}); err != nil {
				return cliJetKVMError(err)
			}
			if _, err := sess.Call(ctx, "connectWifiNetwork", map[string]any{"ssid": ssid}); err != nil {
				return cliJetKVMError(err)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Saved and connecting to %s\n", ssid)
			return nil
		})
	},
}

var jetkvmWiFiPassword string

var jetkvmNetworkWiFiForgetCmd = &cobra.Command{
	Use:   "forget SSID",
	Short: "Forget a saved Wi-Fi network",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "removeWifiNetwork", map[string]any{"ssid": args[0]}))
		})
	},
}

var jetkvmNetworkWiFiBandCmd = &cobra.Command{
	Use:     "band [BAND]",
	Short:   "Get or set the Wi-Fi band",
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm network wifi band\n  kvm-cli jetkvm network wifi band 5ghz",
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getWifiSettings"
		var params any
		if len(args) == 1 {
			method = "setWifiBand"
			params = map[string]any{"band": args[0]}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmNetworkHotspotCmd = &cobra.Command{
	Use:     "hotspot [on|off]",
	Short:   "Get, enable or disable the Wi-Fi hotspot",
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm network hotspot\n  kvm-cli jetkvm network hotspot on",
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getWifiAccessPoint"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setWifiAccessPoint"
			params = map[string]any{"enabled": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmNetworkHostnamesCmd = &cobra.Command{
	Use:     "hostnames [NAME,...]",
	Short:   "Get or set extra mDNS hostnames",
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm network hostnames\n  kvm-cli jetkvm network hostnames kvm,bench",
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getExtraHostnames"
		var params any
		if len(args) == 1 {
			parts := strings.Split(args[0], ",")
			list := make([]string, 0, len(parts))
			for _, p := range parts {
				if p = strings.TrimSpace(p); p != "" {
					list = append(list, p)
				}
			}
			method = "setExtraHostnames"
			params = map[string]any{"hostnames": list}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// ---- usb -------------------------------------------------------------------

var jetkvmUSBCmd = &cobra.Command{
	Use:   "usb",
	Short: "Inspect the USB gadget and its functions",
	Long:  "Read USB state, emulation, devices, configuration and debugging settings.",
}

var jetkvmUSBStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show USB state, emulation, devices and debugging",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			for key, method := range map[string]string{
				"state":     "getUSBState",
				"emulation": "getUsbEmulationState",
				"devices":   "getUsbDevices",
				"config":    "getUsbConfig",
				"debugging": "getUsbDebuggingState",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmUSBEmulationCmd = &cobra.Command{
	Use:   "emulation [on|off]",
	Short: "Get, enable or disable USB emulation",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getUsbEmulationState"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setUsbEmulationState"
			params = map[string]any{"enabled": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmUSBDeviceCmd = &cobra.Command{
	Use:     "device NAME [on|off]",
	Short:   "Get, enable or disable one USB device function",
	Args:    cobra.RangeArgs(1, 2),
	Example: "  kvm-cli jetkvm usb device\n  kvm-cli jetkvm usb device disk on",
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
				return renderJetKVM(sess.Call(ctx, "getUsbDevices", nil))
			})
		}
		v, err := parseBoolArg(args[1])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setUsbDeviceState", map[string]any{"device": args[0], "enabled": v}))
		})
	},
}

var jetkvmUSBDebugCmd = &cobra.Command{
	Use:   "debugging [on|off]",
	Short: "Get, enable or disable USB debugging (CDC)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getUsbDebuggingState"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setUsbDebuggingState"
			params = map[string]any{"enabled": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// ---- display ---------------------------------------------------------------

var jetkvmDisplayCmd = &cobra.Command{
	Use:   "display",
	Short: "Control the local 240x240 display",
	Long:  "Read and set the local display rotation, backlight and on/off schedule.",
}

var jetkvmDisplayStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show rotation, backlight and schedule",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			for key, method := range map[string]string{
				"rotation":  "getDisplayRotation",
				"backlight": "getBacklightSettings",
				"schedule":  "getDisplaySchedule",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmDisplayRotationCmd = &cobra.Command{
	Use:   "rotation [DEGREES]",
	Short: "Get or set the display rotation (0/90/180/270)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getDisplayRotation"
		var params any
		if len(args) == 1 {
			deg, err := strconv.Atoi(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid rotation %q", args[0]))
			}
			method = "setDisplayRotation"
			params = map[string]any{"params": map[string]any{"rotation": strconv.Itoa(deg)}}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmDisplayBacklightCmd = &cobra.Command{
	Use:   "backlight [PERCENT]",
	Short: "Get or set the display backlight brightness",
	Long: `Without an argument, print the current backlight settings. With a percentage,
set max_brightness (0..100 maps to the firmware's 0..255) while preserving the
dim/off timers.`,
	Args:    cobra.MaximumNArgs(1),
	Example: "  kvm-cli jetkvm display backlight\n  kvm-cli jetkvm display backlight 35",
	RunE: func(cmd *cobra.Command, args []string) error {
		pct := -1
		if len(args) == 1 {
			v, err := strconv.Atoi(args[0])
			if err != nil || v < 0 || v > 255 {
				return output.NewCodedError("USAGE", "brightness must be 0..255")
			}
			pct = v
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			if pct < 0 {
				return renderJetKVM(sess.Call(ctx, "getBacklightSettings", nil))
			}
			current, err := sess.Call(ctx, "getBacklightSettings", nil)
			if err != nil {
				return cliJetKVMError(err)
			}
			var cur struct {
				DimAfter int `json:"dim_after"`
				OffAfter int `json:"off_after"`
			}
			if err := json.Unmarshal(current, &cur); err != nil {
				return fmt.Errorf("decode backlight settings: %w", err)
			}
			params := map[string]any{"params": map[string]any{
				"max_brightness": pct,
				"dim_after":      cur.DimAfter,
				"off_after":      cur.OffAfter,
			}}
			if _, err := sess.Call(ctx, "setBacklightSettings", params); err != nil {
				return cliJetKVMError(err)
			}
			return renderJetKVM(sess.Call(ctx, "getBacklightSettings", nil))
		})
	},
}

// ---- storage ---------------------------------------------------------------

var jetkvmStorageCmd = &cobra.Command{
	Use:   "storage",
	Short: "Inspect the TF card and downloads",
	Long:  "Read TF card state and space, list files, and manage downloads.",
}

var jetkvmStorageStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show TF card state and free space",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			if st, err := sess.StorageState(ctx); err == nil {
				data["state"] = st
			}
			if sp, err := sess.StorageSpace(ctx); err == nil {
				data["space"] = sp
			}
			if dl, err := sess.Call(ctx, "getStorageDownloadState", nil); err == nil {
				var v any
				if json.Unmarshal(dl, &v) == nil {
					data["download"] = v
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmStorageListCmd = &cobra.Command{
	Use:   "list",
	Short: "List files on the TF card",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			files, err := sess.ListStorageFiles(ctx)
			if err != nil {
				return cliJetKVMError(err)
			}
			rows := make([][]string, 0, len(files))
			for _, f := range files {
				rows = append(rows, []string{f.Name, strconv.FormatInt(f.Size, 10)})
			}
			return output.Render(output.TableData{Headers: []string{"FILE", "BYTES"}, Rows: rows}, files, GetOutputOptions())
		})
	},
}

var jetkvmStorageDownloadCmd = &cobra.Command{
	Use:     "download URL FILENAME",
	Short:   "Download a URL straight to the TF card",
	Args:    cobra.ExactArgs(2),
	Example: "  kvm-cli jetkvm storage download https://example.com/disk.iso disk.iso",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "startStorageDownload", map[string]any{"url": args[0], "filename": args[1]}))
		})
	},
}

var jetkvmStorageDeleteCmd = &cobra.Command{
	Use:   "delete FILENAME",
	Short: "Delete a file from the TF card — DESTRUCTIVE",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmStorageDeleteYes, fmt.Sprintf("delete %s from the TF card", args[0])); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "deleteStorageFile", map[string]any{"filename": args[0]}))
		})
	},
}

var (
	jetkvmStorageDeleteYes bool
	jetkvmStorageFormatYes bool
)

var jetkvmStorageFormatCmd = &cobra.Command{
	Use:   "format",
	Short: "Format the TF card — DESTRUCTIVE",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmStorageFormatYes, "erase and reformat the TF card"); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "formatStorage", nil))
		})
	},
}

// ---- virtual media ---------------------------------------------------------

var jetkvmMediaCmd = &cobra.Command{
	Use:   "media",
	Short: "Mount and unmount virtual media",
	Long:  "Mount an image from a URL or the TF card, check URLs, and unmount.",
}

var jetkvmMediaStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show the mounted image",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			st, err := sess.VirtualMediaState(ctx)
			if err != nil {
				return cliJetKVMError(err)
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", map[string]any{"media": st})},
				st, GetOutputOptions())
		})
	},
}

var jetkvmMediaCheckCmd = &cobra.Command{
	Use:   "check URL",
	Short: "Validate a virtual-media URL",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "checkMountUrl", map[string]any{"url": args[0]}))
		})
	},
}

var jetkvmMediaMountCmd = &cobra.Command{
	Use:   "mount SOURCE",
	Short: "Mount an image from a URL or the TF card",
	Long: `Mount an image. A source starting with http:// or https:// is mounted over HTTP;
anything else is treated as a filename on the TF card. --mode selects cdrom or
disk.`,
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm media mount https://example.com/ubuntu.iso\n  kvm-cli jetkvm media mount ubuntu.iso --mode disk",
	RunE: func(cmd *cobra.Command, args []string) error {
		source := args[0]
		mode := "CDROM"
		if strings.EqualFold(jetkvmMediaMode, "disk") || strings.EqualFold(jetkvmMediaMode, "hdd") {
			mode = "Disk"
		}
		var method string
		params := map[string]any{"mode": mode}
		if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
			method = "mountWithHTTP"
			params["url"] = source
		} else {
			method = "mountWithStorage"
			params["filename"] = source
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmMediaMode string

var jetkvmMediaInstallerCmd = &cobra.Command{
	Use:   "mount-installer",
	Short: "Mount the built-in OS Services installer image",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "mountBuiltinInstaller", nil))
		})
	},
}

var jetkvmMediaUnmountCmd = &cobra.Command{
	Use:   "unmount",
	Short: "Unmount the current virtual media",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "unmountImage", nil))
		})
	},
}

// ---- power / wake-on-LAN ---------------------------------------------------

var jetkvmPowerCmd = &cobra.Command{
	Use:   "power",
	Short: "Wake the host and manage Wake-on-LAN devices",
	Long: `The Mini has no ATX controller; power control is Wake-on-LAN. Use 'wake' for the
configured host, or 'wol-send' for an arbitrary MAC.`,
	Example: "  kvm-cli jetkvm power wake\n  kvm-cli jetkvm power wol-list\n  kvm-cli jetkvm power wol-send AA:BB:CC:DD:EE:FF",
}

var jetkvmPowerWakeCmd = &cobra.Command{
	Use:   "wake",
	Short: "Send a Wake-on-LAN packet to the configured host",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "wakeHost", nil))
		})
	},
}

var jetkvmPowerWOLListCmd = &cobra.Command{
	Use:   "wol-list",
	Short: "List saved Wake-on-LAN devices",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			devices, err := sess.WakeOnLanDevices(ctx)
			if err != nil {
				return cliJetKVMError(err)
			}
			rows := make([][]string, 0, len(devices))
			for _, d := range devices {
				rows = append(rows, []string{d.Name, d.MAC, d.Broadcast})
			}
			return output.Render(output.TableData{Headers: []string{"NAME", "MAC", "BROADCAST"}, Rows: rows}, devices, GetOutputOptions())
		})
	},
}

var jetkvmPowerWOLSendCmd = &cobra.Command{
	Use:     "wol-send MAC",
	Short:   "Send a Wake-on-LAN magic packet to a MAC address",
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm power wol-send AA:BB:CC:DD:EE:FF --broadcast 192.168.1.255",
	RunE: func(cmd *cobra.Command, args []string) error {
		params := map[string]any{"macAddress": args[0]}
		if jetkvmWOLBroadcast != "" {
			params["broadcastIP"] = jetkvmWOLBroadcast
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "sendWOLMagicPacket", params))
		})
	},
}

var jetkvmWOLBroadcast string

var jetkvmPowerWOLAddCmd = &cobra.Command{
	Use:     "wol-add MAC",
	Short:   "Add a Wake-on-LAN device",
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm power wol-add AA:BB:CC:DD:EE:FF --name desktop",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			devices, err := sess.WakeOnLanDevices(ctx)
			if err != nil {
				return cliJetKVMError(err)
			}
			devices = append(devices, jetkvm.WOLDevice{Name: jetkvmWOLName, MAC: args[0], Broadcast: jetkvmWOLBroadcast})
			return renderJetKVM(sess.Call(ctx, "setWakeOnLanDevices", map[string]any{"params": map[string]any{"devices": devices}}))
		})
	},
}

var jetkvmPowerWOLRemoveCmd = &cobra.Command{
	Use:   "wol-remove MAC",
	Short: "Remove a Wake-on-LAN device",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			devices, err := sess.WakeOnLanDevices(ctx)
			if err != nil {
				return cliJetKVMError(err)
			}
			kept := devices[:0]
			for _, d := range devices {
				if !strings.EqualFold(d.MAC, args[0]) {
					kept = append(kept, d)
				}
			}
			return renderJetKVM(sess.Call(ctx, "setWakeOnLanDevices", map[string]any{"params": map[string]any{"devices": kept}}))
		})
	},
}

var jetkvmWOLName string

// ---- tailscale -------------------------------------------------------------

var jetkvmTailscaleCmd = &cobra.Command{
	Use:     "tailscale",
	Short:   "Inspect and control the Tailscale client",
	Example: "  kvm-cli jetkvm tailscale status\n  kvm-cli jetkvm tailscale enable\n  kvm-cli jetkvm tailscale login --auth-key tskey-...",
}

var jetkvmTailscaleStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show Tailscale status, config and control URL",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			for key, method := range map[string]string{
				"status":     "getTailscaleStatus",
				"config":     "getTailscaleConfig",
				"controlUrl": "getTailscaleControlURL",
				"onlyAccess": "getTailscaleOnlyAccess",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmTailscaleEnableCmd = &cobra.Command{
	Use:   "enable [on|off]",
	Short: "Enable or disable Tailscale",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		enabled := true
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			enabled = v.(bool)
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setTailscaleConfig", map[string]any{"enabled": enabled}))
		})
	},
}

var jetkvmTailscaleAuthKey string

var jetkvmTailscaleLoginCmd = &cobra.Command{
	Use:     "login",
	Short:   "Log in to Tailscale with an auth key",
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm tailscale login --auth-key tskey-auth-...",
	RunE: func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(jetkvmTailscaleAuthKey) == "" {
			return output.NewCodedError("USAGE", "--auth-key is required")
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setTailscaleConfig", map[string]any{"enabled": true, "authKey": jetkvmTailscaleAuthKey}))
		})
	},
}

var jetkvmTailscaleLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Log out of Tailscale",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "logoutTailscale", nil))
		})
	},
}

// ---- mqtt ------------------------------------------------------------------

var jetkvmMQTTCmd = &cobra.Command{
	Use:     "mqtt",
	Short:   "Inspect and configure MQTT",
	Example: "  kvm-cli jetkvm mqtt status\n  kvm-cli jetkvm mqtt settings --json",
}

var jetkvmMQTTStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show MQTT connection status and settings",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			if st, err := sess.MqttStatus(ctx); err == nil {
				data["status"] = st
			}
			if raw, err := sess.Call(ctx, "getMqttSettings", nil); err == nil {
				var v any
				if json.Unmarshal(raw, &v) == nil {
					data["settings"] = v
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmMQTTSetCmd = &cobra.Command{
	Use:     "set JSON",
	Short:   "Replace the MQTT settings with a JSON object",
	Args:    cobra.ExactArgs(1),
	Example: `  kvm-cli jetkvm mqtt set '{"enabled":true,"broker":"tcp://broker:1883"}'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := parseJSONArg(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setMqttSettings", map[string]any{"settings": v}))
		})
	},
}

var jetkvmMQTTTestCmd = &cobra.Command{
	Use:   "test JSON",
	Short: "Test an MQTT broker connection",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := parseJSONArg(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "testMqttConnection", map[string]any{"settings": v}))
		})
	},
}

// ---- update ----------------------------------------------------------------

var jetkvmUpdateCmd = &cobra.Command{
	Use:     "update",
	Short:   "Inspect and trigger firmware updates",
	Example: "  kvm-cli jetkvm update status\n  kvm-cli jetkvm update check\n  kvm-cli jetkvm update install --yes",
}

var jetkvmUpdateStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show update status, auto-update and channel settings",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			if st, err := sess.UpdateStatusValue(ctx); err == nil {
				data["status"] = st
			}
			for key, method := range map[string]string{
				"auto":    "getAutoUpdateState",
				"channel": "getDevChannelState",
				"pending": "isUpdatePending",
				"apiUrl":  "getUpdateApiUrl",
				"version": "getLocalVersion",
			} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmUpdateCheckCmd = &cobra.Command{
	Use:     "check",
	Short:   "Check for available updates without installing",
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm update check\n  kvm-cli jetkvm update check --pre-release",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			raw, err := sess.Call(ctx, "checkUpdateComponents", map[string]any{"params": map[string]any{}, "includePreRelease": jetkvmUpdatePre})
			return renderJetKVM(raw, err)
		})
	},
}

var jetkvmUpdatePre bool

var jetkvmUpdateAutoCmd = &cobra.Command{
	Use:   "auto [on|off]",
	Short: "Get, enable or disable automatic updates",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getAutoUpdateState"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setAutoUpdateState"
			params = map[string]any{"enabled": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmUpdateChannelCmd = &cobra.Command{
	Use:   "channel [on|off]",
	Short: "Get, enable or disable the development update channel",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getDevChannelState"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setDevChannelState"
			params = map[string]any{"enabled": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmUpdateInstallYes bool

var jetkvmUpdateInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install the latest firmware — DESTRUCTIVE",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmUpdateInstallYes, "download and install a firmware update (the device reboots)"); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "tryUpdate", nil))
		})
	},
}

var jetkvmUpdateURLCmd = &cobra.Command{
	Use:   "url [URL]",
	Short: "Get or set the update server base URL",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getUpdateApiUrl"
		var params any
		if len(args) == 1 {
			method = "setUpdateApiUrl"
			params = map[string]any{"url": args[0]}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// ---- cloud -----------------------------------------------------------------

var jetkvmCloudCmd = &cobra.Command{
	Use:   "cloud",
	Short: "Inspect JetKVM Cloud registration",
}

var jetkvmCloudStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show cloud registration and connection state",
	Args:  cobra.NoArgs,
	RunE:  jetkvmRead("status", "Show cloud registration and connection state", "getCloudState").RunE,
}

var jetkvmCloudDeregisterYes bool

var jetkvmCloudDeregisterCmd = &cobra.Command{
	Use:   "deregister",
	Short: "Remove the device from JetKVM Cloud — DESTRUCTIVE",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmCloudDeregisterYes, "deregister this device from JetKVM Cloud"); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "deregisterDevice", nil))
		})
	},
}

// ---- macros ----------------------------------------------------------------

var jetkvmMacrosCmd = &cobra.Command{
	Use:     "macros",
	Short:   "Manage keyboard macros",
	Example: "  kvm-cli jetkvm macros list\n  kvm-cli jetkvm macros run '{\"name\":\"login\"}'",
}

var jetkvmMacrosListCmd = &cobra.Command{
	Use:   "list",
	Short: "List saved keyboard macros",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "getKeyboardMacros", nil))
		})
	},
}

var jetkvmMacrosSetCmd = &cobra.Command{
	Use:   "set JSON",
	Short: "Replace the saved keyboard macros with a JSON array",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := parseJSONArg(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setKeyboardMacros", map[string]any{"params": map[string]any{"macros": v}}))
		})
	},
}

var jetkvmMacrosRunCmd = &cobra.Command{
	Use:     "run NAME",
	Short:   "Play a saved keyboard macro by name",
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm macros list\n  kvm-cli jetkvm macros run login",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "runKeyboardMacro", map[string]any{"macro": args[0]}))
		})
	},
}

var jetkvmMacrosCancelCmd = &cobra.Command{
	Use:   "cancel",
	Short: "Cancel the running keyboard macro",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmHIDMacroCancelCmd.RunE(cmd, args)
	},
}

// ---- jiggler ---------------------------------------------------------------

var jetkvmJigglerCmd = &cobra.Command{
	Use:   "jiggler",
	Short: "Control the mouse jiggler",
}

var jetkvmJigglerStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show jiggler state and configuration",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			data := map[string]any{}
			for key, method := range map[string]string{"state": "getJigglerState", "config": "getJigglerConfig"} {
				if raw, err := sess.Call(ctx, method, nil); err == nil {
					var v any
					if json.Unmarshal(raw, &v) == nil {
						data[key] = v
					}
				}
			}
			return output.Render(
				output.TableData{Headers: []string{"PROPERTY", "VALUE"}, Rows: cliFlattenRows("", data)},
				data, GetOutputOptions())
		})
	},
}

var jetkvmJigglerSetCmd = &cobra.Command{
	Use:   "set [on|off]",
	Short: "Enable or disable the jiggler",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := parseBoolArg(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setJigglerState", map[string]any{"enabled": v}))
		})
	},
}

var jetkvmJigglerConfigCmd = &cobra.Command{
	Use:   "config [JSON]",
	Short: "Get or set the jiggler configuration",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getJigglerConfig"
		var params any
		if len(args) == 1 {
			v, err := parseJSONArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setJigglerConfig"
			params = map[string]any{"jigglerConfig": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// ---- edid ------------------------------------------------------------------

var jetkvmEDIDCmd = &cobra.Command{
	Use:     "edid",
	Short:   "Inspect and set the HDMI EDID",
	Example: "  kvm-cli jetkvm edid get\n  kvm-cli jetkvm edid presets\n  kvm-cli jetkvm edid set 1080p60",
}

var jetkvmEDIDGetCmd = &cobra.Command{
	Use:   "get",
	Short: "Show the current EDID",
	Args:  cobra.NoArgs,
	RunE:  jetkvmRead("get", "Show the current EDID", "getEDID").RunE,
}

var jetkvmEDIDPresetsCmd = &cobra.Command{
	Use:   "presets",
	Short: "List the EDID presets",
	Args:  cobra.NoArgs,
	RunE:  jetkvmRead("presets", "List the EDID presets", "getEDIDPresets").RunE,
}

var jetkvmEDIDSetCmd = &cobra.Command{
	Use:   "set VALUE",
	Short: "Set the EDID (hex blob or preset name)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "setEDID", map[string]any{"edid": args[0]}))
		})
	},
}

// ---- system ----------------------------------------------------------------

var jetkvmSystemCmd = &cobra.Command{
	Use:     "system",
	Short:   "Device-level settings: reboot, TLS, audio, sessions",
	Example: "  kvm-cli jetkvm system reboot --yes\n  kvm-cli jetkvm system tls\n  kvm-cli jetkvm system session-timeout 60",
}

var jetkvmSystemRebootYes bool

var jetkvmSystemRebootCmd = &cobra.Command{
	Use:   "reboot",
	Short: "Reboot the device — DESTRUCTIVE",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmSystemRebootYes, "reboot the JetKVM Mini"); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "reboot", map[string]any{"force": true}))
		})
	},
}

var jetkvmSystemFactoryYes bool

var jetkvmSystemFactoryCmd = &cobra.Command{
	Use:   "factory-reset",
	Short: "Erase configuration and reboot — DESTRUCTIVE",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := vmRequireYes(jetkvmSystemFactoryYes, "erase all configuration and factory-reset the device"); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, "factoryReset", nil))
		})
	},
}

var jetkvmSystemTLSCmd = &cobra.Command{
	Use:   "tls [on|off]",
	Short: "Get, enable or disable HTTPS",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getTLSState"
		var params any
		if len(args) == 1 {
			v, err := parseBoolArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			mode := "disabled"
			if v.(bool) {
				mode = "self-signed"
			}
			method = "setTLSState"
			params = map[string]any{"state": map[string]any{"mode": mode}}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmSystemSessionCmd = &cobra.Command{
	Use:   "session-timeout [MINUTES]",
	Short: "Get or set the local login session timeout",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getLocalAuthSessionTimeout"
		var params any
		if len(args) == 1 {
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 0 {
				return output.NewCodedError("USAGE", "timeout must be a non-negative number of minutes")
			}
			method = "setLocalAuthSessionTimeout"
			params = map[string]any{"timeoutMinutes": n}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmSystemAudioCmd = &cobra.Command{
	Use:   "audio [JSON]",
	Short: "Get or set the host audio configuration",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getAudioConfig"
		var params any
		if len(args) == 1 {
			v, err := parseJSONArg(args[0])
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			method = "setAudioConfig"
			params = map[string]any{"params": v}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmSystemKeyboardLayoutCmd = &cobra.Command{
	Use:   "keyboard-layout [LAYOUT]",
	Short: "Get or set the keyboard layout",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getKeyboardLayout"
		var params any
		if len(args) == 1 {
			method = "setKeyboardLayout"
			params = map[string]any{"layout": args[0]}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

var jetkvmSystemTimezonesCmd = &cobra.Command{
	Use:   "timezones",
	Short: "List the timezones the device knows",
	Args:  cobra.NoArgs,
	RunE:  jetkvmRead("timezones", "List the timezones the device knows", "getTimezones").RunE,
}

var jetkvmSystemMACCmd = &cobra.Command{
	Use:   "mac [SOURCE]",
	Short: "Get or set the MAC address source",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		method := "getMacAddressSettings"
		var params any
		if len(args) == 1 {
			method = "setMacAddressSettings"
			params = map[string]any{"source": args[0]}
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
			return renderJetKVM(sess.Call(ctx, method, params))
		})
	},
}

// jetkvmWord renders a two-way word for table rows.
func jetkvmWord(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

// ---- auth ------------------------------------------------------------------

var jetkvmAuthCmd = &cobra.Command{
	Use:     "auth",
	Short:   "Check and manage the local login session",
	Example: "  kvm-cli jetkvm auth status\n  kvm-cli jetkvm auth check\n  kvm-cli jetkvm auth logout",
}

var jetkvmAuthLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Force a login and report the device identity",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runAuthLogin(cmd, args)
	},
}

var jetkvmAuthLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Terminate the device session",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runAuthLogout(cmd, args)
	},
}

var jetkvmAuthStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show the resolved URL and session state",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		creds, err := jetkvmCredentials(cmd)
		if err != nil {
			return err
		}
		client, err := jetkvmClient(cmd)
		if err != nil {
			return err
		}
		ctx := commandContext(cmd)
		device, devErr := client.Device(ctx)
		status, stErr := client.DeviceStatus(ctx)
		data := map[string]any{
			"url":      creds.URL,
			"password": "<configured>",
			"loggedIn": devErr == nil,
		}
		if devErr == nil {
			data["device"] = device
		}
		if stErr == nil {
			data["status"] = status
		}
		rows := [][]string{
			{"url", creds.URL},
			{"session", jetkvmWord(devErr == nil, "valid", "invalid")},
		}
		if device != nil {
			rows = append(rows, []string{"device id", device.DeviceID}, []string{"auth mode", device.AuthMode})
		}
		if status != nil {
			rows = append(rows, []string{"sku", status.SKU}, []string{"setup", fmt.Sprint(status.IsSetup)})
		}
		return output.Render(output.TableData{Headers: []string{"FIELD", "VALUE"}, Rows: rows}, data, GetOutputOptions())
	},
}

var jetkvmAuthCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "Exit non-zero unless the session is valid",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := jetkvmClient(cmd)
		if err != nil {
			return err
		}
		if _, err := client.Device(commandContext(cmd)); err != nil {
			return output.WrapCodedError("AUTH_INVALID", err, "device rejected the login session")
		}
		fmt.Fprintln(cmd.OutOrStdout(), "ok")
		return nil
	},
}

func init() {
	jetkvmVideoCmd.AddCommand(jetkvmVideoStatusCmd, jetkvmVideoQualityCmd, jetkvmVideoCodecCmd,
		jetkvmRead("codecs", "List supported video codecs", "getSupportedVideoCodecs"),
		jetkvmVideoPauseCmd, jetkvmVideoSleepCmd,
		jetkvmRead("log", "Show the video log status", "getVideoLogStatus"))
	jetkvmVideoPauseCmd.Flags().BoolVar(&jetkvmVideoResume, "off", false, "Resume video instead of pausing")

	jetkvmNetworkWiFiCmd.AddCommand(jetkvmNetworkWiFiScanCmd, jetkvmNetworkWiFiConnectCmd,
		jetkvmNetworkWiFiForgetCmd, jetkvmNetworkWiFiBandCmd)
	jetkvmNetworkWiFiConnectCmd.Flags().StringVar(&jetkvmWiFiPassword, "password", "", "Wi-Fi password (never echoed)")
	jetkvmNetworkCmd.AddCommand(jetkvmNetworkStatusCmd, jetkvmNetworkWiFiCmd, jetkvmNetworkHotspotCmd,
		jetkvmNetworkHostnamesCmd,
		jetkvmRead("settings", "Show persisted network settings", "getNetworkSettings"),
		jetkvmRead("public-ip", "Show the last observed public IP addresses", "getPublicIPAddresses"),
		&cobra.Command{
			Use:   "dhcp-renew",
			Short: "Renew the DHCP lease",
			Args:  cobra.NoArgs,
			RunE:  jetkvmRead("dhcp-renew", "Renew the DHCP lease", "renewDHCPLease").RunE,
		})

	jetkvmUSBCmd.AddCommand(jetkvmUSBStatusCmd, jetkvmUSBEmulationCmd, jetkvmUSBDeviceCmd,
		jetkvmUSBDebugCmd,
		jetkvmRead("devices", "List USB device functions", "getUsbDevices"),
		jetkvmRead("config", "Show the USB configuration", "getUsbConfig"))

	jetkvmDisplayCmd.AddCommand(jetkvmDisplayStatusCmd, jetkvmDisplayRotationCmd, jetkvmDisplayBacklightCmd,
		jetkvmRead("schedule", "Show the display schedule", "getDisplaySchedule"))

	vmRegisterConfirm(jetkvmStorageDeleteCmd, &jetkvmStorageDeleteYes, "Confirm deleting the file")
	MarkWrite(jetkvmStorageDeleteCmd)
	vmRegisterConfirm(jetkvmStorageFormatCmd, &jetkvmStorageFormatYes, "Confirm formatting the TF card")
	MarkWrite(jetkvmStorageFormatCmd)
	jetkvmStorageCmd.AddCommand(jetkvmStorageStatusCmd, jetkvmStorageListCmd, jetkvmStorageDownloadCmd,
		jetkvmStorageDeleteCmd, jetkvmStorageFormatCmd,
		&cobra.Command{
			Use:   "download-status",
			Short: "Show the running download",
			Args:  cobra.NoArgs,
			RunE:  jetkvmRead("download-status", "Show the running download", "getStorageDownloadState").RunE,
		},
		&cobra.Command{
			Use:   "download-cancel",
			Short: "Cancel the running download",
			Args:  cobra.NoArgs,
			RunE:  jetkvmRead("download-cancel", "Cancel the running download", "cancelStorageDownload").RunE,
		})

	jetkvmMediaMountCmd.Flags().StringVar(&jetkvmMediaMode, "mode", "cdrom", "Media mode: cdrom or disk")
	jetkvmMediaCmd.AddCommand(jetkvmMediaStatusCmd, jetkvmMediaCheckCmd, jetkvmMediaMountCmd,
		jetkvmMediaInstallerCmd, jetkvmMediaUnmountCmd)

	jetkvmPowerWOLSendCmd.Flags().StringVar(&jetkvmWOLBroadcast, "broadcast", "", "Broadcast address")
	jetkvmPowerWOLAddCmd.Flags().StringVar(&jetkvmWOLName, "name", "", "Device name")
	jetkvmPowerWOLAddCmd.Flags().StringVar(&jetkvmWOLBroadcast, "broadcast", "", "Broadcast address")
	jetkvmPowerCmd.AddCommand(jetkvmPowerWakeCmd, jetkvmPowerWOLListCmd, jetkvmPowerWOLSendCmd,
		jetkvmPowerWOLAddCmd, jetkvmPowerWOLRemoveCmd)

	jetkvmTailscaleLoginCmd.Flags().StringVar(&jetkvmTailscaleAuthKey, "auth-key", "", "Tailscale auth key")
	jetkvmTailscaleCmd.AddCommand(jetkvmTailscaleStatusCmd, jetkvmTailscaleEnableCmd,
		jetkvmTailscaleLoginCmd, jetkvmTailscaleLogoutCmd,
		jetkvmRead("url", "Show the Tailscale control server URL", "getTailscaleControlURL"),
		&cobra.Command{
			Use:   "only-access [on|off]",
			Short: "Get or set Tailscale-only access",
			Args:  cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				method := "getTailscaleOnlyAccess"
				var params any
				if len(args) == 1 {
					v, err := parseBoolArg(args[0])
					if err != nil {
						return output.NewCodedError("USAGE", err.Error())
					}
					method = "setTailscaleOnlyAccess"
					params = map[string]any{"enabled": v}
				}
				return jetkvmDo(cmd, jetkvm.SessionOptions{DisableVideo: true}, func(ctx context.Context, sess *jetkvm.Session) error {
					return renderJetKVM(sess.Call(ctx, method, params))
				})
			},
		})

	jetkvmMQTTCmd.AddCommand(jetkvmMQTTStatusCmd,
		&cobra.Command{
			Use:   "settings",
			Short: "Show the MQTT settings",
			Args:  cobra.NoArgs,
			RunE:  jetkvmRead("settings", "Show the MQTT settings", "getMqttSettings").RunE,
		},
		jetkvmMQTTSetCmd, jetkvmMQTTTestCmd)

	vmRegisterConfirm(jetkvmUpdateInstallCmd, &jetkvmUpdateInstallYes, "Confirm installing the update")
	MarkWrite(jetkvmUpdateInstallCmd)
	jetkvmUpdateCheckCmd.Flags().BoolVar(&jetkvmUpdatePre, "pre-release", false, "Include pre-release versions")
	jetkvmUpdateCmd.AddCommand(jetkvmUpdateStatusCmd, jetkvmUpdateCheckCmd, jetkvmUpdateAutoCmd,
		jetkvmUpdateChannelCmd, jetkvmUpdateInstallCmd, jetkvmUpdateURLCmd,
		jetkvmRead("pending", "Report whether an update is pending", "isUpdatePending"))

	vmRegisterConfirm(jetkvmCloudDeregisterCmd, &jetkvmCloudDeregisterYes, "Confirm deregistering from JetKVM Cloud")
	MarkWrite(jetkvmCloudDeregisterCmd)
	jetkvmCloudCmd.AddCommand(jetkvmCloudStatusCmd, jetkvmCloudDeregisterCmd)

	jetkvmMacrosCmd.AddCommand(jetkvmMacrosListCmd, jetkvmMacrosSetCmd, jetkvmMacrosRunCmd, jetkvmMacrosCancelCmd)

	jetkvmJigglerCmd.AddCommand(jetkvmJigglerStatusCmd, jetkvmJigglerSetCmd, jetkvmJigglerConfigCmd)

	jetkvmEDIDCmd.AddCommand(jetkvmEDIDGetCmd, jetkvmEDIDPresetsCmd, jetkvmEDIDSetCmd)

	jetkvmVideoSleepCmd.Flags().BoolVar(&jetkvmVideoSleepOff, "off", false, "Disable video sleep (duration -1)")
	jetkvmVideoSleepCmd.Flags().SetInterspersed(false)
	vmRegisterConfirm(jetkvmSystemRebootCmd, &jetkvmSystemRebootYes, "Confirm rebooting the device")
	MarkWrite(jetkvmSystemRebootCmd)
	vmRegisterConfirm(jetkvmSystemFactoryCmd, &jetkvmSystemFactoryYes, "Confirm the factory reset")
	MarkWrite(jetkvmSystemFactoryCmd)
	jetkvmSystemCmd.AddCommand(jetkvmSystemRebootCmd, jetkvmSystemFactoryCmd, jetkvmSystemTLSCmd,
		jetkvmSystemSessionCmd, jetkvmSystemAudioCmd, jetkvmSystemKeyboardLayoutCmd,
		jetkvmSystemTimezonesCmd, jetkvmSystemMACCmd)

	MarkWrite(jetkvmAuthLoginCmd)
	MarkWrite(jetkvmAuthLogoutCmd)
	jetkvmAuthCmd.AddCommand(jetkvmAuthLoginCmd, jetkvmAuthLogoutCmd, jetkvmAuthStatusCmd, jetkvmAuthCheckCmd)
}
