# JetKVM Mini support

`kvm-cli` drives two device families: the GL.iNet Comet (GL-RM1PE, PiKVM-based)
and the **JetKVM Mini** (ESP32-P4, <https://github.com/jetkvm/mini>). This
document covers the JetKVM path: its protocol, the full API map, the command
surface, and the differences from the GLKVM path.

The bench device used to develop and verify this support reports SKU
`jetkvm-mini-wireless` and firmware `0.5.24`.

---

## Protocol

The Mini does not expose a PiKVM-style REST API. It has a small HTTP surface
plus a WebRTC session that carries video and two data channels.

### HTTP endpoints

| Endpoint | Auth | Purpose |
|----------|------|---------|
| `POST /auth/login-local` | public | Password login; sets the `authToken` cookie |
| `POST /auth/logout` | cookie | Ends the session |
| `GET /device/status` | public | `{isSetup, factoryResetPending, sku}` — used for device detection |
| `GET /device` | cookie | `{authMode, deviceId}` |
| `GET /diagnostics` | cookie | ZIP bundle containing `diagnostics.json` (firmware, net, USB, video, memory) |
| `POST /webrtc/session?senderPlayoutDelay=off` | cookie | Creates the single WebRTC session; returns `{session, generation, ...}` |
| `GET /webrtc/events?session=...` | cookie | Long poll returning one signalling event (`offer`, `candidate`, `bye`, `idle`) |
| `POST /webrtc/signal` | cookie | Submits the answer, ICE candidates and `bye` |
| `GET /webrtc/stats` | cookie | Transport counters (peer state, RTP, data channels, memory) |
| `POST /storage/upload?...` | cookie | TF-card upload channel |

There is no username: the Mini authenticates with a password only.

### WebRTC session

`kvm-cli` uses the device's **HTTP signalling** API (the same one the firmware's
own acceptance page uses) rather than the browser WebSocket path:

1. `POST /webrtc/session` creates the session and its `generation` counter.
2. The device sends an `offer` over `GET /webrtc/events`.
3. The client answers over `POST /webrtc/signal` with `type: "answer"`.
   ICE candidates are posted one by one as `type: "candidate"`; candidate lines
   are stripped from the answer because the Mini's candidate policy only admits
   candidates submitted through the signalling endpoint.
4. The device offers one audio m-line (Opus), one video m-line (H.264) and the
   SCTP association. The client opens the data channels (`rpc`, `hidrpc`,
   `hidrpc-unreliable-ordered`, `hidrpc-unreliable-nonordered`) with DCEP.

**DTLS role:** the Mini's WebRTC stack (Espressif `esp_peer`) runs DTLS and SCTP
as the **client**. The answering peer must therefore be the DTLS **server**.
`pkg/jetkvm` sets `SetAnsweringDTLSRole(webrtc.DTLSRoleServer)`; without it the
ICE transport reaches `connected` but DTLS never completes and the data
channels stay in `connecting`.

**Single session:** the Mini serves one session at a time. Creating a session
replaces the previous one; the old client sees `410 Gone` on `/webrtc/events`
and `kvm-cli` reports "session replaced by another client".

### JSON-RPC (data channel `rpc`)

Messages are standard JSON-RPC 2.0: `{"jsonrpc":"2.0","method":...,"params":...,"id":...}`.
Replies carry `result` or `error`; notifications have a `method` and no `id`.
Immediately after the channel opens the device pushes `localVersion`,
`deviceCapabilities`, `videoInputState`, `networkState`, `usbState`,
`keyboardLedState`, `keysDownState` and later state changes.

### HID RPC (data channel `hidrpc`)

Binary reports, protocol v1 (`components/control_protocol/jetkvm_hidrpc.c`):

| Message | Bytes |
|---------|-------|
| Handshake | `01 01` (device replies `01 01`) |
| Keyboard report | `02 <modifier> <key0..key5>` (8 bytes) |
| Absolute mouse | `03 <x:int32 BE> <y:int32 BE> <buttons>` (10 bytes) |
| Wheel | `04 <wheel_y:int8> <wheel_x:int8>` |
| Keypress | `05 <usageId> <pressed:0|1>` |
| Relative mouse | `06 <dx:int8> <dy:int8> <buttons>` |
| Cancel macro | `08` |
| Keypress keep-alive | `09` |

