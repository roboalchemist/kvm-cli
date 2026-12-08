package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
	"github.com/roboalchemist/kvm-cli/pkg/output"
	"github.com/spf13/cobra"
)

// ---- flags -----------------------------------------------------------------

var (
	jetkvmKeyDown  bool
	jetkvmKeyUp    bool
	jetkvmTypeFile string
	jetkvmTypeEnt  bool
	jetkvmTypeWait time.Duration

	jetkvmMousePct        bool
	jetkvmMouseRelative   bool
	jetkvmMouseAt         string
	jetkvmMouseAtPctValue string
)

// ---- helpers ---------------------------------------------------------------

// jetkvmFrameSize returns the current video resolution. A fresh session
// briefly reports ready=false while the video pipeline re-syncs, so poll for a
// moment before failing.
func jetkvmFrameSize(ctx context.Context, sess *jetkvm.Session) (int, int, error) {
	deadline := time.Now().Add(3 * time.Second)
	var last *jetkvm.VideoState
	for {
		st, err := sess.VideoState(ctx)
		if err != nil {
			return 0, 0, err
		}
		last = st
		if st.Width > 0 && st.Height > 0 {
			return st.Width, st.Height, nil
		}
		if time.Now().After(deadline) {
			return 0, 0, fmt.Errorf("device reports no video mode (ready=%v streaming=%d)", last.Ready, last.Streaming)
		}
		select {
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// jetkvmScaleCoord converts a pixel coordinate to the device's 0..32767 space.
func jetkvmScaleCoord(v, size int) int32 {
	if size <= 1 {
		return int32(v)
	}
	if v < 0 {
		v = 0
	}
	if v > size-1 {
		v = size - 1
	}
	// Round to nearest so the centre of a pixel maps to the centre of its
	// device coordinate.
	return int32((int64(v)*jetkvm.MaxAbsCoordinate + int64(size-1)/2) / int64(size-1))
}

// jetkvmButton maps a button name to the HID button bit.
func jetkvmButton(name string) (byte, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "left", "l", "1":
		return jetkvm.MouseButtonLeft, nil
	case "right", "r", "2":
		return jetkvm.MouseButtonRight, nil
	case "middle", "m", "3":
		return jetkvm.MouseButtonMiddle, nil
	case "back", "4":
		return jetkvm.MouseButtonBack, nil
	case "forward", "fwd", "5":
		return jetkvm.MouseButtonFwd, nil
	}
	return 0, output.NewCodedError("USAGE", fmt.Sprintf("unknown mouse button %q (left|middle|right|back|forward)", name))
}

// jetkvmArgCount validates positional arguments after splitting trailing flags,
// so 'hid key Enter --down' and 'video sleep -1' both work.
func jetkvmArgCount(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		pos, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		if len(pos) != n {
			return output.NewCodedError("USAGE", fmt.Sprintf("accepts %d arg(s), received %d", n, len(pos)))
		}
		return nil
	}
}

// jetkvmArgRange validates between min and max positional arguments after
// splitting trailing flags.
func jetkvmArgRange(min, max int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		pos, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		if len(pos) < min || len(pos) > max {
			return output.NewCodedError("USAGE", fmt.Sprintf("accepts between %d and %d arg(s), received %d", min, max, len(pos)))
		}
		return nil
	}
}

// ---- hid group -------------------------------------------------------------

var jetkvmHIDCmd = &cobra.Command{
	Use:   "hid",
	Short: "Inject keyboard and mouse input",
	Long: `Inject keyboard and mouse input over the HID data channel ("hidrpc").

The device speaks HID RPC v1: a handshake is performed automatically before the
first report. Key names are DOM KeyboardEvent.code values mapped to USB HID
usage IDs by the Mini's own frontend; run 'kvm-cli jetkvm keys' for the list.`,
	Example: `  kvm-cli jetkvm hid status
  kvm-cli jetkvm hid key Enter
  kvm-cli jetkvm hid combo ctrl+alt+del
  kvm-cli jetkvm hid type "hello world" --enter
  kvm-cli jetkvm hid mouse move 960 540
  kvm-cli jetkvm hid mouse click left --at 400,300`,
}

