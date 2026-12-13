// Package config handles loading and validating the application configuration.
package config

import (
	"errors"
	"fmt"
	"strings"

	haconfig "github.com/markis/ha-mqtt/config"
)

// Static errors for better error handling.
var (
	ErrNoDevicesConfigured = errors.New("at least one device must be configured")
	ErrMQTTHostRequired    = errors.New("MQTT host must be specified")
	ErrDeviceAddressEmpty  = errors.New("device address cannot be empty when multiple devices are configured")
	ErrInvalidDeviceAddr   = errors.New("invalid device address")
	ErrDeviceNameEmpty     = errors.New("device name cannot be empty")
	ErrInvalidAuthToken    = errors.New("invalid auth token")
	ErrInvalidPassword     = errors.New("invalid device password")
	ErrInvalidDeviceRetry  = errors.New("ble.device_retry_seconds must be at least 1")
	ErrDuplicateDeviceAddr = errors.New("duplicate device address")
)

// SearchPaths defines the order in which configuration files are searched.
var SearchPaths = []string{
	"/data/options.json",
	"/data/options.yaml",
	"/data/options.yml",
	"/etc/csible2mqtt.yaml",
}

// LoadConfig loads configuration from the first found config file or from the specified path.
func LoadConfig(configPath string) (*Config, error) {
	path, err := haconfig.Locate(configPath, SearchPaths)
	if err != nil {
		return nil, err //nolint:wrapcheck // Locate already names the file or search paths
	}

	config := &Config{}
	if loadErr := haconfig.Load(path, config); loadErr != nil {
		return nil, fmt.Errorf("failed to load configuration file %s: %w", path, loadErr)
	}

	// Apply defaults
	config = applyDefaults(config)

	// Get MQTT config from Supervisor if available and MQTT host is not set
	if config.MQTT.Host == "" {
		config, err = configureMQTTFromSupervisor(config)
		if err != nil {
			return nil, err
		}
	}

	// Fill MQTT and Home Assistant settings the file left out. BaseTopic has
	// no struct-tag default because it is application-specific.
	config.MQTT.SetDefaults("csi")

	// Normalize device fields (addresses, tokens) before validation
	config = normalizeDevices(config)

	// Validate the configuration
	if err := validateConfig(config); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return config, nil
}

// configureMQTTFromSupervisor retrieves MQTT configuration from the Home Assistant Supervisor.
func configureMQTTFromSupervisor(config *Config) (*Config, error) {
	supervisorMQTT, err := haconfig.GetMQTTFromSupervisor()
	if err != nil && !errors.Is(err, haconfig.ErrSupervisorNoToken) {
		return nil, fmt.Errorf("failed to get MQTT config from supervisor: %w", err)
	}
	if supervisorMQTT != nil {
		config.MQTT = *supervisorMQTT
		config.MQTT.SetDefaults("csi")
	}
	return config, nil
}

// applyDefaults applies any additional default values not handled by struct tags.
func applyDefaults(config *Config) *Config {
	for i := range config.Devices {
		if config.Devices[i].Name == "" {
			config.Devices[i].Name = "Water Softener"
		}
		if config.Devices[i].Icon == "" {
			config.Devices[i].Icon = "mdi:water"
		}
	}
	return config
}

// validateConfig validates the configuration.
func validateConfig(config *Config) error {
	// Check required fields
	if len(config.Devices) == 0 {
		return ErrNoDevicesConfigured
	}

	if config.MQTT.Host == "" {
		return ErrMQTTHostRequired
	}

	// Validate verbosity level
	if err := haconfig.ValidateVerbosity(config.General.Verbosity); err != nil {
		return fmt.Errorf("general.verbosity: %w", err)
	}

	// Validate the device reconnect backoff cap
	if config.BLE.DeviceRetrySeconds < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidDeviceRetry, config.BLE.DeviceRetrySeconds)
	}

	// Validate each device
	for i := range config.Devices {
		if err := validateDevice(&config.Devices[i]); err != nil {
			return fmt.Errorf("device %d (%s): %w", i+1, config.Devices[i].Name, err)
		}
	}

	// Addresses are required and unique when multiple devices are configured
	if len(config.Devices) > 1 {
		for i := range config.Devices {
			if config.Devices[i].Address == "" {
				return fmt.Errorf("device %d (%s): %w", i+1, config.Devices[i].Name, ErrDeviceAddressEmpty)
			}
		}
	}

	seenAddresses := make(map[string]struct{}, len(config.Devices))
	for i := range config.Devices {
		address := NormalizeAddress(config.Devices[i].Address)
		if _, exists := seenAddresses[address]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateDeviceAddr, address)
		}
		seenAddresses[address] = struct{}{}
	}

	return nil
}

// validateDevice validates a single device configuration.
func validateDevice(device *DeviceConfig) error {
	if device.Name == "" {
		return ErrDeviceNameEmpty
	}

	if device.Address != "" && !isValidMACAddress(device.Address) {
		return fmt.Errorf("%w '%s', expected XX:XX:XX:XX:XX:XX", ErrInvalidDeviceAddr, device.Address)
	}

	if device.AuthToken != "" && !isValidAuthToken(device.AuthToken) {
		return fmt.Errorf("%w, expected %d bytes as %d hex characters", ErrInvalidAuthToken, DefaultAuthTokenLength, DefaultAuthTokenLength*2)
	}

	if device.Password != "" && !isValidPassword(device.Password) {
		return fmt.Errorf("%w, expected up to %d digits", ErrInvalidPassword, MaxPasswordDigits)
	}

	return nil
}

// normalizeDevices ensures all device addresses are normalized.
func normalizeDevices(config *Config) *Config {
	for i := range config.Devices {
		config.Devices[i].Address = NormalizeAddress(config.Devices[i].Address)
		config.Devices[i].Name = strings.TrimSpace(config.Devices[i].Name)
		config.Devices[i].AuthToken = strings.TrimSpace(strings.ToUpper(strings.ReplaceAll(config.Devices[i].AuthToken, "-", "")))
	}
	return config
}

// NormalizeAddress uppercases and trims a MAC address.
func NormalizeAddress(address string) string {
	return strings.ToUpper(strings.TrimSpace(address))
}

// isValidMACAddress reports whether the address is a well-formed MAC address.
func isValidMACAddress(address string) bool {
	if len(address) != 17 {
		return false
	}
	for i, c := range address {
		if i%3 == 2 {
			if c != ':' {
				return false
			}
			continue
		}
		if !strings.ContainsRune("0123456789ABCDEF", c) {
			return false
		}
	}
	return true
}

// isValidAuthToken reports whether the token is 34 hex characters (17 bytes).
func isValidAuthToken(token string) bool {
	if len(token) != DefaultAuthTokenLength*2 {
		return false
	}
	for _, c := range token {
		if !strings.ContainsRune("0123456789ABCDEF", c) {
			return false
		}
	}
	return true
}

// MaxPasswordDigits is the maximum number of digits in a Legacy View PIN.
const MaxPasswordDigits = 4

// isValidPassword reports whether the password is 1-4 digits.
func isValidPassword(password string) bool {
	if password == "" || len(password) > MaxPasswordDigits {
		return false
	}
	for _, c := range password {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
