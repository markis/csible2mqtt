package config

import "github.com/creasty/defaults"

// DefaultDeviceRetrySeconds is the default cap for device reconnect backoff.
// Values below 1 second are rejected at load time; hand-constructed configs
// fall back to this default.
const DefaultDeviceRetrySeconds = 5

// DefaultScanTimeoutSeconds is the default timeout for each scan attempt.
const DefaultScanTimeoutSeconds = 30

// DefaultConnectTimeoutSeconds is the default timeout for each connection attempt.
const DefaultConnectTimeoutSeconds = 30

// DefaultPacketSize is the default maximum payload bytes per framed packet chunk.
const DefaultPacketSize = 128

// DefaultAuthTokenLength is the expected number of bytes in a device API token.
const DefaultAuthTokenLength = 17

// DefaultConfig returns a configuration with default values.
func DefaultConfig() *Config {
	config := &Config{
		Devices: make([]DeviceConfig, 0),
	}

	// Set default values using the defaults library
	if err := defaults.Set(config); err != nil {
		// If defaults fail, fall back to manual defaults
		config.General.SleepFor = 0
		config.General.Verbosity = "info"
		config.General.HealthCheckEnabled = true
		config.BLE.Adapter = ""
		config.BLE.ScanTimeoutSeconds = DefaultScanTimeoutSeconds
		config.BLE.ConnectTimeoutSeconds = DefaultConnectTimeoutSeconds
		config.BLE.DeviceRetrySeconds = DefaultDeviceRetrySeconds
		config.BLE.PacketSize = DefaultPacketSize
		config.MQTT.Port = 1883
		config.MQTT.BaseTopic = "csi"
		config.MQTT.HomeAssistant.Enabled = true
		config.MQTT.HomeAssistant.DiscoveryPrefix = "homeassistant"
		config.MQTT.HomeAssistant.StatusTopic = "homeassistant/status"
	}

	return config
}

// ValidVerbosityLevels returns the list of valid verbosity levels.
func ValidVerbosityLevels() []string {
	return []string{"none", "error", "warning", "info", "debug"}
}

// NewDeviceConfig returns a new DeviceConfig with default values applied.
func NewDeviceConfig() *DeviceConfig {
	device := &DeviceConfig{}
	if err := defaults.Set(device); err != nil {
		// Fallback to manual defaults
		device.Name = "Water Softener"
		device.Icon = "mdi:water"
		device.ExpireAfter = 0
		device.ForceUpdate = false
	}
	return device
}