var jetkvmHIDStatusCmd = &cobra.Command{
	Use:     "status",
	Short:   "Show keyboard LEDs, key-down state and USB state",
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm hid status\n  kvm-cli jetkvm hid status --json",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			if err := sess.WaitHIDReady(ctx); err != nil {
				return err
			}
			state := sess.HIDState()
			usb, _ := sess.USBStateValue(ctx)
			ledsRaw, ledsErr := sess.Call(ctx, "getKeyboardLedState", nil)
			keysRaw, keysErr := sess.Call(ctx, "getKeyDownState", nil)

			// A fresh session may not have received a state notification yet;
			// prefer the authoritative RPC snapshots for the table.
			leds := struct {
				NumLock    bool `json:"num_lock"`
				CapsLock   bool `json:"caps_lock"`
				ScrollLock bool `json:"scroll_lock"`
				Compose    bool `json:"compose"`
				Kana       bool `json:"kana"`
				Shift      bool `json:"shift"`
			}{}
			if ledsErr == nil {
				_ = json.Unmarshal(ledsRaw, &leds)
				state.NumLock, state.CapsLock, state.ScrollLock = leds.NumLock, leds.CapsLock, leds.ScrollLock
				state.Compose, state.Kana, state.Shift = leds.Compose, leds.Kana, leds.Shift
			}
			keysDown := struct {
				Modifier byte   `json:"modifier"`
				Keys     []byte `json:"keys"`
			}{}
			if keysErr == nil {
				_ = json.Unmarshal(keysRaw, &keysDown)
				state.Modifier = keysDown.Modifier
				if len(keysDown.Keys) >= 6 {
					copy(state.Keys[:], keysDown.Keys)
				}
			}
			if ledsErr == nil || keysErr == nil {
				state.Updated = time.Now()
			}
			data := map[string]any{
				"hid":      state,
				"usb":      usb,
				"leds":     rawJSON(ledsRaw, ledsErr),
				"keysDown": rawJSON(keysRaw, keysErr),
			}
			rows := [][]string{
				{"caps lock", strconv.FormatBool(state.CapsLock)},
				{"num lock", strconv.FormatBool(state.NumLock)},
				{"scroll lock", strconv.FormatBool(state.ScrollLock)},
				{"shift", strconv.FormatBool(state.Shift)},
				{"modifier", fmt.Sprintf("0x%02x", state.Modifier)},
				{"keys down", fmt.Sprintf("%v", state.Keys)},
				{"macro active", strconv.FormatBool(state.MacroActive)},
			}
			if usb != nil {
				rows = append(rows, []string{"usb state", usb.State})
			}
			return output.Render(output.TableData{Headers: []string{"FIELD", "VALUE"}, Rows: rows}, data, GetOutputOptions())
		})
	},
}

var jetkvmHIDKeysCmd = &cobra.Command{
	Use:     "keys",
	Short:   "List every key code the device accepts",
	Args:    cobra.NoArgs,
	Example: "  kvm-cli jetkvm hid keys",
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmKeysCmd.RunE(cmd, args)
	},
}

var jetkvmHIDKeyCmd = &cobra.Command{
	Use:   "key NAME",
	Short: "Press and release one key (or hold/release with --down/--up)",
	Long: `Inject a single keyboard event by DOM KeyboardEvent.code (KeyA, Enter, ArrowUp,
ControlLeft, F5, ...). Friendly aliases such as 'ctrl', 'enter', 'del' and 'caps'
are accepted.`,
	Args:    jetkvmArgCount(1),
	Example: "  kvm-cli jetkvm hid key Enter\n  kvm-cli jetkvm hid key CapsLock\n  kvm-cli jetkvm hid key KeyA --down\n  kvm-cli jetkvm hid key KeyA --up",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		if jetkvmKeyDown && jetkvmKeyUp {
			return output.NewCodedError("USAGE", "--down and --up are mutually exclusive")
		}
		code, err := jetkvm.ResolveKeyCode(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", err.Error())
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			switch {
			case jetkvmKeyDown:
				return sess.HoldKey(ctx, code)
			case jetkvmKeyUp:
				return sess.ReleaseKey(ctx, code)
			default:
				return sess.TapKey(ctx, code)
			}
		})
	},
}

