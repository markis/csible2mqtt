package discovery

import (
	"testing"

	hads "github.com/markis/ha-mqtt/discovery"

	"csible2mqtt/internal/config"
	"csible2mqtt/pkg/version"
)

const (
	testBaseTopic   = "csidevice"
	testDeviceAddr  = "AA:BB:CC:DD:EE:FF"
	testDeviceID    = "aa_bb_cc_dd_ee_ff"
	testDeviceName  = "Test Softener"
	testStateTopic  = "csidevice/aa_bb_cc_dd_ee_ff/state"
	testAttrTopic   = "csidevice/aa_bb_cc_dd_ee_ff/attributes"
	testStatusTopic = "csidevice/status"
)

func testDevice() *config.DeviceConfig {
	return &config.DeviceConfig{
		Address: testDeviceAddr,
		Name:    testDeviceName,
		Icon:    "mdi:shaker",
	}
}

func TestGenerateDiscoveryPayloadLegacyView(t *testing.T) {
	device := testDevice()
	payload := GenerateDiscoveryPayload(testBaseTopic, device, "legacyview")

	if payload.Device.Model != "Legacy View Valve" {
		t.Errorf("Expected model 'Legacy View Valve', got '%s'", payload.Device.Model)
	}

	soft, ok := payload.Components[testDeviceID+"_soft_water_remaining"]
	if !ok {
		t.Fatal("Expected soft_water_remaining component for legacy view device")
	}
	if soft.DeviceClass != "water" {
		t.Errorf("Expected water device class, got '%s'", soft.DeviceClass)
	}
	if _, ok := payload.Components[testDeviceID+"_salt_remaining"]; ok {
		t.Error("Legacy view devices must not publish signature entities")
	}
	if _, ok := payload.Components[testDeviceID+"_days_to_regen"]; !ok {
		t.Error("Expected days_to_regen component for legacy view device")
	}
}

func TestGenerateDiscoveryPayload(t *testing.T) {
	device := testDevice()
	payload := GenerateDiscoveryPayload(testBaseTopic, device, "signature")

	verifyPayloadDeviceInfo(t, &payload)

	// Every declared entity must be present in the components map.
	salt, ok := payload.Components[testDeviceID+"_salt_remaining"]
	if !ok {
		t.Fatalf("Expected salt_remaining component in discovery payload")
	}
	if salt.Platform != hads.PlatformSensor {
		t.Errorf("Expected platform 'sensor', got '%s'", salt.Platform)
	}
	if salt.UniqueID != testDeviceID+"_salt_remaining" {
		t.Errorf("Expected unique id '%s', got '%s'", testDeviceID+"_salt_remaining", salt.UniqueID)
	}
	if salt.ValueTemplate != "{{ value_json['salt_remaining'] }}" {
		t.Errorf("Expected salt value template, got '%s'", salt.ValueTemplate)
	}
	if salt.UnitOfMeasurement != "lb" {
		t.Errorf("Expected unit 'lb', got '%s'", salt.UnitOfMeasurement)
	}

	regen := payload.Components[testDeviceID+"_regen_active"]
	if regen.Platform != hads.PlatformBinarySensor {
		t.Errorf("Expected platform 'binary_sensor', got '%s'", regen.Platform)
	}

	lastSeen, ok := payload.Components[testDeviceID+"_lastseen"]
	if !ok {
		t.Fatalf("Expected lastseen component in discovery payload")
	}
	if lastSeen.DeviceClass != hads.DeviceClassTimestamp {
		t.Errorf("Expected timestamp device class, got '%s'", lastSeen.DeviceClass)
	}
	if lastSeen.ValueTemplate != "{{ value_json['lastseen'] }}" {
		t.Errorf("Expected lastseen template, got '%s'", lastSeen.ValueTemplate)
	}

	// Attributes topic must be wired to one component.
	if payload.Components[testDeviceID+"_regen_step"].JSONAttributesTopic != testAttrTopic {
		t.Errorf("Expected attributes topic '%s' on regen_step, got '%s'",
			testAttrTopic, payload.Components[testDeviceID+"_regen_step"].JSONAttributesTopic)
	}
}

