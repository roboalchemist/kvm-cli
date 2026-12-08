package jetkvm

import (
	"bytes"
	"testing"
)

func TestEncodeKeyPress(t *testing.T) {
	if got, want := EncodeKeyPress(0x2c, true), []byte{0x05, 0x2c, 0x01}; !bytes.Equal(got, want) {
		t.Fatalf("EncodeKeyPress down = % x, want % x", got, want)
	}
	if got, want := EncodeKeyPress(0x2c, false), []byte{0x05, 0x2c, 0x00}; !bytes.Equal(got, want) {
		t.Fatalf("EncodeKeyPress up = % x, want % x", got, want)
	}
}

func TestEncodeKeyboardReport(t *testing.T) {
	got := EncodeKeyboardReport(0x02, [6]byte{0x04, 0, 0, 0, 0, 0})
	want := []byte{0x02, 0x02, 0x04, 0, 0, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeKeyboardReport = % x, want % x", got, want)
	}
}

func TestEncodeAbsMouse(t *testing.T) {
	got := EncodeAbsMouse(300, 700, 0x01)
	want := []byte{0x03, 0x00, 0x00, 0x01, 0x2c, 0x00, 0x00, 0x02, 0xbc, 0x01}
	if !bytes.Equal(got, want) {
		t.Fatalf("EncodeAbsMouse = % x, want % x", got, want)
	}
	// Coordinates are clamped and buttons masked.
	got = EncodeAbsMouse(-5, MaxAbsCoordinate+100, 0xff)
	if got[1] != 0 || got[2] != 0 || got[3] != 0 || got[4] != 0 {
		t.Fatalf("negative x was not clamped: % x", got)
	}
	if got[5] != 0x00 || got[6] != 0x00 || got[7] != 0x7f || got[8] != 0xff {
		t.Fatalf("large y was not clamped: % x", got)
	}
	if got[9] != 0x1f {
		t.Fatalf("buttons = %#x, want 0x1f", got[9])
	}
}

func TestEncodeRelMouseAndWheel(t *testing.T) {
	if got, want := EncodeRelMouse(-1, 5, 0x02), []byte{0x06, 0xff, 0x05, 0x02}; !bytes.Equal(got, want) {
		t.Fatalf("EncodeRelMouse = % x, want % x", got, want)
	}
	if got, want := EncodeWheel(0, -3), []byte{0x04, 0xfd, 0x00}; !bytes.Equal(got, want) {
		t.Fatalf("EncodeWheel = % x, want % x", got, want)
	}
}

func TestKeyUsageTable(t *testing.T) {
	cases := map[string]byte{
		"KeyA":        0x04,
		"Enter":       0x28,
		"Escape":      0x29,
		"ArrowUp":     0x52,
		"ControlLeft": 0xe0,
		"ShiftLeft":   0xe1,
		"F12":         0x45,
		"Space":       0x2c,
		"Digit1":      0x1e,
	}
	for code, want := range cases {
		got, ok := KeyUsage(code)
		if !ok || got != want {
			t.Errorf("KeyUsage(%q) = %#x, %v; want %#x", code, got, ok, want)
		}
	}
	if _, ok := KeyUsage("NotAKey"); ok {
		t.Error("KeyUsage accepted an unknown key")
	}
}

func TestModifierBits(t *testing.T) {
	cases := map[string]byte{
		"ControlLeft":  0x01,
		"ShiftLeft":    0x02,
		"AltLeft":      0x04,
		"MetaLeft":     0x08,
		"ControlRight": 0x10,
		"ShiftRight":   0x20,
		"AltRight":     0x40,
		"MetaRight":    0x80,
	}
	for code, want := range cases {
		got, ok := ModifierBit(code)
		if !ok || got != want {
			t.Errorf("ModifierBit(%q) = %#x, %v; want %#x", code, got, ok, want)
		}
	}
}

func TestResolveKeyCode(t *testing.T) {
	cases := map[string]string{
		"a":           "KeyA",
		"A":           "KeyA",
		"KeyA":        "KeyA",
		"enter":       "Enter",
		"Return":      "Enter",
		"ctrl":        "ControlLeft",
		"del":         "Delete",
		"f5":          "F5",
		"F5":          "F5",
		"arrowup":     "ArrowUp",
		"space":       "Space",
		"caps":        "CapsLock",
		"1":           "Digit1",
		"numpadenter": "NumpadEnter",
	}
	for in, want := range cases {
		got, err := ResolveKeyCode(in)
		if err != nil {
			t.Errorf("ResolveKeyCode(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ResolveKeyCode(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := ResolveKeyCode("nonsense"); err == nil {
		t.Error("ResolveKeyCode accepted an unknown key")
	}
}

func TestCharToKey(t *testing.T) {
	cases := []struct {
		in    rune
		code  string
		shift bool
	}{
		{'a', "KeyA", false},
		{'A', "KeyA", true},
		{'1', "Digit1", false},
		{'!', "Digit1", true},
		{' ', "Space", false},
		{'\n', "Enter", false},
		{'-', "Minus", false},
		{'_', "Minus", true},
		{'\'', "Quote", false},
		{'"', "Quote", true},
		{'\\', "Backslash", false},
	}
	for _, c := range cases {
		got, err := charToKey(c.in)
		if err != nil {
			t.Errorf("charToKey(%q): %v", c.in, err)
			continue
		}
		if got.code != c.code || got.shift != c.shift {
			t.Errorf("charToKey(%q) = %+v, want {%s %v}", c.in, got, c.code, c.shift)
		}
	}
	if _, err := charToKey('é'); err == nil {
		t.Error("charToKey accepted a character outside the US layout")
	}
}
