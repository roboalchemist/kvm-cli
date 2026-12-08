package jetkvm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/pion/webrtc/v4"
)

// HID RPC message types (firmware: components/control_protocol/include/
// jetkvm_control.h).
const (
	hidTypeHandshake               = 0x01
	hidTypeKeyboardReport          = 0x02
	hidTypeAbsMouseReport          = 0x03
	hidTypeWheelReport             = 0x04
	hidTypeKeypressReport          = 0x05
	hidTypeRelMouseReport          = 0x06
	hidTypeKeyboardMacroReport     = 0x07
	hidTypeCancelMacroReport       = 0x08
	hidTypeKeypressKeepAliveReport = 0x09
	hidTypeKeyboardLedState        = 0x32
	hidTypeKeysDownState           = 0x33
	hidTypeKeyboardMacroState      = 0x34
	// hidRPCVersion is the only HID RPC protocol version the firmware speaks.
	hidRPCVersion = 0x01
)

// HID button bits used by absMouseReport / relMouseReport.
const (
	MouseButtonLeft   byte = 0x01
	MouseButtonRight  byte = 0x02
	MouseButtonMiddle byte = 0x04
	MouseButtonBack   byte = 0x08
	MouseButtonFwd    byte = 0x10
)

// MaxAbsCoordinate is the absolute mouse logical maximum reported by the
// device's HID descriptor (0..32767 on both axes).
const MaxAbsCoordinate = 32767

// HIDState is the keyboard state the device pushes on the hidrpc channel.
type HIDState struct {
	// NumLock, CapsLock, ScrollLock, Compose, Kana and Shift mirror the LEDs.
	NumLock    bool
	CapsLock   bool
	ScrollLock bool
	Compose    bool
	Kana       bool
	Shift      bool
	// Modifier and Keys are the key-down state (USB HID usage IDs).
	Modifier byte
	Keys     [6]byte
	// MacroActive reports whether a keyboard macro is playing.
	MacroActive bool
	// MacroIsPaste reports whether the active macro is a paste.
	MacroIsPaste bool
	// Updated is when the state was last refreshed.
	Updated time.Time
}

// hidStateMu is intentionally unused after the state moved onto Session; it is
// kept out of the package surface.

// onHIDMessage handles messages arriving on the hidrpc channel: the handshake
// acknowledgement plus keyboard/macro state notifications.
func (s *Session) onHIDMessage(data []byte) {
	if len(data) == 0 {
		return
	}
	switch data[0] {
	case hidTypeHandshake:
		s.hidMu.Lock()
		if !s.hidHandshakeOK {
			s.hidHandshakeOK = true
			close(s.hidHandshakeCh)
		}
		s.hidMu.Unlock()
	case hidTypeKeyboardLedState:
		if len(data) < 2 {
			return
		}
		mask := data[1]
		s.updateHIDState(func(st *HIDState) {
			st.NumLock = mask&(1<<0) != 0
			st.CapsLock = mask&(1<<1) != 0
			st.ScrollLock = mask&(1<<2) != 0
			st.Compose = mask&(1<<3) != 0
			st.Kana = mask&(1<<4) != 0
			st.Shift = mask&(1<<6) != 0
		})
	case hidTypeKeysDownState:
		if len(data) < 2 {
			return
		}
		modifier := data[1]
		var keys [6]byte
		copy(keys[:], data[2:])
		s.updateHIDState(func(st *HIDState) {
			st.Modifier = modifier
			st.Keys = keys
		})
	case hidTypeKeyboardMacroState:
		if len(data) < 3 {
			return
		}
		s.updateHIDState(func(st *HIDState) {
			st.MacroActive = data[1] == 1
			st.MacroIsPaste = data[2] == 1
		})
	}
}

// updateHIDState mutates the cached HID state under the session lock.
func (s *Session) updateHIDState(fn func(*HIDState)) {
	s.hidMu.Lock()
	defer s.hidMu.Unlock()
	fn(&s.hidState)
	s.hidState.Updated = time.Now()
}

// HIDState returns the latest keyboard state received from the device.
func (s *Session) HIDState() HIDState {
	s.hidMu.Lock()
	defer s.hidMu.Unlock()
	return s.hidState
}

