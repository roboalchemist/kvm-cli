package jetkvm

import (
	"context"
	"fmt"
	"time"
)

// charKey is the keyboard mapping for one printable character on a US layout.
type charKey struct {
	code  string
	shift bool
}

// usLayout maps printable ASCII to DOM key codes plus the shift requirement.
// The JetKVM Mini receives USB HID usage IDs, so the DOM code table above is
// the single source of truth for the actual byte values.
var usLayout = map[rune]charKey{
	'`': {"Backquote", false}, '~': {"Backquote", true},
	'-': {"Minus", false}, '_': {"Minus", true},
	'=': {"Equal", false}, '+': {"Equal", true},
	'[': {"BracketLeft", false}, '{': {"BracketLeft", true},
	']': {"BracketRight", false}, '}': {"BracketRight", true},
	'\\': {"Backslash", false}, '|': {"Backslash", true},
	';': {"Semicolon", false}, ':': {"Semicolon", true},
	'\'': {"Quote", false}, '"': {"Quote", true},
	',': {"Comma", false}, '<': {"Comma", true},
	'.': {"Period", false}, '>': {"Period", true},
	'/': {"Slash", false}, '?': {"Slash", true},
	' ':  {"Space", false},
	'\n': {"Enter", false},
	'\r': {"Enter", false},
	'\t': {"Tab", false},
	'!':  {"Digit1", true}, '@': {"Digit2", true}, '#': {"Digit3", true},
	'$': {"Digit4", true}, '%': {"Digit5", true}, '^': {"Digit6", true},
	'&': {"Digit7", true}, '*': {"Digit8", true}, '(': {"Digit9", true},
	')': {"Digit0", true},
}

// charToKey resolves one rune to its key code and shift state.
func charToKey(r rune) (charKey, error) {
	switch {
	case r >= 'a' && r <= 'z':
		return charKey{code: "Key" + string(r-'a'+'A')}, nil
	case r >= 'A' && r <= 'Z':
		return charKey{code: "Key" + string(r), shift: true}, nil
	case r >= '0' && r <= '9':
		return charKey{code: "Digit" + string(r)}, nil
	}
	if key, ok := usLayout[r]; ok {
		return key, nil
	}
	return charKey{}, fmt.Errorf("character %q has no US-layout HID mapping", r)
}

// TypeText types text on the target one character at a time. It returns an
// error on the first character that cannot be mapped, after typing the prefix.
func (s *Session) TypeText(ctx context.Context, text string, delay time.Duration) error {
	shiftUsage, _ := KeyUsage("ShiftLeft")
	for _, r := range text {
		key, err := charToKey(r)
		if err != nil {
			return err
		}
		usage, ok := KeyUsage(key.code)
		if !ok {
			return fmt.Errorf("key %q is not in the device key table", key.code)
		}
		if key.shift {
			if err := s.KeyPress(ctx, shiftUsage, true); err != nil {
				return err
			}
		}
		if err := s.KeyPress(ctx, usage, true); err != nil {
			return err
		}
		if delay > 0 {
			time.Sleep(delay)
		}
		if err := s.KeyPress(ctx, usage, false); err != nil {
			return err
		}
		if key.shift {
			if err := s.KeyPress(ctx, shiftUsage, false); err != nil {
				return err
			}
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return nil
}

// TapKey presses and releases one key by DOM code.
func (s *Session) TapKey(ctx context.Context, code string) error {
	usage, ok := KeyUsage(code)
	if !ok {
		return fmt.Errorf("unknown key code %q", code)
	}
	if err := s.KeyPress(ctx, usage, true); err != nil {
		return err
	}
	time.Sleep(20 * time.Millisecond)
	return s.KeyPress(ctx, usage, false)
}

// HoldKey presses a key and leaves it down.
func (s *Session) HoldKey(ctx context.Context, code string) error {
	usage, ok := KeyUsage(code)
	if !ok {
		return fmt.Errorf("unknown key code %q", code)
	}
	return s.KeyPress(ctx, usage, true)
}

// ReleaseKey releases a key.
func (s *Session) ReleaseKey(ctx context.Context, code string) error {
	usage, ok := KeyUsage(code)
	if !ok {
		return fmt.Errorf("unknown key code %q", code)
	}
	return s.KeyPress(ctx, usage, false)
}

// Combo presses the keys in order, then releases them in reverse order.
func (s *Session) Combo(ctx context.Context, codes []string) error {
	pressed := make([]string, 0, len(codes))
	for _, code := range codes {
		if err := s.HoldKey(ctx, code); err != nil {
			for i := len(pressed) - 1; i >= 0; i-- {
				_ = s.ReleaseKey(ctx, pressed[i])
			}
			return err
		}
		pressed = append(pressed, code)
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	for i := len(pressed) - 1; i >= 0; i-- {
		if err := s.ReleaseKey(ctx, pressed[i]); err != nil {
			return err
		}
	}
	return nil
}