The device also sends `32` (keyboard LEDs), `33` (key-down state) and `34`
(macro state) on the same channel. Input is ignored until the handshake is
acknowledged. Absolute coordinates use the HID descriptor's `0..32767` range;
`kvm-cli` maps stream pixels to that range using the current video mode.

### Video

H.264 Annex-B over RTP (`profile-level-id=4d001f`, packetization-mode 1). The
device sends a sync IDR for a new peer; `kvm-cli` also sends a PLI to request a
keyframe. A screenshot is produced by depacketizing one IDR access unit
(SPS/PPS/IDR) and decoding it with **ffmpeg** — the Mini streams H.264, so a
decoder is required. `ffmpeg` is looked up on `PATH`, or set `KVM_FFMPEG`.

---

## Credentials

The Mini has no username. The shared credential chain is used for the URL and
password (flags > `KVM_*` > `GLKVM_*` > gopass > config file > prompt):

```bash
export KVM_URL=http://192.168.0.248
export KVM_PASSWORD="$(op read 'op://Agents/jetkvm-w1/password')"
# or persist:
kvm-cli config set url http://192.168.0.248
kvm-cli config set password '...'
```

`--username` is accepted and ignored for JetKVM devices.

---

## Shared commands and `--type`

`kvm-cli` auto-detects the device family for the agent-critical verbs:

```bash
kvm-cli info                 # JetKVM: full document; GLKVM: /api/info
kvm-cli screenshot -o shot.jpg
kvm-cli hid status
kvm-cli hid type "hello" --enter
kvm-cli hid key Enter
kvm-cli hid combo ctrl+alt+del
kvm-cli hid mouse move 960 540
kvm-cli hid mouse click left --at 400,300
kvm-cli auth status
kvm-cli auth check
```

Detection probes `GET /device/status` (public). The JetKVM Mini answers with a
`sku`/`isSetup` document; a GLKVM answers 404. Force the family with
`--type glkvm` or `--type jetkvm`.

`--frames`, `--keep-alive` and `--until-stable` are not available on the JetKVM
screenshot path (the frame comes from a fresh keyframe, not a snapshot
endpoint), and `hid set-mouse-output` is a no-op because the Mini accepts both
absolute and relative reports.

---

## Command reference

Every command below talks JSON-RPC over a WebRTC session unless it says
otherwise. `kvm-cli jetkvm --help` lists the same tree.

### Discovery and diagnostics

| Command | Description |
|---------|-------------|
| `jetkvm status` | HTTP-only summary: identity, firmware, network, USB, stream, memory |
| `jetkvm info` | Full document: status + device + diagnostics + transport stats + live RPC state |
| `jetkvm methods` | Every JSON-RPC method the firmware implements (name, params, mutates, summary) |
| `jetkvm keys` | Every DOM key code mapped to its USB HID usage ID |
| `jetkvm rpc METHOD [JSON]` | Call any method (`--params '<json>'`, repeated `--param k=v`) |
| `jetkvm events [--seconds N] [--count N]` | Stream JSON-RPC notifications as JSON lines |
| `jetkvm auth status` / `check` | Session state / exit non-zero if the session is invalid |

### Screen, keyboard, mouse

| Command | Description |
|---------|-------------|
| `jetkvm screenshot [-o FILE|-] [--region X1,Y1,X2,Y2] [--scale N]` | Capture a JPEG via ffmpeg |
| `jetkvm hid status` | Keyboard LEDs, key-down state, macro state, USB state |
| `jetkvm hid keys` | Key code list |
| `jetkvm hid key NAME [--down] [--up]` | Tap, hold or release a key |
| `jetkvm hid combo ctrl+alt+del` | Press in order, release in reverse |
| `jetkvm hid type TEXT [--file F] [--enter] [--delay 20ms]` | US-layout typing |
| `jetkvm hid mouse move X Y [--pct] [--relative]` | Absolute pixels, percent, or relative deltas |
| `jetkvm hid mouse click BUTTON [--at X,Y] [--at-pct X,Y]` | Click, optionally after a move |
| `jetkvm hid mouse down/up BUTTON` | Hold/release a button |
| `jetkvm hid mouse wheel DX DY` | Scroll |
| `jetkvm hid macro-cancel` | Stop a playing keyboard macro |

