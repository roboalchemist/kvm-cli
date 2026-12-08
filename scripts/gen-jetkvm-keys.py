#!/usr/bin/env python3
"""Generate pkg/jetkvm/keys_generated.go from a jetkvm/mini checkout.

Usage:
    scripts/gen-jetkvm-keys.py /path/to/jetkvm-mini

The Mini's frontend owns the DOM KeyboardEvent.code -> USB HID usage table
(frontend/jetkvm-ui/src/keyboardMappings.ts). Generating the Go table from the
same source keeps `kvm-cli jetkvm hid` in step with the firmware.
"""
import re
import subprocess
import sys
from pathlib import Path

OUT = Path(__file__).resolve().parent.parent / "pkg" / "jetkvm" / "keys_generated.go"


def block(src: str, name: str) -> dict[str, int]:
    match = re.search(r"export const " + name + r" = \{(.*?)\n\} as", src, re.S)
    if not match:
        raise SystemExit(f"cannot find the {name} table")
    out: dict[str, int] = {}
    for line in match.group(1).splitlines():
        item = re.match(r"\s*([A-Za-z0-9_]+):\s*0x([0-9a-fA-F]+),", line)
        if item:
            out[item.group(1)] = int(item.group(2), 16)
    return out


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    repo = Path(sys.argv[1])
    src = (repo / "frontend/jetkvm-ui/src/keyboardMappings.ts").read_text()
    keys = block(src, "keys")
    mods = block(src, "modifiers")

    lines = [
        "// Code generated from jetkvm/mini frontend/jetkvm-ui/src/keyboardMappings.ts; DO NOT EDIT.",
        "// Regenerate with scripts/gen-jetkvm-keys.py against a jetkvm/mini checkout.",
        "",
        "package jetkvm",
        "",
        "// keyUsage maps a DOM KeyboardEvent.code to the USB HID usage ID the JetKVM",
        "// Mini expects for keypressReport and keyboardReport.",
        "var keyUsage = map[string]byte{",
    ]
    for name in sorted(keys):
        if keys[name] > 0xFF:
            raise SystemExit(f"{name} is not a HID usage: {keys[name]:#x}")
        lines.append(f'\t"{name}": 0x{keys[name]:02x},')
    lines += [
        "}",
        "",
        "// modifierBits maps a modifier DOM KeyboardEvent.code to the HID modifier",
        "// bit it sets in keyboardReport.",
        "var modifierBits = map[string]byte{",
    ]
    for name in sorted(mods):
        lines.append(f'\t"{name}": 0x{mods[name]:02x},')
    lines += ["}", ""]
    OUT.write_text("\n".join(lines) + "\n")
    subprocess.run(["gofmt", "-w", str(OUT)], check=True)
    print(f"wrote {OUT} ({len(keys)} keys, {len(mods)} modifiers)")


if __name__ == "__main__":
    main()