// verifyPayloadDeviceInfo asserts the top-level discovery payload fields.
func verifyPayloadDeviceInfo(t *testing.T, payload *hads.Payload) {
	t.Helper()

	if payload.Device.Name != testDeviceName {
		t.Errorf("Expected device name '%s', got '%s'", testDeviceName, payload.Device.Name)
	}
	if payload.Device.Manufacturer != "Chandler Systems, Inc." {
		t.Errorf("Expected manufacturer 'Chandler Systems, Inc.', got '%s'", payload.Device.Manufacturer)
	}
	if payload.Device.Model != "Signature Valve" {
		t.Errorf("Expected model 'Signature Valve', got '%s'", payload.Device.Model)
	}
	if payload.Device.Identifiers != "csi_"+testDeviceID {
		t.Errorf("Expected identifiers 'csi_%s', got '%s'", testDeviceID, payload.Device.Identifiers)
	}
	if payload.Origin.Name != "csible2mqtt" {
		t.Errorf("Expected origin name 'csible2mqtt', got '%s'", payload.Origin.Name)
	}
	if payload.Origin.SWVersion != version.Version {
		t.Errorf("Expected SW version '%s', got '%s'", version.Version, payload.Origin.SWVersion)
	}
	if payload.StateTopic != testStateTopic {
		t.Errorf("Expected state topic '%s', got '%s'", testStateTopic, payload.StateTopic)
	}
	if payload.AvailabilityTopic != testStatusTopic {
		t.Errorf("Expected availability topic '%s', got '%s'", testStatusTopic, payload.AvailabilityTopic)
	}
	if payload.QoS != 1 {
		t.Errorf("Expected QoS 1, got %d", payload.QoS)
	}
}

func TestGenerateDiscoveryPayloadExpireAfter(t *testing.T) {
	device := testDevice()
	device.ExpireAfter = 120
	device.ForceUpdate = true
	payload := GenerateDiscoveryPayload(testBaseTopic, device, "signature")

	for id, component := range payload.Components {
		if component.ExpireAfter != 120 {
			t.Errorf("Component %s: expected expire_after 120, got %d", id, component.ExpireAfter)
		}
		if !component.ForceUpdate {
			t.Errorf("Component %s: expected force_update true", id)
		}
	}
}

func TestDiscoveryPayloadComponentCount(t *testing.T) {
	signaturePayload := GenerateDiscoveryPayload(testBaseTopic, testDevice(), "signature")
	expected := len(signatureEntities) + 1 // + lastseen
	if len(signaturePayload.Components) != expected {
		t.Errorf("Expected %d components, got %d", expected, len(signaturePayload.Components))
	}

	legacyPayload := GenerateDiscoveryPayload(testBaseTopic, testDevice(), "legacyview")
	expectedLegacy := len(legacyViewEntities) + 1
	if len(legacyPayload.Components) != expectedLegacy {
		t.Errorf("Expected %d legacy components, got %d", expectedLegacy, len(legacyPayload.Components))
	}
}

func TestDiscoveryPayloadUsesDeviceIcon(t *testing.T) {
	payload := GenerateDiscoveryPayload(testBaseTopic, testDevice(), "signature")

	if got := payload.Components[testDeviceID+"_salt_remaining"].Icon; got != "mdi:shaker" {
		t.Errorf("Expected device icon on salt_remaining, got '%s'", got)
	}
}

func TestDiscoveryPayloadUsesProtocolSpecificAttributesTopic(t *testing.T) {
	legacy := GenerateDiscoveryPayload(testBaseTopic, testDevice(), "legacyview")

	if got := legacy.Components[testDeviceID+"_regen_days"].JSONAttributesTopic; got != testAttrTopic {
		t.Errorf("Expected attributes topic on regen_days, got '%s'", got)
	}
	if _, ok := legacy.Components[testDeviceID+"_regen_step"]; ok {
		t.Error("Legacy view payload must not carry the signature regen_step entity")
	}
}