### Video, display, EDID

| Command | Description |
|---------|-------------|
| `jetkvm video status` | Video state, quality, codec, codecs, sleep, log |
| `jetkvm video quality [FACTOR]` | Get/set the quality factor (0 = auto) |
| `jetkvm video codec [CODEC]` | Get/set the codec preference |
| `jetkvm video codecs` | Supported codecs |
| `jetkvm video pause [--off]` | Pause/resume video for every viewer |
| `jetkvm video sleep [SECONDS]` | Get/set the video sleep duration (`--off` disables) |
| `jetkvm video log` | Video diagnostics log |
| `jetkvm display status` | Local display rotation, backlight, schedule |
| `jetkvm display rotation [DEGREES]` | Get/set rotation (0/90/180/270) |
| `jetkvm display backlight [0..255]` | Get/set brightness |
| `jetkvm display schedule` | Display on/off schedule |
| `jetkvm edid get` / `presets` / `set VALUE` | HDMI EDID |

### Network, Wi-Fi, hostnames

| Command | Description |
|---------|-------------|
| `jetkvm network status` | Live state + persisted settings + Wi-Fi + hotspot + MAC + hostnames |
| `jetkvm network settings` | Persisted network settings |
| `jetkvm network public-ip` | Last observed public addresses |
| `jetkvm network dhcp-renew` | Renew the DHCP lease |
| `jetkvm network wifi scan` | Scan for networks |
| `jetkvm network wifi connect SSID [--password P]` | Save and join a network |
| `jetkvm network wifi forget SSID` | Forget a network |
| `jetkvm network wifi band [BAND]` | Get/set `auto`, `2.4ghz`, `5ghz` |
| `jetkvm network hotspot [on|off]` | Get/set the Wi-Fi hotspot |
| `jetkvm network hostnames [A,B]` | Get/set extra hostnames |

### USB, storage, virtual media

| Command | Description |
|---------|-------------|
| `jetkvm usb status` | USB state, emulation, devices, config, debugging |
| `jetkvm usb emulation [on|off]` | Get/set USB emulation |
| `jetkvm usb device [NAME] [on|off]` | List or toggle one USB function |
| `jetkvm usb debugging [on|off]` | Get/set USB debugging (CDC) |
| `jetkvm usb devices` / `config` | Device functions / descriptor config |
| `jetkvm storage status` | TF card state, free space, download state |
| `jetkvm storage list` | Files on the TF card |
| `jetkvm storage download URL FILE` | Download straight to the TF card |
| `jetkvm storage download-status` / `download-cancel` | Download progress/cancel |
| `jetkvm storage delete FILE --yes` | Delete a file |
| `jetkvm storage format --yes` | Format the TF card |
| `jetkvm media status` | Mounted image |
| `jetkvm media check URL` | Validate a URL (size/usable) |
| `jetkvm media mount SOURCE [--mode cdrom|disk]` | Mount from HTTP or the TF card |
| `jetkvm media mount-installer` | Mount the OS Services installer |
| `jetkvm media unmount` | Unmount |

The Mini's virtual-media HTTP client requires the server to honour HTTP Range
requests (it expects `206 Partial Content`).

### Power, cloud, overlays, MQTT

| Command | Description |
|---------|-------------|
| `jetkvm power wake` | Wake the configured host (Wake-on-LAN) |
| `jetkvm power wol-list` | Saved WoL devices |
| `jetkvm power wol-add MAC [--name N] [--broadcast IP]` | Add a device |
| `jetkvm power wol-remove MAC` | Remove a device |
| `jetkvm power wol-send MAC [--broadcast IP]` | Send a magic packet |
| `jetkvm tailscale status` | Tailscale state, config, control URL, only-access |
| `jetkvm tailscale enable [on|off]` | Enable/disable |
| `jetkvm tailscale login --auth-key KEY` | Log in |
| `jetkvm tailscale logout` | Log out |
| `jetkvm tailscale url` / `only-access [on|off]` | Control URL / Tailscale-only access |
| `jetkvm mqtt status` / `settings` | MQTT state and settings |
| `jetkvm mqtt set JSON` | Replace the (complete) MQTT settings object |
| `jetkvm mqtt test JSON` | Test a broker connection |
| `jetkvm cloud status` | Cloud registration/connection state |
| `jetkvm cloud deregister --yes` | Remove the device from JetKVM Cloud |

