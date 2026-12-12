package config

import "time"

// Config represents the complete application configuration.
type Config struct {
	General GeneralConfig  `json:"general" yaml:"general"`
	BLE     BLEConfig      `json:"ble"     yaml:"ble"`
	MQTT    MQTTConfig     `json:"mqtt"    yaml:"mqtt"`
	Devices []DeviceConfig `json:"devices" yaml:"devices"`
}

// GeneralConfig holds general application settings.
type GeneralConfig struct {
	SleepFor           int    `json:"sleep_for"            yaml:"sleep_for"            default:"0"`
	Verbosity          string `json:"verbosity"            yaml:"verbosity"            default:"info"`
	HealthCheckEnabled bool   `json:"health_check_enabled" yaml:"health_check_enabled" default:"true"`
}

// BLEConfig holds Bluetooth adapter configuration.
type BLEConfig struct {
	// Adapter is the Bluetooth adapter to use (e.g. hci0), empty for the default adapter.
	Adapter string `json:"adapter" yaml:"adapter" default:""`
	// ScanTimeoutSeconds bounds each scan attempt when looking for a device.
	ScanTimeoutSeconds int `json:"scan_timeout_seconds" yaml:"scan_timeout_seconds" default:"30"`
	// ConnectTimeoutSeconds bounds each connection attempt.
	ConnectTimeoutSeconds int `json:"connect_timeout_seconds" yaml:"connect_timeout_seconds" default:"30"`
	// DeviceRetrySeconds caps the reconnect backoff for a lost device.
	DeviceRetrySeconds int `json:"device_retry_seconds" yaml:"device_retry_seconds" default:"5"`
	// PacketSize is the maximum GATT payload bytes per framed packet chunk. The
	// negotiated ATT MTU is not exposed by all platforms, so this must be a
	// value the peripheral can accept in a single notification/write.
	PacketSize int `json:"packet_size" yaml:"packet_size" default:"128"`
}

// DeviceRetryInterval returns the reconnect backoff cap as a duration.
// LoadConfig rejects values below 1 second; hand-constructed configs fall
// back to DefaultDeviceRetrySeconds here.
func (b BLEConfig) DeviceRetryInterval() time.Duration {
	if b.DeviceRetrySeconds < 1 {
		return time.Duration(DefaultDeviceRetrySeconds) * time.Second
	}
	return time.Duration(b.DeviceRetrySeconds) * time.Second
}

// ScanTimeout returns the scan attempt timeout as a duration.
func (b BLEConfig) ScanTimeout() time.Duration {
	if b.ScanTimeoutSeconds < 1 {
		return time.Duration(DefaultScanTimeoutSeconds) * time.Second
	}
	return time.Duration(b.ScanTimeoutSeconds) * time.Second
}

// ConnectTimeout returns the connection attempt timeout as a duration.
func (b BLEConfig) ConnectTimeout() time.Duration {
	if b.ConnectTimeoutSeconds < 1 {
		return time.Duration(DefaultConnectTimeoutSeconds) * time.Second
	}
	return time.Duration(b.ConnectTimeoutSeconds) * time.Second
}

// PacketChunkSize returns the maximum payload bytes per framed packet chunk.
func (b BLEConfig) PacketChunkSize() int {
	if b.PacketSize < 1 {
		return DefaultPacketSize
	}
	return b.PacketSize
}

// TLSConfig holds TLS/SSL configuration for MQTT connections.
type TLSConfig struct {
	Enabled  bool   `json:"enabled"  yaml:"enabled"  default:"false"`
	Insecure bool   `json:"insecure" yaml:"insecure" default:"false"`
	CA       string `json:"ca"       yaml:"ca"       default:""`
	Cert     string `json:"cert"     yaml:"cert"     default:""`
	Keyfile  string `json:"keyfile"  yaml:"keyfile"  default:""`
}

// HomeAssistantConfig holds Home Assistant integration settings.
type HomeAssistantConfig struct {
	Enabled         bool   `json:"enabled"          yaml:"enabled"          default:"true"`
	DiscoveryPrefix string `json:"discovery_prefix" yaml:"discovery_prefix" default:"homeassistant"`
	StatusTopic     string `json:"status_topic"     yaml:"status_topic"     default:"homeassistant/status"`
}

// MQTTConfig holds MQTT broker configuration.
type MQTTConfig struct {
	Host          string              `json:"host"          yaml:"host"          default:""`
	Port          int                 `json:"port"          yaml:"port"          default:"1883"`
	User          string              `json:"user"          yaml:"user"          default:""`
	Password      string              `json:"password"      yaml:"password"      default:""`
	TLS           TLSConfig           `json:"tls"           yaml:"tls"`
	BaseTopic     string              `json:"base_topic"    yaml:"base_topic"    default:"csi"`
	HomeAssistant HomeAssistantConfig `json:"homeassistant" yaml:"homeassistant"`
}

// DeviceConfig represents a single Chandler Systems BLE device configuration.
type DeviceConfig struct {
	// Address is the device MAC address (XX:XX:XX:XX:XX:XX). When empty the
	// first discovered Chandler Systems device is used.
	Address string `json:"address" yaml:"address" default:""`
	// Name is the display name for Home Assistant.
	Name string `json:"name" yaml:"name" default:"Water Softener"`
	// AuthToken is the 34 hex character (17 byte) device API token used by
	// Signature valves.
	AuthToken string `json:"auth_token,omitempty" yaml:"auth_token,omitempty" default:""`
	// Password is the Legacy View valve's Bluetooth PIN (the btPP menu code,
	// default 1234).
	Password string `json:"password,omitempty" yaml:"password,omitempty" default:"1234"`
	// PollSeconds is the Legacy View data poll interval in seconds.
	PollSeconds int `json:"poll_seconds,omitempty" yaml:"poll_seconds,omitempty" default:"60"`
	// Icon is the Home Assistant icon for the device's main sensor.
	Icon string `json:"icon,omitempty" yaml:"icon,omitempty" default:"mdi:water"`
	// ExpireAfter marks Home Assistant entities unavailable after this many
	// seconds without a state update (0 disables).
	ExpireAfter int `json:"expire_after,omitempty" yaml:"expire_after,omitempty" default:"0"`
	// ForceUpdate always publishes state updates even when unchanged.
	ForceUpdate bool `json:"force_update,omitempty" yaml:"force_update,omitempty" default:"false"`
}

// FindDeviceByAddress finds a device configuration by its MAC address.
func (c *Config) FindDeviceByAddress(address string) (*DeviceConfig, bool) {
	for i := range c.Devices {
		if c.Devices[i].Address == address {
			return &c.Devices[i], true
		}
	}
	return nil, false
}