var jetkvmHIDComboCmd = &cobra.Command{
	Use:   "combo KEY1+KEY2+...",
	Short: "Send a key combination (e.g. ctrl+alt+del)",
	Long: `Press the keys in the order given, then release them in reverse order. There is
no atomic combo event on the device.`,
	Args:    jetkvmArgCount(1),
	Example: "  kvm-cli jetkvm hid combo ctrl+alt+del\n  kvm-cli jetkvm hid combo alt+F4",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		parts := strings.Split(args[0], "+")
		codes := make([]string, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			code, err := jetkvm.ResolveKeyCode(part)
			if err != nil {
				return output.NewCodedError("USAGE", err.Error())
			}
			codes = append(codes, code)
		}
		if len(codes) == 0 {
			return output.NewCodedError("USAGE", "empty key combination")
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			return sess.Combo(ctx, codes)
		})
	},
}

var jetkvmHIDTypeCmd = &cobra.Command{
	Use:   "type [TEXT]",
	Short: "Type text on the target",
	Long: `Type a string one key at a time using a US layout. Use --file to read the text
from a file, --enter to append Enter, and --delay to pace the keystrokes.`,
	Args:    jetkvmArgRange(0, 1),
	Example: "  kvm-cli jetkvm hid type \"hello world\"\n  kvm-cli jetkvm hid type \"hunter2\" --enter\n  kvm-cli jetkvm hid type --file ./message.txt",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		var text string
		switch {
		case jetkvmTypeFile != "":
			if len(args) > 0 {
				return output.NewCodedError("USAGE", "cannot combine --file with inline text")
			}
			data, err := os.ReadFile(jetkvmTypeFile)
			if err != nil {
				return fmt.Errorf("read %s: %w", jetkvmTypeFile, err)
			}
			text = string(data)
		case len(args) == 1:
			text = args[0]
		default:
			return output.NewCodedError("USAGE", "provide text to type or use --file")
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			if err := sess.TypeText(ctx, text, jetkvmTypeWait); err != nil {
				return err
			}
			if jetkvmTypeEnt {
				return sess.TapKey(ctx, "Enter")
			}
			return nil
		})
	},
}

var jetkvmHIDMouseCmd = &cobra.Command{
	Use:     "mouse",
	Short:   "Control the remote mouse",
	Long:    "Move, click and scroll the remote mouse over the HID data channel.",
	Example: "  kvm-cli jetkvm hid mouse move 960 540\n  kvm-cli jetkvm hid mouse click left\n  kvm-cli jetkvm hid mouse wheel -3",
}

var jetkvmHIDMouseMoveCmd = &cobra.Command{
	Use:   "move X Y",
	Short: "Move the mouse to a pixel position, percentage, or relative delta",
	Long: `Move the mouse. By default X and Y are absolute pixels in the streamed frame
(the device's 0..32767 absolute space is derived from the current video
resolution). Use --pct for percentages (0..100) or --relative for deltas.`,
	Args:    jetkvmArgCount(2),
	Example: "  kvm-cli jetkvm hid mouse move 960 540\n  kvm-cli jetkvm hid mouse move --pct 50 50\n  kvm-cli jetkvm hid mouse move --relative 10 -5",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		x, err := strconv.Atoi(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", fmt.Sprintf("invalid x %q", args[0]))
		}
		y, err := strconv.Atoi(args[1])
		if err != nil {
			return output.NewCodedError("USAGE", fmt.Sprintf("invalid y %q", args[1]))
		}
		if jetkvmMousePct && jetkvmMouseRelative {
			return output.NewCodedError("USAGE", "--pct and --relative are mutually exclusive")
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			switch {
			case jetkvmMouseRelative:
				return sess.RelMouse(ctx, int8(clampInt(x, -128, 127)), int8(clampInt(y, -128, 127)), 0)
			case jetkvmMousePct:
				if x < 0 || x > 100 || y < 0 || y > 100 {
					return output.NewCodedError("USAGE", "percentage coordinates must be between 0 and 100")
				}
				px, py := int32(x*jetkvm.MaxAbsCoordinate/100), int32(y*jetkvm.MaxAbsCoordinate/100)
				if err := sess.AbsMouse(ctx, px, py, 0); err != nil {
					return err
				}
				saveJetKVMPointer(jetkvmPointerBase(sess.Client()), px, py)
				return nil
			default:
				w, h, err := jetkvmFrameSize(ctx, sess)
				if err != nil {
					return err
				}
				px, py := jetkvmScaleCoord(x, w), jetkvmScaleCoord(y, h)
				if err := sess.AbsMouse(ctx, px, py, 0); err != nil {
					return err
				}
				saveJetKVMPointer(jetkvmPointerBase(sess.Client()), px, py)
				return nil
			}
		})
	},
}