The Mini has **no ATX controller**: power control is Wake-on-LAN only.

### Macros, jiggler, updates, system

| Command | Description |
|---------|-------------|
| `jetkvm macros list` / `set JSON` / `run JSON` / `cancel` | Keyboard macros |
| `jetkvm jiggler status` / `set on|off` / `config [JSON]` | Mouse jiggler |
| `jetkvm update status` | Update state, auto-update, channel, pending, API URL, version |
| `jetkvm update check [--pre-release]` | Check for updates (no install) |
| `jetkvm update auto [on|off]` | Automatic updates |
| `jetkvm update channel [on|off]` | Development channel |
| `jetkvm update install --yes` | Install the latest firmware |
| `jetkvm update url [URL]` | Update server base URL |
| `jetkvm system reboot --yes` | Reboot |
| `jetkvm system factory-reset --yes` | Erase configuration and reboot |
| `jetkvm system tls [on|off]` | Get/set HTTPS (`self-signed`/`disabled`) |
| `jetkvm system session-timeout [MINUTES]` | Login session timeout |
| `jetkvm system audio [JSON]` | Host audio configuration |
| `jetkvm system keyboard-layout [LAYOUT]` | Keyboard layout |
| `jetkvm system timezones` | Timezone list |
| `jetkvm system mac [SOURCE]` | MAC address source |

Destructive commands are annotated with `MarkWrite`, honour `--dry-run`, and
require `--yes`/`-f`/`--force`.

---

## JSON-RPC method catalog

All 130 methods implemented by firmware 0.5.x, extracted from
`components/control_protocol/jetkvm_control.c`. `kvm-cli jetkvm methods` prints
the same table.

