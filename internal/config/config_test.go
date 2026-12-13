package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	testVerbosity  = "info"
	testBaseTopic  = "csi"
	testDeviceName = "Test Softener"
	testMQTTHost   = "localhost"
	testDeviceAddr = "AA:BB:CC:DD:EE:FF"
	testAuthToken  = "0123456789ABCDEF0123456789ABCDEF01"
	testNameOne    = "One"
	testNameTwo    = "Two"
	testConfigYAML = `general:
  verbosity: debug
ble:
  adapter: hci0
  device_retry_seconds: 10
mqtt:
  host: broker.local
  port: 1884
  base_topic: csi
devices:
  - address: "AA:BB:CC:DD:EE:FF"
    name: Test Softener
    auth_token: "01-23456789ABCDEF0123456789ABCDEF01"
`
	testConfigJSON = `{
  "general": {"verbosity": "debug"},
  "ble": {"adapter": "hci0", "device_retry_seconds": 10},
  "mqtt": {"host": "broker.local", "port": 1884},
  "devices": [
    {"address": "AA:BB:CC:DD:EE:FF", "name": "Test Softener", "auth_token": "0123456789ABCDEF0123456789ABCDEF01"}
  ]
}`
)

// writeTestConfig writes a config file with the given extension and returns its path.
func writeTestConfig(t *testing.T, ext string, content []byte) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "options"+ext)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}
	return path
}

func TestIsValidPassword(t *testing.T) {
	tests := []struct {
		password string
		valid    bool
	}{
		{"1234", true},
		{"0", true},
		{"9999", true},
		{"", false},
		{"12345", false},
		{"12a4", false},
	}
	for _, test := range tests {
		if got := isValidPassword(test.password); got != test.valid {
			t.Errorf("isValidPassword(%q) = %v, want %v", test.password, got, test.valid)
		}
	}
}

func TestValidateConfigInvalidPassword(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Address: testDeviceAddr, Name: testDeviceName, Password: "12a4"}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrInvalidPassword, got nil")
	}
}

func TestDefaultValues(t *testing.T) {
	config := DefaultConfig()
	if config.General.Verbosity != testVerbosity {
		t.Errorf("Expected verbosity '%s', got '%s'", testVerbosity, config.General.Verbosity)
	}
	if config.General.SleepFor != 0 {
		t.Errorf("Expected sleep_for 0, got %d", config.General.SleepFor)
	}
	if !config.General.HealthCheckEnabled {
		t.Error("Expected health_check_enabled to default to true")
	}
	if config.BLE.Adapter != "" {
		t.Errorf("Expected empty adapter, got '%s'", config.BLE.Adapter)
	}
	if config.BLE.DeviceRetrySeconds != DefaultDeviceRetrySeconds {
		t.Errorf("Expected device_retry_seconds %d, got %d", DefaultDeviceRetrySeconds, config.BLE.DeviceRetrySeconds)
	}
	if config.BLE.PacketSize != DefaultPacketSize {
		t.Errorf("Expected packet_size %d, got %d", DefaultPacketSize, config.BLE.PacketSize)
	}
	if config.MQTT.Port != 1883 {
		t.Errorf("Expected port 1883, got %d", config.MQTT.Port)
	}
	if config.MQTT.BaseTopic != testBaseTopic {
		t.Errorf("Expected base_topic '%s', got '%s'", testBaseTopic, config.MQTT.BaseTopic)
	}
	if !config.MQTT.HomeAssistant.IsEnabled() {
		t.Error("Expected homeassistant.enabled to default to true")
	}
	if config.MQTT.HomeAssistant.DiscoveryPrefix != "homeassistant" {
		t.Errorf("Expected discovery_prefix 'homeassistant', got '%s'", config.MQTT.HomeAssistant.DiscoveryPrefix)
	}
}

func TestLoadConfigYAML(t *testing.T) {
	path := writeTestConfig(t, ".yaml", []byte(testConfigYAML))

	config, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}

	if config.General.Verbosity != "debug" {
		t.Errorf("Expected verbosity 'debug', got '%s'", config.General.Verbosity)
	}
	if config.BLE.Adapter != "hci0" {
		t.Errorf("Expected adapter 'hci0', got '%s'", config.BLE.Adapter)
	}
	if config.BLE.DeviceRetrySeconds != 10 {
		t.Errorf("Expected device_retry_seconds 10, got %d", config.BLE.DeviceRetrySeconds)
	}
	if config.MQTT.Host != "broker.local" {
		t.Errorf("Expected host 'broker.local', got '%s'", config.MQTT.Host)
	}
	if config.MQTT.Port != 1884 {
		t.Errorf("Expected port 1884, got %d", config.MQTT.Port)
	}
	if len(config.Devices) != 1 {
		t.Fatalf("Expected 1 device, got %d", len(config.Devices))
	}
	device := config.Devices[0]
	if device.Address != testDeviceAddr {
		t.Errorf("Expected address '%s', got '%s'", testDeviceAddr, device.Address)
	}
	if device.Name != testDeviceName {
		t.Errorf("Expected name '%s', got '%s'", testDeviceName, device.Name)
	}
	// Dashes are stripped and the token is uppercased on load.
	expectedToken := "0123456789ABCDEF0123456789ABCDEF01"
	if device.AuthToken != expectedToken {
		t.Errorf("Expected token '%s', got '%s'", expectedToken, device.AuthToken)
	}
}

