package jetkvm

import (
	"fmt"
	"sort"
	"strings"
)

// KeyUsage returns the USB HID usage ID for a DOM KeyboardEvent.code (for
// example "KeyA", "Enter", "ArrowUp"). The table is generated from the Mini's
// own frontend mapping, so the accepted names match the device's firmware.
func KeyUsage(code string) (byte, bool) {
	usage, ok := keyUsage[code]
	return usage, ok
}

// ModifierBit returns the HID modifier bit for a modifier key code.
func ModifierBit(code string) (byte, bool) {
	bit, ok := modifierBits[code]
	return bit, ok
}

// IsModifier reports whether code is a modifier key.
func IsModifier(code string) bool {
	_, ok := modifierBits[code]
	return ok
}

// ValidKeyCodes returns every DOM KeyboardEvent.code the Mini accepts, sorted.
func ValidKeyCodes() []string {
	out := make([]string, 0, len(keyUsage))
	for code := range keyUsage {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// ResolveKeyCode maps a user-supplied key name to a DOM KeyboardEvent.code
// accepted by the Mini. It accepts exact codes ("KeyA"), common aliases
// ("ctrl", "enter", "del"), bare letters ("a") and function keys ("f5").
func ResolveKeyCode(name string) (string, error) {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return "", fmt.Errorf("empty key name")
	}
	// Aliases win over exact matches: the firmware table contains a legacy
	// "Return" (0x9e) that users mean as Enter.
	lower := strings.ToLower(raw)
	if alias, ok := keyAliases[lower]; ok {
		if _, ok := KeyUsage(alias); ok {
			return alias, nil
		}
	}
	if _, ok := KeyUsage(raw); ok {
		return raw, nil
	}
	// Everything else in the DOM name space is CamelCase; try a direct match on
	// the case-folded map.
	for code := range keyUsage {
		if strings.EqualFold(code, raw) {
			return code, nil
		}
	}
	if len(raw) == 1 {
		switch {
		case raw[0] >= 'a' && raw[0] <= 'z':
			code := "Key" + strings.ToUpper(raw)
			if _, ok := KeyUsage(code); ok {
				return code, nil
			}
		case raw[0] >= 'A' && raw[0] <= 'Z':
			code := "Key" + raw
			if _, ok := KeyUsage(code); ok {
				return code, nil
			}
		case raw[0] >= '0' && raw[0] <= '9':
			code := "Digit" + raw
			if _, ok := KeyUsage(code); ok {
				return code, nil
			}
		}
	}
	if strings.HasPrefix(lower, "f") {
		var n int
		if _, err := fmt.Sscanf(lower[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
			code := fmt.Sprintf("F%d", n)
			if _, ok := KeyUsage(code); ok {
				return code, nil
			}
		}
	}
	return "", fmt.Errorf("unknown key %q (use a DOM KeyboardEvent.code such as KeyA, Enter, ArrowUp, ControlLeft; run 'kvm-cli jetkvm keys' for the full list)", name)
}

// keyAliases maps human-friendly names to DOM KeyboardEvent.code values.
var keyAliases = map[string]string{
	"ctrl": "ControlLeft", "control": "ControlLeft",
	"lctrl": "ControlLeft", "rctrl": "ControlRight",
	"shift": "ShiftLeft", "lshift": "ShiftLeft", "rshift": "ShiftRight",
	"alt": "AltLeft", "lalt": "AltLeft", "ralt": "AltRight", "opt": "AltLeft", "option": "AltLeft",
	"meta": "MetaLeft", "win": "MetaLeft", "super": "MetaLeft", "cmd": "MetaLeft",
	"command": "MetaLeft", "lwin": "MetaLeft", "rwin": "MetaRight", "lmeta": "MetaLeft", "rmeta": "MetaRight",
	"enter": "Enter", "return": "Enter", "esc": "Escape", "escape": "Escape",
	"tab": "Tab", "space": "Space", "spacebar": "Space",
	"backspace": "Backspace", "bksp": "Backspace",
	"del": "Delete", "delete": "Delete", "ins": "Insert", "insert": "Insert",
	"home": "Home", "end": "End",
	"pgup": "PageUp", "pageup": "PageUp", "pgdn": "PageDown", "pagedown": "PageDown",
	"up": "ArrowUp", "down": "ArrowDown", "left": "ArrowLeft", "right": "ArrowRight",
	"arrowup": "ArrowUp", "arrowdown": "ArrowDown", "arrowleft": "ArrowLeft", "arrowright": "ArrowRight",
	"caps": "CapsLock", "capslock": "CapsLock",
	"num": "NumLock", "numlock": "NumLock",
	"scroll": "ScrollLock", "scrolllock": "ScrollLock",
	"printscreen": "PrintScreen", "prtsc": "PrintScreen", "print screen": "PrintScreen",
	"pause": "Pause", "menu": "ContextMenu", "contextmenu": "ContextMenu",
	"minus": "Minus", "equal": "Equal", "equals": "Equal",
	"bracketleft": "BracketLeft", "bracketright": "BracketRight",
	"backslash": "Backslash", "semicolon": "Semicolon", "quote": "Quote",
	"backquote": "Backquote", "grave": "Backquote",
	"comma": "Comma", "period": "Period", "dot": "Period", "slash": "Slash",
	"numpadadd": "NumpadAdd", "numpadsubtract": "NumpadSubtract",
	"numpadmultiply": "NumpadMultiply", "numpaddivide": "NumpadDivide",
	"numpaddecimal": "NumpadDecimal", "numpadenter": "NumpadEnter",
	"numpadequal": "NumpadEqual", "numpadcomma": "NumpadComma",
}