| Method | Params | Mutates | Summary |
|--------|--------|---------|---------|
| `ping` | — | no | Round-trip liveness check; answers "pong" |
| `reboot` | `force` | yes | Reboot the device |
| `getDeviceID` | — | no | Device identifier (also the mDNS host label) |
| `getDeviceCapabilities` | — | no | Feature flags this firmware supports |
| `getVideoState` | — | no | Video input state: mode, resolution, fps, streaming |
| `getVideoLogStatus` | — | no | Video logging state |
| `getLocalVersion` | — | no | SKU and system version |
| `getNetworkState` | — | no | Live network state: addresses, link, DHCP lease |
| `getWifiSettings` | — | no | Saved Wi-Fi networks and radio settings |
| `setWifiBand` | `band` | yes | Select the Wi-Fi band |
| `scanWifiNetworks` | — | no | Scan for visible Wi-Fi networks |
| `saveWifiNetwork` | `ssid`, `password` | yes | Store a Wi-Fi network |
| `removeWifiNetwork` | — | yes | Forget a saved Wi-Fi network |
| `connectWifiNetwork` | — | yes | Join a saved Wi-Fi network |
| `getWifiAccessPoint` | — | no | Hotspot (access point) configuration |
| `setWifiAccessPoint` | `enabled` | yes | Enable or disable the Wi-Fi hotspot |
| `getNetworkSettings` | — | no | Persisted network settings (DHCP, static, hostname) |
| `setNetworkSettings` | `settings` | yes | Update persisted network settings |
| `renewDHCPLease` | — | yes | Renew the DHCP lease |
| `getMacAddressSettings` | — | no | MAC address mode and current address |
| `setMacAddressSettings` | `source` | yes | Choose the MAC address source |
| `getPublicIPAddresses` | — | no | Last observed public IPv4/IPv6 addresses |
| `getCloudState` | — | no | JetKVM Cloud registration and connection state |
| `deregisterDevice` | — | yes | Remove the device from JetKVM Cloud |
| `factoryReset` | — | yes | Erase configuration and reboot (destructive) |
| `getAudioConfig` | — | no | Host audio streaming configuration |
| `setAudioConfig` | `params` | yes | Update host audio configuration |
| `getTLSState` | — | no | HTTPS listener state |
| `setTLSState` | `state` | yes | Enable or disable HTTPS |
| `getExtraHostnames` | — | no | Extra mDNS/DNS hostnames |
| `setExtraHostnames` | `hostnames` | yes | Set extra hostnames |
| `getLocalAuthSessionTimeout` | — | no | Local login session timeout |
| `setLocalAuthSessionTimeout` | `timeoutMinutes` | yes | Set the login session timeout |
| `getBacklightSettings` | — | no | Display backlight brightness and schedule |
| `setBacklightSettings` | `params` | yes | Set backlight brightness |
| `getDisplayRotation` | — | no | Local display rotation |
| `setDisplayRotation` | `params` | yes | Rotate the local display |
| `getDisplaySchedule` | — | no | Display on/off schedule |
| `setDisplaySchedule` | `params` | yes | Set the display schedule |
| `getDisplayScheduleTimezones` | — | no | Timezones accepted by the display schedule |
| `getKeyboardLayout` | — | no | Selected keyboard layout |
| `setKeyboardLayout` | `layout` | yes | Select the keyboard layout |
| `getKeyboardLedState` | — | no | Keyboard LED state (caps/num/scroll) |
| `getKeyDownState` | — | no | Keys currently held down |
| `getUSBState` | — | no | USB gadget state (attached/addressed/configured) |
| `getUsbDevices` | — | no | USB device functions exposed to the host |
| `getUsbConfig` | — | no | USB function configuration |
| `setUsbConfig` | `usbConfig` | yes | Update USB function configuration |
| `setUsbDevices` | `devices` | yes | Enable/disable USB device functions |
| `setUsbDeviceState` | `device`, `enabled` | yes | Toggle one USB device function |
| `getUsbEmulationState` | — | no | USB emulation on/off state |
| `setUsbEmulationState` | `enabled` | yes | Enable or disable USB emulation |
| `getUsbDebuggingState` | — | no | USB debugging (CDC) state |
| `setUsbDebuggingState` | `enabled` | yes | Enable or disable USB debugging |
| `wakeHost` | — | yes | Send a Wake-on-LAN packet to the configured host |
| `sendWOLMagicPacket` | `macAddress`, `broadcastIP` | yes | Send a WoL magic packet to an arbitrary MAC |
| `getWakeOnLanDevices` | — | no | Saved Wake-on-LAN devices |
| `setWakeOnLanDevices` | `params` | yes | Replace the saved Wake-on-LAN devices |
| `getKeyboardMacros` | — | no | Saved keyboard macros |
| `setKeyboardMacros` | `params` | yes | Replace the saved keyboard macros |
| `runKeyboardMacro` | `macro` | yes | Play a keyboard macro |
| `getJigglerState` | — | no | Mouse jiggler on/off state |
| `setJigglerState` | `enabled` | yes | Enable or disable the mouse jiggler |
| `getJigglerConfig` | — | no | Mouse jiggler configuration |
| `setJigglerConfig` | `jigglerConfig` | yes | Update the mouse jiggler configuration |
| `getTimezones` | — | no | Timezone list |
| `getVirtualMediaState` | — | no | Mounted virtual media (image, mode, source) |
| `getStorageState` | — | no | TF card state (present, mounted, capacity) |
| `formatStorage` | — | yes | Format the TF card (destructive) |
| `testTfCardOut` | `out` | yes | Test-build helper: simulate TF card removal |
| `getStorageSpace` | — | no | TF card capacity and free space |
| `listStorageFiles` | — | no | Files on the TF card |
| `checkMountUrl` | `url` | no | Validate a virtual-media URL before mounting |
| `mountWithHTTP` | `url`, `mode` | yes | Mount a remote image over HTTP |
| `mountWithStorage` | `filename`, `mode` | yes | Mount an image from the TF card |
| `mountBuiltinInstaller` | — | yes | Mount the built-in OS Services installer image |
| `unmountImage` | — | yes | Unmount the current virtual media |
| `deleteStorageFile` | `filename` | yes | Delete a file from the TF card |
| `startStorageFileUpload` | `filename`, `size`, `sha256` | yes | Begin a TF card upload over /storage/upload |
| `downloadToStorage` | — | yes | Download a URL straight to the TF card |
| `startStorageDownload` | `url`, `filename` | yes | Start an HTTP download to the TF card |
| `cancelStorageDownload` | — | yes | Cancel the running storage download |
| `getStorageDownloadState` | — | no | Progress of the storage download |
| `keyboardReport` | `modifier`, `keys` | yes | Send a 6-key rollover keyboard report (HID over rpc) |
| `keypressReport` | `key`, `press` | yes | Press or release one key (HID over rpc) |
| `absMouseReport` | `x`, `y`, `buttons` | yes | Absolute mouse report, 0..32767 (HID over rpc) |
| `relMouseReport` | `dx`, `dy`, `buttons` | yes | Relative mouse report (HID over rpc) |
| `getStreamQualityFactor` | — | no | Video quality factor (0 = auto) |
| `setStreamQualityFactor` | `factor` | yes | Set the video quality factor |
| `getVideoCodecPreference` | — | no | Preferred video codec |
| `getSupportedVideoCodecs` | — | no | Video codecs the firmware can send |
| `setVideoCodecPreference` | `codec` | yes | Choose the video codec |
| `setVideoStreamPaused` | `paused` | yes | Pause or resume video for this device (all viewers) |
| `getEDID` | — | no | Current EDID |
| `getEDIDPresets` | — | no | Available EDID presets |
| `setEDID` | `edid` | yes | Set the EDID |
| `getHostDisplayIdleMode` | — | no | Host display idle mode |
| `setHostDisplayIdleMode` | `enabled` | yes | Enable or disable host display idle mode |
| `getVideoSleepMode` | — | no | Video sleep (idle shutdown) setting |
| `setVideoSleepMode` | `duration` | yes | Set the video sleep duration |
| `getMqttSettings` | — | no | MQTT broker settings |
| `setMqttSettings` | `settings` | yes | Update MQTT broker settings |
| `getMqttStatus` | — | no | MQTT connection status |
| `testMqttConnection` | `settings` | yes | Test an MQTT broker connection |
| `getUpdateStatus` | — | no | Firmware update status |
| `checkUpdateComponents` | `params`, `includePreRelease` | no | Check for updates without installing |
| `tryUpdate` | — | yes | Install the latest firmware |
| `tryUpdateComponents` | `params`, `includePreRelease`, `resetConfig` | yes | Install selected firmware components |
| `getAutoUpdateState` | — | no | Automatic update setting |
| `setAutoUpdateState` | `enabled` | yes | Enable or disable automatic updates |
| `getDevChannelState` | — | no | Development update channel setting |
| `setDevChannelState` | `enabled` | yes | Enable or disable the development channel |
| `isUpdatePending` | — | no | Whether an update is pending a reboot |
| `getUpdateApiUrl` | — | no | Update server base URL |
| `setUpdateApiUrl` | `url` | yes | Set the update server base URL |
| `setCloudUrl` | `apiUrl`, `appUrl` | yes | Set the JetKVM Cloud endpoints |
| `getOsServicesSettings` | — | no | OS Services companion settings |
| `setOsServicesSettings` | `settings` | yes | Update OS Services settings |
| `guestClipboardGet` | — | no | Read the guest clipboard (OS Services) |
| `guestClipboardSet` | `text` | yes | Write the guest clipboard (OS Services) |
| `guestFileDrop` | `drop` | yes | Drop a file on the guest (OS Services) |
| `guestUpdateStart` | — | yes | Start an OS Services companion update |
| `getTailscaleStatus` | — | no | Tailscale client status |
| `getTailscaleControlURL` | — | no | Tailscale control server URL |
| `setTailscaleControlURL` | `controlURL` | yes | Set the Tailscale control server URL |
| `getTailscaleConfig` | — | no | Tailscale configuration |
| `setTailscaleConfig` | `enabled`, `authKey` | yes | Enable Tailscale or log in with an auth key |
| `logoutTailscale` | — | yes | Log out of Tailscale |
| `getTailscaleOnlyAccess` | — | no | Tailscale-only access setting |
| `setTailscaleOnlyAccess` | `enabled` | yes | Restrict access to Tailscale |

