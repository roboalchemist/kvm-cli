package jetkvm

import "sort"

// Method describes one JSON-RPC method implemented by the JetKVM Mini
// firmware. The catalog is derived from components/control_protocol/ in
// github.com/jetkvm/mini (the s_rpc_methods dispatch table).
type Method struct {
	// Name is the JSON-RPC method name.
	Name string `json:"name"`
	// Params lists the parameter names the firmware reads.
	Params []string `json:"params,omitempty"`
	// Mutates reports whether the call changes device or session state.
	Mutates bool `json:"mutates"`
	// Summary is a one-line description.
	Summary string `json:"summary"`
}

// Methods is the complete method table of JetKVM Mini firmware 0.5.x
// (github.com/jetkvm/mini, components/control_protocol/jetkvm_control.c).
var Methods = []Method{
	{Name: "ping", Summary: "Round-trip liveness check; answers \"pong\""},
	{Name: "reboot", Params: []string{"force"}, Mutates: true, Summary: "Reboot the device"},
	{Name: "getDeviceID", Summary: "Device identifier (also the mDNS host label)"},
	{Name: "getDeviceCapabilities", Summary: "Feature flags this firmware supports"},
	{Name: "getVideoState", Summary: "Video input state: mode, resolution, fps, streaming"},
	{Name: "getVideoLogStatus", Summary: "Video logging state"},
	{Name: "getLocalVersion", Summary: "SKU and system version"},
	{Name: "getNetworkState", Summary: "Live network state: addresses, link, DHCP lease"},
	{Name: "getWifiSettings", Summary: "Saved Wi-Fi networks and radio settings"},
	{Name: "setWifiBand", Params: []string{"band"}, Mutates: true, Summary: "Select the Wi-Fi band"},
	{Name: "scanWifiNetworks", Summary: "Scan for visible Wi-Fi networks"},
	{Name: "saveWifiNetwork", Params: []string{"ssid", "password"}, Mutates: true, Summary: "Store a Wi-Fi network"},
	{Name: "removeWifiNetwork", Mutates: true, Summary: "Forget a saved Wi-Fi network"},
	{Name: "connectWifiNetwork", Mutates: true, Summary: "Join a saved Wi-Fi network"},
	{Name: "getWifiAccessPoint", Summary: "Hotspot (access point) configuration"},
	{Name: "setWifiAccessPoint", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable the Wi-Fi hotspot"},
	{Name: "getNetworkSettings", Summary: "Persisted network settings (DHCP, static, hostname)"},
	{Name: "setNetworkSettings", Params: []string{"settings"}, Mutates: true, Summary: "Update persisted network settings"},
	{Name: "renewDHCPLease", Mutates: true, Summary: "Renew the DHCP lease"},
	{Name: "getMacAddressSettings", Summary: "MAC address mode and current address"},
	{Name: "setMacAddressSettings", Params: []string{"source"}, Mutates: true, Summary: "Choose the MAC address source"},
	{Name: "getPublicIPAddresses", Summary: "Last observed public IPv4/IPv6 addresses"},
	{Name: "getCloudState", Summary: "JetKVM Cloud registration and connection state"},
	{Name: "deregisterDevice", Mutates: true, Summary: "Remove the device from JetKVM Cloud"},
	{Name: "factoryReset", Mutates: true, Summary: "Erase configuration and reboot (destructive)"},
	{Name: "getAudioConfig", Summary: "Host audio streaming configuration"},
	{Name: "setAudioConfig", Params: []string{"params"}, Mutates: true, Summary: "Update host audio configuration"},
	{Name: "getTLSState", Summary: "HTTPS listener state"},
	{Name: "setTLSState", Params: []string{"state"}, Mutates: true, Summary: "Enable or disable HTTPS"},
	{Name: "getExtraHostnames", Summary: "Extra mDNS/DNS hostnames"},
	{Name: "setExtraHostnames", Params: []string{"hostnames"}, Mutates: true, Summary: "Set extra hostnames"},
	{Name: "getLocalAuthSessionTimeout", Summary: "Local login session timeout"},
	{Name: "setLocalAuthSessionTimeout", Params: []string{"timeoutMinutes"}, Mutates: true, Summary: "Set the login session timeout"},
	{Name: "getBacklightSettings", Summary: "Display backlight brightness and schedule"},
	{Name: "setBacklightSettings", Params: []string{"params"}, Mutates: true, Summary: "Set backlight brightness"},
	{Name: "getDisplayRotation", Summary: "Local display rotation"},
	{Name: "setDisplayRotation", Params: []string{"params"}, Mutates: true, Summary: "Rotate the local display"},
	{Name: "getDisplaySchedule", Summary: "Display on/off schedule"},
	{Name: "setDisplaySchedule", Params: []string{"params"}, Mutates: true, Summary: "Set the display schedule"},
	{Name: "getDisplayScheduleTimezones", Summary: "Timezones accepted by the display schedule"},
	{Name: "getKeyboardLayout", Summary: "Selected keyboard layout"},
	{Name: "setKeyboardLayout", Params: []string{"layout"}, Mutates: true, Summary: "Select the keyboard layout"},
	{Name: "getKeyboardLedState", Summary: "Keyboard LED state (caps/num/scroll)"},
	{Name: "getKeyDownState", Summary: "Keys currently held down"},
	{Name: "getUSBState", Summary: "USB gadget state (attached/addressed/configured)"},
	{Name: "getUsbDevices", Summary: "USB device functions exposed to the host"},
	{Name: "getUsbConfig", Summary: "USB function configuration"},
	{Name: "setUsbConfig", Params: []string{"usbConfig"}, Mutates: true, Summary: "Update USB function configuration"},
	{Name: "setUsbDevices", Params: []string{"devices"}, Mutates: true, Summary: "Enable/disable USB device functions"},
	{Name: "setUsbDeviceState", Params: []string{"device", "enabled"}, Mutates: true, Summary: "Toggle one USB device function"},
	{Name: "getUsbEmulationState", Summary: "USB emulation on/off state"},
	{Name: "setUsbEmulationState", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable USB emulation"},
	{Name: "getUsbDebuggingState", Summary: "USB debugging (CDC) state"},
	{Name: "setUsbDebuggingState", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable USB debugging"},
	{Name: "wakeHost", Mutates: true, Summary: "Send a Wake-on-LAN packet to the configured host"},
	{Name: "sendWOLMagicPacket", Params: []string{"macAddress", "broadcastIP"}, Mutates: true, Summary: "Send a WoL magic packet to an arbitrary MAC"},
	{Name: "getWakeOnLanDevices", Summary: "Saved Wake-on-LAN devices"},
	{Name: "setWakeOnLanDevices", Params: []string{"params"}, Mutates: true, Summary: "Replace the saved Wake-on-LAN devices"},
	{Name: "getKeyboardMacros", Summary: "Saved keyboard macros"},
	{Name: "setKeyboardMacros", Params: []string{"params"}, Mutates: true, Summary: "Replace the saved keyboard macros"},
	{Name: "runKeyboardMacro", Params: []string{"macro"}, Mutates: true, Summary: "Play a keyboard macro"},
	{Name: "getJigglerState", Summary: "Mouse jiggler on/off state"},
	{Name: "setJigglerState", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable the mouse jiggler"},
	{Name: "getJigglerConfig", Summary: "Mouse jiggler configuration"},
	{Name: "setJigglerConfig", Params: []string{"jigglerConfig"}, Mutates: true, Summary: "Update the mouse jiggler configuration"},
	{Name: "getTimezones", Summary: "Timezone list"},
	{Name: "getVirtualMediaState", Summary: "Mounted virtual media (image, mode, source)"},
	{Name: "getStorageState", Summary: "TF card state (present, mounted, capacity)"},
	{Name: "formatStorage", Mutates: true, Summary: "Format the TF card (destructive)"},
	{Name: "testTfCardOut", Params: []string{"out"}, Mutates: true, Summary: "Test-build helper: simulate TF card removal"},
	{Name: "getStorageSpace", Summary: "TF card capacity and free space"},
	{Name: "listStorageFiles", Summary: "Files on the TF card"},
	{Name: "checkMountUrl", Params: []string{"url"}, Summary: "Validate a virtual-media URL before mounting"},
	{Name: "mountWithHTTP", Params: []string{"url", "mode"}, Mutates: true, Summary: "Mount a remote image over HTTP"},
	{Name: "mountWithStorage", Params: []string{"filename", "mode"}, Mutates: true, Summary: "Mount an image from the TF card"},
	{Name: "mountBuiltinInstaller", Mutates: true, Summary: "Mount the built-in OS Services installer image"},
	{Name: "unmountImage", Mutates: true, Summary: "Unmount the current virtual media"},
	{Name: "deleteStorageFile", Params: []string{"filename"}, Mutates: true, Summary: "Delete a file from the TF card"},
	{Name: "startStorageFileUpload", Params: []string{"filename", "size", "sha256"}, Mutates: true, Summary: "Begin a TF card upload over /storage/upload"},
	{Name: "downloadToStorage", Mutates: true, Summary: "Download a URL straight to the TF card"},
	{Name: "startStorageDownload", Params: []string{"url", "filename"}, Mutates: true, Summary: "Start an HTTP download to the TF card"},
	{Name: "cancelStorageDownload", Mutates: true, Summary: "Cancel the running storage download"},
	{Name: "getStorageDownloadState", Summary: "Progress of the storage download"},
	{Name: "keyboardReport", Params: []string{"modifier", "keys"}, Mutates: true, Summary: "Send a 6-key rollover keyboard report (HID over rpc)"},
	{Name: "keypressReport", Params: []string{"key", "press"}, Mutates: true, Summary: "Press or release one key (HID over rpc)"},
	{Name: "absMouseReport", Params: []string{"x", "y", "buttons"}, Mutates: true, Summary: "Absolute mouse report, 0..32767 (HID over rpc)"},
	{Name: "relMouseReport", Params: []string{"dx", "dy", "buttons"}, Mutates: true, Summary: "Relative mouse report (HID over rpc)"},
	{Name: "getStreamQualityFactor", Summary: "Video quality factor (0 = auto)"},
	{Name: "setStreamQualityFactor", Params: []string{"factor"}, Mutates: true, Summary: "Set the video quality factor"},
	{Name: "getVideoCodecPreference", Summary: "Preferred video codec"},
	{Name: "getSupportedVideoCodecs", Summary: "Video codecs the firmware can send"},
	{Name: "setVideoCodecPreference", Params: []string{"codec"}, Mutates: true, Summary: "Choose the video codec"},
	{Name: "setVideoStreamPaused", Params: []string{"paused"}, Mutates: true, Summary: "Pause or resume video for this device (all viewers)"},
	{Name: "getEDID", Summary: "Current EDID"},
	{Name: "getEDIDPresets", Summary: "Available EDID presets"},
	{Name: "setEDID", Params: []string{"edid"}, Mutates: true, Summary: "Set the EDID"},
	{Name: "getHostDisplayIdleMode", Summary: "Host display idle mode"},
	{Name: "setHostDisplayIdleMode", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable host display idle mode"},
	{Name: "getVideoSleepMode", Summary: "Video sleep (idle shutdown) setting"},
	{Name: "setVideoSleepMode", Params: []string{"duration"}, Mutates: true, Summary: "Set the video sleep duration"},
	{Name: "getMqttSettings", Summary: "MQTT broker settings"},
	{Name: "setMqttSettings", Params: []string{"settings"}, Mutates: true, Summary: "Update MQTT broker settings"},
	{Name: "getMqttStatus", Summary: "MQTT connection status"},
	{Name: "testMqttConnection", Params: []string{"settings"}, Mutates: true, Summary: "Test an MQTT broker connection"},
	{Name: "getUpdateStatus", Summary: "Firmware update status"},
	{Name: "checkUpdateComponents", Params: []string{"params", "includePreRelease"}, Summary: "Check for updates without installing"},
	{Name: "tryUpdate", Mutates: true, Summary: "Install the latest firmware"},
	{Name: "tryUpdateComponents", Params: []string{"params", "includePreRelease", "resetConfig"}, Mutates: true, Summary: "Install selected firmware components"},
	{Name: "getAutoUpdateState", Summary: "Automatic update setting"},
	{Name: "setAutoUpdateState", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable automatic updates"},
	{Name: "getDevChannelState", Summary: "Development update channel setting"},
	{Name: "setDevChannelState", Params: []string{"enabled"}, Mutates: true, Summary: "Enable or disable the development channel"},
	{Name: "isUpdatePending", Summary: "Whether an update is pending a reboot"},
	{Name: "getUpdateApiUrl", Summary: "Update server base URL"},
	{Name: "setUpdateApiUrl", Params: []string{"url"}, Mutates: true, Summary: "Set the update server base URL"},
	{Name: "setCloudUrl", Params: []string{"apiUrl", "appUrl"}, Mutates: true, Summary: "Set the JetKVM Cloud endpoints"},
	{Name: "getOsServicesSettings", Summary: "OS Services companion settings"},
	{Name: "setOsServicesSettings", Params: []string{"settings"}, Mutates: true, Summary: "Update OS Services settings"},
	{Name: "guestClipboardGet", Summary: "Read the guest clipboard (OS Services)"},
	{Name: "guestClipboardSet", Params: []string{"text"}, Mutates: true, Summary: "Write the guest clipboard (OS Services)"},
	{Name: "guestFileDrop", Params: []string{"drop"}, Mutates: true, Summary: "Drop a file on the guest (OS Services)"},
	{Name: "guestUpdateStart", Mutates: true, Summary: "Start an OS Services companion update"},
	{Name: "getTailscaleStatus", Summary: "Tailscale client status"},
	{Name: "getTailscaleControlURL", Summary: "Tailscale control server URL"},
	{Name: "setTailscaleControlURL", Params: []string{"controlURL"}, Mutates: true, Summary: "Set the Tailscale control server URL"},
	{Name: "getTailscaleConfig", Summary: "Tailscale configuration"},
	{Name: "setTailscaleConfig", Params: []string{"enabled", "authKey"}, Mutates: true, Summary: "Enable Tailscale or log in with an auth key"},
	{Name: "logoutTailscale", Mutates: true, Summary: "Log out of Tailscale"},
	{Name: "getTailscaleOnlyAccess", Summary: "Tailscale-only access setting"},
	{Name: "setTailscaleOnlyAccess", Params: []string{"enabled"}, Mutates: true, Summary: "Restrict access to Tailscale"},
}

// MethodsCatalog returns the catalog filtered by the Mutates flag.
func MethodsCatalog(mutates bool) []Method {
	out := make([]Method, 0, len(Methods))
	for _, m := range Methods {
		if m.Mutates == mutates {
			out = append(out, m)
		}
	}
	return out
}

// LookupMethod finds a catalog entry by name.
func LookupMethod(name string) (Method, bool) {
	for _, m := range Methods {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

// MethodNames returns every method name, sorted.
func MethodNames() []string {
	out := make([]string, 0, len(Methods))
	for _, m := range Methods {
		out = append(out, m.Name)
	}
	sort.Strings(out)
	return out
}