var jetkvmHIDMouseClickCmd = &cobra.Command{
	Use:   "click BUTTON",
	Short: "Click a mouse button (optionally moving first)",
	Long: `Click left, middle, right, back or forward. With --at X,Y the pointer is moved to
that pixel position first; --at-pct X,Y uses percentages.`,
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm hid mouse click left\n  kvm-cli jetkvm hid mouse click right --at 400,300\n  kvm-cli jetkvm hid mouse click left --at-pct 50,50",
	RunE: func(cmd *cobra.Command, args []string) error {
		button, err := jetkvmButton(args[0])
		if err != nil {
			return err
		}
		if jetkvmMouseAt != "" && jetkvmMouseAtPctValue != "" {
			return output.NewCodedError("USAGE", "--at and --at-pct are mutually exclusive")
		}
		var atX, atY int
		haveAt := false
		raw := jetkvmMouseAt
		percent := false
		if raw == "" {
			raw = jetkvmMouseAtPctValue
			percent = true
		}
		if raw != "" {
			parts := strings.Split(raw, ",")
			if len(parts) != 2 {
				return output.NewCodedError("USAGE", "--at must be X,Y")
			}
			atX, err = strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid x %q", parts[0]))
			}
			atY, err = strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil {
				return output.NewCodedError("USAGE", fmt.Sprintf("invalid y %q", parts[1]))
			}
			haveAt = true
		}

		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			// The device has no "click at current pointer" report, so replay the
			// last known position recorded by 'hid mouse move'. Without one (or
			// with --at) fall back to the centre/requested point.
			px, py := int32(jetkvm.MaxAbsCoordinate/2), int32(jetkvm.MaxAbsCoordinate/2)
			if lastX, lastY, ok := loadJetKVMPointer(jetkvmPointerBase(sess.Client())); ok {
				px, py = lastX, lastY
			}
			if haveAt {
				if percent {
					if atX < 0 || atX > 100 || atY < 0 || atY > 100 {
						return output.NewCodedError("USAGE", "percentage coordinates must be between 0 and 100")
					}
					px, py = int32(atX*jetkvm.MaxAbsCoordinate/100), int32(atY*jetkvm.MaxAbsCoordinate/100)
				} else {
					w, h, err := jetkvmFrameSize(ctx, sess)
					if err != nil {
						return err
					}
					px, py = jetkvmScaleCoord(atX, w), jetkvmScaleCoord(atY, h)
				}
			}
			if err := sess.AbsMouse(ctx, px, py, button); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
			if err := sess.AbsMouse(ctx, px, py, 0); err != nil {
				return err
			}
			saveJetKVMPointer(jetkvmPointerBase(sess.Client()), px, py)
			return nil
		})
	},
}

var jetkvmHIDMouseWheelCmd = &cobra.Command{
	Use:     "wheel DX DY",
	Short:   "Scroll the mouse wheel (positive DY scrolls up)",
	Args:    jetkvmArgCount(2),
	Example: "  kvm-cli jetkvm hid mouse wheel 0 -3\n  kvm-cli jetkvm hid mouse wheel 1 0",
	RunE: func(cmd *cobra.Command, args []string) error {
		args, err := trailingFlagArgs(cmd, args)
		if err != nil {
			return err
		}
		dx, err := strconv.Atoi(args[0])
		if err != nil {
			return output.NewCodedError("USAGE", fmt.Sprintf("invalid dx %q", args[0]))
		}
		dy, err := strconv.Atoi(args[1])
		if err != nil {
			return output.NewCodedError("USAGE", fmt.Sprintf("invalid dy %q", args[1]))
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			return sess.Wheel(ctx, int8(clampInt(dx, -128, 127)), int8(clampInt(dy, -128, 127)))
		})
	},
}