Notes:

- `keyboardReport`, `keypressReport`, `absMouseReport` and `relMouseReport` are
  HID-over-RPC equivalents of the `hidrpc` binary reports; `kvm-cli` uses the
  binary channel, but the RPC methods work for clients that only have `rpc`.
- `factoryReset`, `reboot`, `deregisterDevice`, `formatStorage`,
  `deleteStorageFile`, `tryUpdate`, `tryUpdateComponents` and
  `setVideoStreamPaused` change persistent or device-wide state.
- Methods marked "unavailable" by the firmware (for example USB configuration on
  a build without it) answer JSON-RPC `-32603` with an explanatory `data` field;
  `kvm-cli` surfaces that text.

---

## Verification

Support was developed against a live JetKVM Mini W (SKU `jetkvm-mini-wireless`,
firmware `0.5.24`, device id `80f1b2dbb865`) and the firmware sources in
`github.com/jetkvm/mini`.

- Hermetic tests: `go test ./pkg/jetkvm` (HTTP fake device, HID encodings, key
  tables, NAL/VPS parsing, method catalog).
- Live integration test: `go test -tags=integration ./pkg/jetkvm -run TestLive -v`
  (login, device documents, diagnostics ZIP, transport stats, signalling, RPC,
  HID handshake/keypress, screenshot decode).