func TestLoadConfigJSON(t *testing.T) {
	path := writeTestConfig(t, ".json", []byte(testConfigJSON))

	config, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() failed: %v", err)
	}

	if config.MQTT.Host != "broker.local" {
		t.Errorf("Expected host 'broker.local', got '%s'", config.MQTT.Host)
	}
	if len(config.Devices) != 1 {
		t.Fatalf("Expected 1 device, got %d", len(config.Devices))
	}
	if config.Devices[0].Address != testDeviceAddr {
		t.Errorf("Expected address '%s', got '%s'", testDeviceAddr, config.Devices[0].Address)
	}
}

func TestLoadConfigNotFound(t *testing.T) {
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("Expected an error for a missing config file, got nil")
	}
}

func TestLoadConfigUnsupportedFormat(t *testing.T) {
	path := writeTestConfig(t, ".txt", []byte(testConfigYAML))
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("Expected an error for an unsupported format, got nil")
	}
}

func TestLoadConfigInvalidYAML(t *testing.T) {
	path := writeTestConfig(t, ".yaml", []byte("general: [broken"))
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("Expected an error for invalid YAML, got nil")
	}
}

func TestLoadConfigInvalidJSON(t *testing.T) {
	path := writeTestConfig(t, ".json", []byte("{broken"))
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("Expected an error for invalid JSON, got nil")
	}
}

func TestValidateConfigNoDevices(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrNoDevicesConfigured, got nil")
	}
}

func TestValidateConfigMQTTHostRequired(t *testing.T) {
	config := DefaultConfig()
	config.Devices = []DeviceConfig{{Name: testDeviceName, AuthToken: testAuthToken}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrMQTTHostRequired, got nil")
	}
}

func TestValidateConfigInvalidVerbosity(t *testing.T) {
	config := DefaultConfig()
	config.General.Verbosity = "invalid"
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Name: testDeviceName, AuthToken: testAuthToken}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrInvalidVerbosity, got nil")
	}
}

func TestValidateConfigInvalidDeviceRetry(t *testing.T) {
	config := DefaultConfig()
	config.BLE.DeviceRetrySeconds = 0
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Name: testDeviceName, AuthToken: testAuthToken}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrInvalidDeviceRetry, got nil")
	}
}

func TestValidateConfigEmptyName(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Address: testDeviceAddr, AuthToken: testAuthToken}}
	config = applyDefaults(config)
	if config.Devices[0].Name == "" {
		t.Fatal("Expected applyDefaults to set the device name")
	}
	if err := validateConfig(config); err != nil {
		t.Errorf("Expected valid config after defaults applied, got error: %v", err)
	}
}

func TestValidateConfigInvalidAddress(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Address: "not-a-mac", Name: testDeviceName, AuthToken: testAuthToken}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrInvalidDeviceAddr, got nil")
	}
}

func TestValidateConfigInvalidAuthToken(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{{Address: testDeviceAddr, Name: testDeviceName, AuthToken: "1234"}}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrInvalidAuthToken, got nil")
	}
}

func TestValidateConfigMultipleDevicesRequireAddresses(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{
		{Name: testNameOne, AuthToken: testAuthToken},
		{Address: testDeviceAddr, Name: testNameTwo, AuthToken: testAuthToken},
	}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrDeviceAddressEmpty, got nil")
	}
}

func TestValidateConfigDuplicateAddress(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{
		{Address: testDeviceAddr, Name: testNameOne, AuthToken: testAuthToken},
		{Address: testDeviceAddr, Name: testNameTwo, AuthToken: testAuthToken},
	}
	if err := validateConfig(config); err == nil {
		t.Fatal("Expected ErrDuplicateDeviceAddr, got nil")
	}
}

func TestValidateConfigValid(t *testing.T) {
	config := DefaultConfig()
	config.MQTT.Host = testMQTTHost
	config.Devices = []DeviceConfig{
		{Address: testDeviceAddr, Name: testNameOne, AuthToken: testAuthToken},
		{Address: "11:22:33:44:55:66", Name: testNameTwo, AuthToken: testAuthToken},
	}
	if err := validateConfig(config); err != nil {
		t.Errorf("Expected valid config, got error: %v", err)
	}
}