var jetkvmHIDMouseDownCmd = &cobra.Command{
	Use:     "down BUTTON",
	Short:   "Press and hold a mouse button",
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm hid mouse down left",
	RunE: func(cmd *cobra.Command, args []string) error {
		button, err := jetkvmButton(args[0])
		if err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			px, py := jetkvmCurrentPointer(sess)
			if err := sess.AbsMouse(ctx, px, py, button); err != nil {
				return err
			}
			saveJetKVMPointer(jetkvmPointerBase(sess.Client()), px, py)
			return nil
		})
	},
}

var jetkvmHIDMouseUpCmd = &cobra.Command{
	Use:     "up BUTTON",
	Short:   "Release a mouse button",
	Args:    cobra.ExactArgs(1),
	Example: "  kvm-cli jetkvm hid mouse up left",
	RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := jetkvmButton(args[0]); err != nil {
			return err
		}
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			px, py := jetkvmCurrentPointer(sess)
			return sess.AbsMouse(ctx, px, py, 0)
		})
	},
}

var jetkvmHIDMacroCancelCmd = &cobra.Command{
	Use:   "macro-cancel",
	Short: "Stop a playing keyboard macro",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return jetkvmDo(cmd, jetkvm.SessionOptions{}, func(ctx context.Context, sess *jetkvm.Session) error {
			return sess.CancelKeyboardMacro(ctx)
		})
	},
}

// jetkvmCurrentPointer returns the remembered pointer position, or the centre.
func jetkvmCurrentPointer(sess *jetkvm.Session) (int32, int32) {
	if x, y, ok := loadJetKVMPointer(jetkvmPointerBase(sess.Client())); ok {
		return x, y
	}
	return jetkvm.MaxAbsCoordinate / 2, jetkvm.MaxAbsCoordinate / 2
}

// clampInt bounds v to [lo, hi].
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// rawJSON returns decoded JSON or an error string for table rendering.
func rawJSON(raw []byte, err error) any {
	if err != nil || raw == nil {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	return v
}

func init() {
	jetkvmHIDKeyCmd.Flags().BoolVar(&jetkvmKeyDown, "down", false, "Hold the key down")
	jetkvmHIDKeyCmd.Flags().BoolVar(&jetkvmKeyUp, "up", false, "Release the key")
	jetkvmHIDTypeCmd.Flags().StringVar(&jetkvmTypeFile, "file", "", "Read the text from a file")
	jetkvmHIDTypeCmd.Flags().BoolVar(&jetkvmTypeEnt, "enter", false, "Append an Enter key")
	jetkvmHIDTypeCmd.Flags().DurationVar(&jetkvmTypeWait, "delay", 20*time.Millisecond, "Delay between keystrokes")
	jetkvmHIDMouseMoveCmd.Flags().BoolVar(&jetkvmMousePct, "pct", false, "X/Y are percentages (0..100)")
	jetkvmHIDMouseMoveCmd.Flags().BoolVar(&jetkvmMouseRelative, "relative", false, "X/Y are relative deltas")
	jetkvmHIDMouseClickCmd.Flags().StringVar(&jetkvmMouseAt, "at", "", "Move to X,Y pixels first")
	jetkvmHIDMouseClickCmd.Flags().StringVar(&jetkvmMouseAtPctValue, "at-pct", "", "Move to X,Y percent first")

	for _, c := range []*cobra.Command{jetkvmHIDMouseMoveCmd, jetkvmHIDMouseWheelCmd, jetkvmHIDTypeCmd, jetkvmHIDKeyCmd, jetkvmHIDComboCmd} {
		c.Flags().SetInterspersed(false)
	}
	jetkvmHIDMouseCmd.AddCommand(jetkvmHIDMouseMoveCmd, jetkvmHIDMouseClickCmd, jetkvmHIDMouseWheelCmd, jetkvmHIDMouseDownCmd, jetkvmHIDMouseUpCmd)
	jetkvmHIDCmd.AddCommand(jetkvmHIDStatusCmd, jetkvmHIDKeysCmd, jetkvmHIDKeyCmd, jetkvmHIDComboCmd, jetkvmHIDTypeCmd, jetkvmHIDMouseCmd, jetkvmHIDMacroCancelCmd)
}