- Live command sweeps: 56 read-only commands, 46 mutating commands (each change
  restored), the destructive `--yes` gates, and the remaining safe JSON-RPC
  methods. Device state was restored to its starting configuration afterwards
  (media unmounted, WoL list empty, jiggler on, backlight 35, rotation 270,
  quality auto, video sleep off, session timeout 0, auto-update on).

### Method coverage

All 130 firmware methods are catalogued by `kvm-cli jetkvm methods`. 110 were
invoked live (success, or the firmware's documented error where the
precondition was absent, such as no TF card or no OS Services session):

  `absMouseReport`, `cancelStorageDownload`, `checkMountUrl`, `checkUpdateComponents`,
  `deleteStorageFile`, `downloadToStorage`, `getAudioConfig`, `getAutoUpdateState`,
  `getBacklightSettings`, `getCloudState`, `getDevChannelState`, `getDeviceCapabilities`,
  `getDeviceID`, `getDisplayRotation`, `getDisplaySchedule`, `getDisplayScheduleTimezones`,
  `getEDID`, `getEDIDPresets`, `getExtraHostnames`, `getHostDisplayIdleMode`,
  `getJigglerConfig`, `getJigglerState`, `getKeyDownState`, `getKeyboardLayout`,
  `getKeyboardLedState`, `getKeyboardMacros`, `getLocalAuthSessionTimeout`, `getLocalVersion`,
  `getMacAddressSettings`, `getMqttSettings`, `getMqttStatus`, `getNetworkSettings`,
  `getNetworkState`, `getOsServicesSettings`, `getPublicIPAddresses`, `getStorageDownloadState`,
  `getStorageSpace`, `getStorageState`, `getStreamQualityFactor`, `getSupportedVideoCodecs`,
  `getTLSState`, `getTailscaleConfig`, `getTailscaleControlURL`, `getTailscaleOnlyAccess`,
  `getTailscaleStatus`, `getTimezones`, `getUSBState`, `getUpdateApiUrl`,
  `getUpdateStatus`, `getUsbConfig`, `getUsbDebuggingState`, `getUsbDevices`,
  `getUsbEmulationState`, `getVideoCodecPreference`, `getVideoLogStatus`, `getVideoSleepMode`,
  `getVideoState`, `getVirtualMediaState`, `getWakeOnLanDevices`, `getWifiAccessPoint`,
  `getWifiSettings`, `guestClipboardGet`, `guestClipboardSet`, `guestFileDrop`,
  `guestUpdateStart`, `isUpdatePending`, `keyboardReport`, `keypressReport`,
  `listStorageFiles`, `mountBuiltinInstaller`, `mountWithHTTP`, `mountWithStorage`,
  `ping`, `relMouseReport`, `runKeyboardMacro`, `scanWifiNetworks`,
  `sendWOLMagicPacket`, `setAudioConfig`, `setAutoUpdateState`, `setBacklightSettings`,
  `setDevChannelState`, `setDisplayRotation`, `setDisplaySchedule`, `setEDID`,
  `setExtraHostnames`, `setHostDisplayIdleMode`, `setJigglerConfig`, `setJigglerState`,
  `setKeyboardLayout`, `setKeyboardMacros`, `setLocalAuthSessionTimeout`, `setMqttSettings`,
  `setStreamQualityFactor`, `setTailscaleControlURL`, `setUpdateApiUrl`, `setUsbDebuggingState`,
  `setUsbDeviceState`, `setUsbDevices`, `setUsbEmulationState`, `setVideoCodecPreference`,
  `setVideoSleepMode`, `setVideoStreamPaused`, `setWakeOnLanDevices`, `setWifiAccessPoint`,
  `setWifiBand`, `startStorageDownload`, `startStorageFileUpload`, `testMqttConnection`,
  `unmountImage`, `wakeHost`

