// Package config handles loading and validating the application configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/creasty/defaults"
	"gopkg.in/yaml.v3"
)

// Static errors for better error handling.
var (
	ErrConfigNotFound      = errors.New("configuration file not found")
	ErrUnsupportedFormat   = errors.New("unsupported configuration file format")
	ErrNoDevicesConfigured = errors.New("at least one device must be configured")
	ErrMQTTHostRequired    = errors.New("MQTT host must be specified")
	ErrInvalidVerbosity    = errors.New("invalid verbosity level")
	ErrDeviceAddressEmpty  = errors.New("device address cannot be empty when multiple devices are configured")
	ErrInvalidDeviceAddr   = errors.New("invalid device address")
	ErrDeviceNameEmpty     = errors.New("device name cannot be empty")
	ErrInvalidAuthToken    = errors.New("invalid auth token")
	ErrInvalidPassword     = errors.New("invalid device password")
	ErrInvalidDeviceRetry  = errors.New("ble.device_retry_seconds must be at least 1")
	ErrDuplicateDeviceAddr = errors.New("duplicate device address")
	ErrFileRead            = errors.New("unable to read configuration file")
	ErrJSONFormat          = errors.New("invalid JSON format")
	ErrYAMLFormat          = errors.New("invalid YAML format")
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
	var err error

	// If no config path is provided, search for the config file in the default locations
	if configPath == "" {
		for _, path := range SearchPaths {
			if fileExists(path) {
				configPath = path
				break
			}
		}
		if configPath == "" {
			return nil, fmt.Errorf("%w in search paths: %v", ErrConfigNotFound, SearchPaths)
		}
	}

	// Check if the file exists and is readable
	if !fileExists(configPath) {
		return nil, fmt.Errorf("%w: %s", ErrConfigNotFound, configPath)
	}

	// Load the configuration based on file extension
	config, err := loadConfigFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load configuration file %s: %w", configPath, err)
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
	supervisorMQTT, err := GetMQTTFromSupervisor()
	if err != nil && !errors.Is(err, ErrSupervisorNoToken) {
		return nil, fmt.Errorf("failed to get MQTT config from supervisor: %w", err)
	}
	if supervisorMQTT != nil {
		config.MQTT = *supervisorMQTT
		// Apply default values for fields not provided by supervisor
		if config.MQTT.BaseTopic == "" {
			config.MQTT.BaseTopic = "csi"
		}
		if config.MQTT.HomeAssistant.StatusTopic == "" {
			config.MQTT.HomeAssistant.StatusTopic = "homeassistant/status"
		}
		if config.MQTT.HomeAssistant.DiscoveryPrefix == "" {
			config.MQTT.HomeAssistant.DiscoveryPrefix = "homeassistant"
		}
	}
	return config, nil
}

// loadConfigFile loads a configuration file based on its extension.
func loadConfigFile(configPath string) (*Config, error) {
	// Clean the path to prevent directory traversal
	cleanPath := filepath.Clean(configPath)

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, errors.Join(ErrFileRead, err)
	}

	config := &Config{}

	// Set default values first
	if defaultsErr := defaults.Set(config); defaultsErr != nil {
		return nil, fmt.Errorf("failed to set default values: %w", defaultsErr)
	}

	ext := strings.ToLower(filepath.Ext(configPath))

	switch ext {
	case ".json", ".js":
		err = json.Unmarshal(data, config)
		if err != nil {
			return nil, errors.Join(ErrJSONFormat, err)
		}
	case ".yaml", ".yml":
		err = yaml.Unmarshal(data, config)
		if err != nil {
			return nil, errors.Join(ErrYAMLFormat, err)
		}
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedFormat, ext)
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
	if !slices.Contains(ValidVerbosityLevels(), config.General.Verbosity) {
		return fmt.Errorf("%w '%s', must be one of: %v",
			ErrInvalidVerbosity, config.General.Verbosity, ValidVerbosityLevels())
	}

	// Validate the device reconnect backoff cap
	if config.BLE.DeviceRetrySeconds < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidDeviceRetry, config.BLE.DeviceRetrySeconds)
	}

	// Validate each device
	seenAddresses := make(map[string]struct{}, len(config.Devices))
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

// fileExists checks if a file exists and is readable.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return !info.IsDir()
}