func TestIsValidMACAddress(t *testing.T) {
	tests := []struct {
		address string
		valid   bool
	}{
		{testDeviceAddr, true},
		{"AA-BB-CC-DD-EE-FF", false},
		{"AABBCCDDEEFF", false},
		{"ZZ:BB:CC:DD:EE:FF", false},
		{"", false},
		{"aa:bb:cc:dd:ee:ff", false}, // must be uppercase after normalization
	}
	for _, test := range tests {
		if got := isValidMACAddress(test.address); got != test.valid {
			t.Errorf("isValidMACAddress(%q) = %v, want %v", test.address, got, test.valid)
		}
	}
}

func TestIsValidAuthToken(t *testing.T) {
	tests := []struct {
		token string
		valid bool
	}{
		{testAuthToken, true},
		{"0123456789abcdef0123456789abcdef01", false}, // lowercase rejected (pre-normalization)
		{"", false},
		{"1234", false},
	}
	for _, test := range tests {
		if got := isValidAuthToken(test.token); got != test.valid {
			t.Errorf("isValidAuthToken(%q) = %v, want %v", test.token, got, test.valid)
		}
	}
}

func TestNormalizeAddress(t *testing.T) {
	if got := NormalizeAddress(" aa:bb:cc:dd:ee:ff "); got != testDeviceAddr {
		t.Errorf("NormalizeAddress() = %q, want %q", got, testDeviceAddr)
	}
}

func TestDeviceRetryInterval(t *testing.T) {
	tests := []struct {
		seconds int
		want    int
	}{
		{5, 5},
		{10, 10},
		{0, DefaultDeviceRetrySeconds},
		{-1, DefaultDeviceRetrySeconds},
	}
	for _, test := range tests {
		cfg := BLEConfig{DeviceRetrySeconds: test.seconds}
		if got := int(cfg.DeviceRetryInterval().Seconds()); got != test.want {
			t.Errorf("DeviceRetryInterval() with %d = %ds, want %ds", test.seconds, got, test.want)
		}
	}
}

func TestScanAndConnectTimeouts(t *testing.T) {
	cfg := BLEConfig{ScanTimeoutSeconds: 0, ConnectTimeoutSeconds: 0}
	if got := int(cfg.ScanTimeout().Seconds()); got != DefaultScanTimeoutSeconds {
		t.Errorf("ScanTimeout() = %ds, want %ds", got, DefaultScanTimeoutSeconds)
	}
	if got := int(cfg.ConnectTimeout().Seconds()); got != DefaultConnectTimeoutSeconds {
		t.Errorf("ConnectTimeout() = %ds, want %ds", got, DefaultConnectTimeoutSeconds)
	}
}

func TestPacketChunkSize(t *testing.T) {
	cfg := BLEConfig{PacketSize: 0}
	if got := cfg.PacketChunkSize(); got != DefaultPacketSize {
		t.Errorf("PacketChunkSize() = %d, want %d", got, DefaultPacketSize)
	}
	cfg.PacketSize = 64
	if got := cfg.PacketChunkSize(); got != 64 {
		t.Errorf("PacketChunkSize() = %d, want 64", got)
	}
}

func TestConfigYAMLAndJSONTagsMatch(t *testing.T) {
	yamlData, err := yaml.Marshal(DefaultConfig())
	if err != nil {
		t.Fatalf("Failed to marshal config as YAML: %v", err)
	}
	jsonData, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatalf("Failed to marshal config as JSON: %v", err)
	}

	// Round-trip both formats to ensure tags parse symmetrically.
	yamlConfig := &Config{}
	if err := yaml.Unmarshal(yamlData, yamlConfig); err != nil {
		t.Fatalf("Failed to unmarshal YAML config: %v", err)
	}
	jsonConfig := &Config{}
	if err := json.Unmarshal(jsonData, jsonConfig); err != nil {
		t.Fatalf("Failed to unmarshal JSON config: %v", err)
	}

	if yamlConfig.MQTT.BaseTopic != jsonConfig.MQTT.BaseTopic {
		t.Errorf("Base topic mismatch between YAML (%s) and JSON (%s)",
			yamlConfig.MQTT.BaseTopic, jsonConfig.MQTT.BaseTopic)
	}
}

func TestFindDeviceByAddress(t *testing.T) {
	config := DefaultConfig()
	config.Devices = []DeviceConfig{
		{Address: testDeviceAddr, Name: testNameOne},
		{Address: "11:22:33:44:55:66", Name: testNameTwo},
	}

	device, found := config.FindDeviceByAddress(testDeviceAddr)
	if !found {
		t.Fatal("Expected to find device by address")
	}
	if device.Name != testNameOne {
		t.Errorf("Expected device '%s', got '%s'", testNameOne, device.Name)
	}

	if _, found := config.FindDeviceByAddress("FF:FF:FF:FF:FF:FF"); found {
		t.Error("Expected no device for unknown address")
	}
}