The remaining 20 were deliberately not executed:

  `connectWifiNetwork`, `deregisterDevice`, `factoryReset`, `formatStorage`,
  `logoutTailscale`, `reboot`, `removeWifiNetwork`, `renewDHCPLease`,
  `saveWifiNetwork`, `setCloudUrl`, `setMacAddressSettings`, `setNetworkSettings`,
  `setOsServicesSettings`, `setTLSState`, `setTailscaleConfig`, `setTailscaleOnlyAccess`,
  `setUsbConfig`, `testTfCardOut`, `tryUpdate`, `tryUpdateComponents`

- `reboot`, `factoryReset`, `deregisterDevice`, `formatStorage`, `tryUpdate`,
  `tryUpdateComponents` are destructive. Their `--yes` gates and `--dry-run`
  previews were verified, and none was executed against the bench device.
- `setTLSState`, `saveWifiNetwork`, `removeWifiNetwork`, `connectWifiNetwork`,
  `setNetworkSettings`, `renewDHCPLease`, `setMacAddressSettings`, `setCloudUrl`,
  `setTailscaleConfig`, `logoutTailscale`, `setTailscaleOnlyAccess` change the
  network path used to reach the device and could strand it.
- `setOsServicesSettings` and `setUsbConfig` change companion/USB descriptor
  configuration with no way to verify the companion side here.
- `testTfCardOut` is only registered in `JETKVM_TF_CARD_TEST` test builds
  (production firmware answers `-32601 Method not found`).

---

## Testing

Hermetic unit tests:

```bash
go test ./pkg/jetkvm
```

Live integration tests (opt-in; set the device URL and password):

```bash
KVM_URL=http://192.168.0.248 KVM_PASSWORD=... \
  go test -tags=integration ./pkg/jetkvm -run TestLive -v
```

Live command sweep (used to verify every command against the bench device):

```bash
export KVM_URL=http://192.168.0.248 KVM_PASSWORD=...
kvm-cli jetkvm status
kvm-cli jetkvm methods
kvm-cli jetkvm screenshot -o /tmp/shot.jpg
kvm-cli jetkvm hid type "hello" --enter
kvm-cli jetkvm rpc getVideoState
```

---

## Differences from the GLKVM path

| Area | GLKVM (Comet) | JetKVM Mini |
|------|---------------|-------------|
| API | REST `/api/*` + WebSocket HID | HTTP + WebRTC JSON-RPC/HID |
| Auth | username + password token | password cookie |
| Screenshot | `/api/streamer/snapshot` JPEG | H.264 over RTP, decoded with ffmpeg |
| ATX power | yes (GL-RM1PE wiring) | no — Wake-on-LAN only |
| Virtual media | `msd` REST endpoints | `mountWithHTTP`/`mountWithStorage` RPC |
| Serial console | `sendCustomCommand` | not implemented in firmware |
| Sessions | multiple | one session, newest wins |
| Overlay networks | tailscale/netbird/zerotier | Tailscale (built in) |
| 2FA / ASR / fingerbot / repeater / AP | yes | no |

GLKVM-only commands (`atx`, `msd`, `netbird`, `zerotier`, `repeater`, `ap`,
`modem`, `2fa`, `asr`, `fingerbot`, `init`, `turn`, `upgrade`) are not routed to
the JetKVM and will report a device error if pointed at one. Use the `jetkvm`
equivalents listed above.
