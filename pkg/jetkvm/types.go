package jetkvm

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// RawMap is a generic JSON object used for payloads that are not modelled.
type RawMap map[string]any

// LocalVersion is returned by getLocalVersion and the localVersion event.
type LocalVersion struct {
	SKU           string `json:"sku"`
	SystemVersion string `json:"systemVersion"`
	AppVersion    string `json:"appVersion,omitempty"`
}

// LocalVersion calls getLocalVersion.
func (s *Session) LocalVersion(ctx context.Context) (*LocalVersion, error) {
	var out LocalVersion
	if err := s.CallInto(ctx, "getLocalVersion", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// VideoState is returned by getVideoState and the videoInputState event.
type VideoState struct {
	Ready      bool   `json:"ready"`
	Streaming  int    `json:"streaming"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FPS        int    `json:"fps"`
	Source     string `json:"source"`
	OSServices *struct {
		Connected       bool   `json:"connected"`
		Video           bool   `json:"video"`
		VideoRegistered bool   `json:"videoRegistered"`
		Clipboard       bool   `json:"clipboard"`
		ApprovalPending bool   `json:"approvalPending"`
		Fingerprint     string `json:"fingerprint"`
	} `json:"osServices,omitempty"`
}

// VideoState calls getVideoState.
func (s *Session) VideoState(ctx context.Context) (*VideoState, error) {
	var out VideoState
	if err := s.CallInto(ctx, "getVideoState", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// NetworkState is returned by getNetworkState and the networkState event.
type NetworkState struct {
	IPv4Addresses []string `json:"ipv4_addresses"`
	IPv6Addresses []string `json:"ipv6_addresses"`
	InterfaceName string   `json:"interface_name"`
	Hostname      string   `json:"hostname"`
	MACAddress    string   `json:"mac_address"`
	Up            bool     `json:"up"`
	Online        bool     `json:"online"`
	IPv4Ready     bool     `json:"ipv4_ready"`
	IPv6Ready     bool     `json:"ipv6_ready"`
	IPv4Address   string   `json:"ipv4_address"`
	LastUpdated   string   `json:"last_updated"`
	DHCPLease     *struct {
		IP        string   `json:"ip"`
		Netmask   string   `json:"netmask"`
		Hostname  string   `json:"hostname"`
		ServerID  string   `json:"server_id"`
		Routers   []string `json:"routers"`
		DNSServer []string `json:"dns_servers"`
	} `json:"dhcp_lease,omitempty"`
}

// NetworkState calls getNetworkState.
func (s *Session) NetworkState(ctx context.Context) (*NetworkState, error) {
	var out NetworkState
	if err := s.CallInto(ctx, "getNetworkState", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// VirtualMediaState is returned by getVirtualMediaState.
type VirtualMediaState struct {
	Source       string `json:"source"`
	URL          string `json:"url,omitempty"`
	Filename     string `json:"filename,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Mounted      bool   `json:"mounted,omitempty"`
	CDROM        bool   `json:"cdrom,omitempty"`
	MountedImage string `json:"mountedImage,omitempty"`
}

// VirtualMediaState calls getVirtualMediaState.
func (s *Session) VirtualMediaState(ctx context.Context) (*VirtualMediaState, error) {
	var out VirtualMediaState
	if err := s.CallInto(ctx, "getVirtualMediaState", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StorageState is returned by getStorageState.
type StorageState struct {
	Present    bool   `json:"present"`
	Mounted    bool   `json:"mounted"`
	Formatted  bool   `json:"formatted"`
	Filesystem string `json:"filesystem,omitempty"`
	Error      string `json:"error,omitempty"`
}

// StorageState calls getStorageState.
func (s *Session) StorageState(ctx context.Context) (*StorageState, error) {
	var out StorageState
	if err := s.CallInto(ctx, "getStorageState", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StorageSpace is returned by getStorageSpace.
type StorageSpace struct {
	TotalBytes int64 `json:"total"`
	FreeBytes  int64 `json:"free"`
	UsedBytes  int64 `json:"used,omitempty"`
}

// StorageSpace calls getStorageSpace.
func (s *Session) StorageSpace(ctx context.Context) (*StorageSpace, error) {
	var out StorageSpace
	if err := s.CallInto(ctx, "getStorageSpace", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StorageFiles is returned by listStorageFiles.
type StorageFiles struct {
	Files []StorageFile `json:"files"`
}

// StorageFile is one entry of listStorageFiles.
type StorageFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ListStorageFiles calls listStorageFiles.
func (s *Session) ListStorageFiles(ctx context.Context) ([]StorageFile, error) {
	raw, err := s.Call(ctx, "listStorageFiles", nil)
	if err != nil {
		return nil, err
	}
	var list StorageFiles
	if err := json.Unmarshal(raw, &list); err == nil && list.Files != nil {
		return list.Files, nil
	}
	var files []StorageFile
	if err := json.Unmarshal(raw, &files); err == nil {
		return files, nil
	}
	return nil, fmt.Errorf("jetkvm: unexpected listStorageFiles result: %s", truncate(string(raw), 200))
}

// WOLDevice is one saved Wake-on-LAN target. The field names match the
// firmware's setWakeOnLanDevices contract (name, macAddress, broadcastIP).
type WOLDevice struct {
	Name      string `json:"name"`
	MAC       string `json:"macAddress"`
	Broadcast string `json:"broadcastIP,omitempty"`
}

// WakeOnLanDevices calls getWakeOnLanDevices. The device returns an array or
// an object with a devices key, depending on firmware.
func (s *Session) WakeOnLanDevices(ctx context.Context) ([]WOLDevice, error) {
	raw, err := s.Call(ctx, "getWakeOnLanDevices", nil)
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		Devices []WOLDevice `json:"devices"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Devices != nil {
		return wrapper.Devices, nil
	}
	var devices []WOLDevice
	if err := json.Unmarshal(raw, &devices); err == nil {
		return devices, nil
	}
	return nil, fmt.Errorf("jetkvm: unexpected getWakeOnLanDevices result: %s", truncate(string(raw), 200))
}

// MqttStatus is returned by getMqttStatus.
type MqttStatus struct {
	Configured bool   `json:"configured"`
	Connected  bool   `json:"connected"`
	Broker     string `json:"broker,omitempty"`
	State      string `json:"state,omitempty"`
	Error      string `json:"error,omitempty"`
}

// MqttStatus calls getMqttStatus.
func (s *Session) MqttStatus(ctx context.Context) (*MqttStatus, error) {
	var out MqttStatus
	if err := s.CallInto(ctx, "getMqttStatus", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TailscaleStatus is returned by getTailscaleStatus.
type TailscaleStatus struct {
	Enabled      bool     `json:"enabled"`
	State        string   `json:"state,omitempty"`
	Hostname     string   `json:"hostname,omitempty"`
	TailscaleIP  []string `json:"tailscaleIPs,omitempty"`
	BackendState string   `json:"backendState,omitempty"`
	Error        string   `json:"error,omitempty"`
}

// TailscaleStatusValue calls getTailscaleStatus.
func (s *Session) TailscaleStatusValue(ctx context.Context) (*TailscaleStatus, error) {
	var out TailscaleStatus
	if err := s.CallInto(ctx, "getTailscaleStatus", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateStatus is returned by getUpdateStatus.
type UpdateStatus struct {
	CurrentVersion  string `json:"currentVersion,omitempty"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable,omitempty"`
	State           string `json:"state,omitempty"`
	Error           string `json:"error,omitempty"`
	Progress        int    `json:"progress,omitempty"`
}

// UpdateStatusValue calls getUpdateStatus.
func (s *Session) UpdateStatusValue(ctx context.Context) (*UpdateStatus, error) {
	var out UpdateStatus
	if err := s.CallInto(ctx, "getUpdateStatus", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// USBState is returned by getUSBState. The device returns a bare string
// ("configured") or an object, depending on the firmware.
type USBState struct {
	State      string `json:"state,omitempty"`
	Connected  bool   `json:"connected,omitempty"`
	Enabled    bool   `json:"enabled,omitempty"`
	Configured bool   `json:"configured,omitempty"`
	Raw        any    `json:"-"`
}

// USBStateValue calls getUSBState and normalises the reply.
func (s *Session) USBStateValue(ctx context.Context) (*USBState, error) {
	raw, err := s.Call(ctx, "getUSBState", nil)
	if err != nil {
		return nil, err
	}
	out := &USBState{}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		out.State = str
		out.Configured = str == "configured"
		out.Connected = str != "" && str != "not attached"
		out.Raw = str
		return out, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("jetkvm: decode getUSBState: %w", err)
	}
	out.Raw = raw
	return out, nil
}

// BacklightSettings is returned by getBacklightSettings.
type BacklightSettings struct {
	Brightness int `json:"brightness"`
	DimAfter   int `json:"dimAfter,omitempty"`
	OffAfter   int `json:"offAfter,omitempty"`
}

// Diagnostics is the diagnostics.json document inside GET /diagnostics.
type Diagnostics struct {
	SchemaVersion int    `json:"schemaVersion"`
	DeviceID      string `json:"deviceId"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	ResetReason   int    `json:"resetReason"`
	Firmware      struct {
		Project   string `json:"project"`
		Version   string `json:"version"`
		IDF       string `json:"idfVersion"`
		BuildDate string `json:"buildDate"`
		BuildTime string `json:"buildTime"`
	} `json:"firmware"`
	Net struct {
		Interface string `json:"interface"`
		Hostname  string `json:"hostname"`
		MAC       string `json:"mac"`
		IPv4      string `json:"ipv4"`
		Netmask   string `json:"netmask"`
		Gateway   string `json:"gateway"`
		DNSMain   string `json:"dnsMain"`
		DNSBackup string `json:"dnsBackup"`
		Up        bool   `json:"up"`
		Online    bool   `json:"online"`
		DHCP      bool   `json:"dhcp"`
	} `json:"net"`
	USBState struct {
		Enabled            bool `json:"enabled"`
		HIDReady           bool `json:"hidReady"`
		Transitioning      bool `json:"transitioning"`
		LastError          int  `json:"lastError"`
		ConfigError        int  `json:"configurationError"`
		TransitionFails    int  `json:"transitionFailures"`
		ConfigurationFails int  `json:"configurationFailures"`
	} `json:"usbState"`
	Stream struct {
		Ready          bool `json:"ready"`
		Connected      bool `json:"connected"`
		Width          int  `json:"width"`
		Height         int  `json:"height"`
		FPS            int  `json:"fps"`
		FramesSent     int  `json:"framesSent"`
		FramesReplaced int  `json:"framesReplaced"`
		SendErrors     int  `json:"sendErrors"`
		RTPPackets     int  `json:"rtpPackets"`
	} `json:"stream"`
	Memory struct {
		InternalFree    int64 `json:"internalFree"`
		InternalMinimum int64 `json:"internalMinimum"`
		PSRAMFree       int64 `json:"psramFree"`
		PSRAMMinimum    int64 `json:"psramMinimum"`
	} `json:"memory"`
}

// Diagnostics downloads GET /diagnostics (a ZIP bundle) and returns its
// diagnostics.json document.
func (c *Client) Diagnostics(ctx context.Context) (*Diagnostics, error) {
	resp, err := c.authed(ctx, http.MethodGet, "/diagnostics", nil, "")
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("jetkvm: read diagnostics: %w", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("jetkvm: diagnostics is not a zip: %w", err)
	}
	for _, f := range zr.File {
		if f.Name != "diagnostics.json" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("jetkvm: open diagnostics.json: %w", err)
		}
		defer func() { _ = rc.Close() }()
		var out Diagnostics
		if err := json.NewDecoder(rc).Decode(&out); err != nil {
			return nil, fmt.Errorf("jetkvm: decode diagnostics.json: %w", err)
		}
		return &out, nil
	}
	return nil, fmt.Errorf("jetkvm: diagnostics bundle has no diagnostics.json")
}

// WebRTCStats fetches GET /webrtc/stats.
func (c *Client) WebRTCStats(ctx context.Context) (RawMap, error) {
	resp, err := c.authed(ctx, http.MethodGet, "/webrtc/stats", nil, "")
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp)
	}
	var out RawMap
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("jetkvm: decode webrtc stats: %w", err)
	}
	return out, nil
}