// hidHandshake performs the HID RPC handshake. The device ignores input until
// it has acknowledged protocol version 1.
func (s *Session) hidHandshake() {
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		s.hidMu.Lock()
		done := s.hidHandshakeOK
		s.hidMu.Unlock()
		if done {
			return
		}
		if s.hid != nil && s.hid.ReadyState() == webrtc.DataChannelStateOpen {
			if err := s.hid.Send([]byte{hidTypeHandshake, hidRPCVersion}); err != nil {
				s.debugf("jetkvm: hid handshake send: %v", err)
			}
		}
		select {
		case <-s.hidHandshakeCh:
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
	s.debugf("jetkvm: hid handshake not acknowledged")
}

// WaitHIDReady blocks until the HID handshake completed.
func (s *Session) WaitHIDReady(ctx context.Context) error {
	s.hidMu.Lock()
	done := s.hidHandshakeOK
	s.hidMu.Unlock()
	if done {
		return nil
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("jetkvm: waiting for HID handshake: %w", ctx.Err())
	case <-s.done:
		return fmt.Errorf("jetkvm: session closed while waiting for HID: %w", s.Err())
	case <-s.hidHandshakeCh:
		return nil
	}
}

// SendHID writes one raw HID RPC message to the hidrpc data channel.
func (s *Session) SendHID(payload []byte) error {
	if s.hid == nil {
		return errors.New("jetkvm: HID channel unavailable")
	}
	if s.hid.ReadyState() != webrtc.DataChannelStateOpen {
		return fmt.Errorf("jetkvm: HID channel is %s", s.hid.ReadyState())
	}
	if err := s.hid.Send(payload); err != nil {
		return fmt.Errorf("jetkvm: send HID report: %w", err)
	}
	return nil
}

// sendHIDChecked sends a HID report after ensuring the handshake completed.
func (s *Session) sendHIDChecked(ctx context.Context, payload []byte) error {
	if err := s.WaitHIDReady(ctx); err != nil {
		return err
	}
	return s.SendHID(payload)
}

// EncodeKeyboardReport builds a full 8-byte keyboard report: modifier bitmask
// plus up to six USB HID usage IDs. An all-zero report releases every key.
func EncodeKeyboardReport(modifier byte, keys [6]byte) []byte {
	return []byte{hidTypeKeyboardReport, modifier, keys[0], keys[1], keys[2], keys[3], keys[4], keys[5]}
}

// KeyboardReport sends a full keyboard report.
func (s *Session) KeyboardReport(ctx context.Context, modifier byte, keys [6]byte) error {
	return s.sendHIDChecked(ctx, EncodeKeyboardReport(modifier, keys))
}

// KeyPress presses (pressed=true) or releases (pressed=false) one key by USB
// HID usage ID. It is the "keypressReport" report, independent of the 6-key
// rollover report.
func (s *Session) KeyPress(ctx context.Context, usageID byte, pressed bool) error {
	return s.sendHIDChecked(ctx, EncodeKeyPress(usageID, pressed))
}

// EncodeKeyPress builds a keypressReport payload.
func EncodeKeyPress(usageID byte, pressed bool) []byte {
	press := byte(0)
	if pressed {
		press = 1
	}
	return []byte{hidTypeKeypressReport, usageID, press}
}

// KeypressKeepAlive re-arms the device's auto-release timer while a key is held.
func (s *Session) KeypressKeepAlive(ctx context.Context) error {
	return s.sendHIDChecked(ctx, []byte{hidTypeKeypressKeepAliveReport})
}

// AbsMouse reports an absolute pointer position in the device's 0..32767
// coordinate space (see MaxAbsCoordinate) and the pressed button bits.
func (s *Session) AbsMouse(ctx context.Context, x, y int32, buttons byte) error {
	return s.sendHIDChecked(ctx, EncodeAbsMouse(x, y, buttons))
}

// EncodeAbsMouse builds an absMouseReport payload with big-endian int32
// coordinates clamped to 0..MaxAbsCoordinate.
func EncodeAbsMouse(x, y int32, buttons byte) []byte {
	x = clampCoordinate(x)
	y = clampCoordinate(y)
	payload := make([]byte, 10)
	payload[0] = hidTypeAbsMouseReport
	binary.BigEndian.PutUint32(payload[1:5], uint32(x)) //nolint:gosec // clamped above
	binary.BigEndian.PutUint32(payload[5:9], uint32(y)) //nolint:gosec // clamped above
	payload[9] = buttons & 0x1f
	return payload
}

// clampCoordinate bounds an absolute coordinate to the HID descriptor range.
func clampCoordinate(v int32) int32 {
	if v < 0 {
		return 0
	}
	if v > MaxAbsCoordinate {
		return MaxAbsCoordinate
	}
	return v
}

// RelMouse reports a relative pointer movement and the pressed button bits.
func (s *Session) RelMouse(ctx context.Context, dx, dy int8, buttons byte) error {
	return s.sendHIDChecked(ctx, EncodeRelMouse(dx, dy, buttons))
}

// EncodeRelMouse builds a relMouseReport payload.
func EncodeRelMouse(dx, dy int8, buttons byte) []byte {
	return []byte{hidTypeRelMouseReport, byte(dx), byte(dy), buttons & 0x1f}
}

// Wheel reports a mouse wheel movement (positive y scrolls down).
func (s *Session) Wheel(ctx context.Context, dx, dy int8) error {
	return s.sendHIDChecked(ctx, EncodeWheel(dx, dy))
}

// EncodeWheel builds a wheelReport payload (wheel_y then wheel_x).
func EncodeWheel(dx, dy int8) []byte {
	return []byte{hidTypeWheelReport, byte(dy), byte(dx)}
}

// CancelKeyboardMacro stops a playing keyboard macro.
func (s *Session) CancelKeyboardMacro(ctx context.Context) error {
	return s.sendHIDChecked(ctx, []byte{hidTypeCancelMacroReport})
}
