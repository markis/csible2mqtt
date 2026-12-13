// Package discovery provides functions to generate Home Assistant auto-discovery payloads and topics for Chandler Systems BLE devices.
package discovery

import (
	"fmt"
	"strings"

	"csible2mqtt/internal/config"
	"csible2mqtt/internal/mqtt"
	"csible2mqtt/pkg/version"
)

// SanitizeDeviceID converts a MAC address into a topic-safe device identifier.
// For example "AA:BB:CC:DD:EE:FF" becomes "aa_bb_cc_dd_ee_ff".
func SanitizeDeviceID(address string) string {
	return strings.ReplaceAll(strings.ToLower(address), ":", "_")
}

// Platform names used in Home Assistant discovery components.
const (
	platformSensor        = "sensor"
	platformBinarySensor  = "binary_sensor"
	stateClassMeasurement = "measurement"
	unitGallon            = "gal"
	unitGallonPerMinute   = "gal/min"
	unitDay               = "d"
	unitPound             = "lb"
	unitVolt              = "V"
	unitPercent           = "%"
	unitGrainsPerGallon   = "gpg"
	iconWater             = "mdi:water"
	iconBattery           = "mdi:battery"
	deviceClassWater      = "water"
	protocolLegacyView    = "legacyview"
)

// entity describes a single Home Assistant entity exposed for a device.
type entity struct {
	ObjectID    string
	Name        string
	Platform    string
	DeviceClass string
	StateClass  string
	Unit        string
	Icon        string
	// DisplayPrecision suggests the number of rendered decimals.
	DisplayPrecision int
}

// signatureEntities lists the entities published for Signature valves.
// Values are resolved from the "values" map of the device state topic
// payload; entities whose values have not been reported yet simply show as
// unknown in Home Assistant.
var signatureEntities = []entity{
	{ObjectID: "time", Name: "Time", Platform: platformSensor, Icon: "mdi:clock-outline"},
	{ObjectID: "regen_active", Name: "Regenerating", Platform: platformBinarySensor, Icon: "mdi:autorenew"},
	{ObjectID: "regen_step", Name: "Regen Step", Platform: platformSensor, Icon: "mdi:rotate-360"},
	{ObjectID: "device_type", Name: "Device Type", Platform: platformSensor, Icon: iconWater},
	{ObjectID: "firmware_version", Name: "Firmware Version", Platform: platformSensor, Icon: "mdi:chip"},
	{
		ObjectID: "present_flow", Name: "Present Flow", Platform: platformSensor,
		StateClass: stateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pump", DisplayPrecision: 2,
	},
	{ObjectID: "salt_remaining", Name: "Salt Remaining", Platform: platformSensor, Unit: unitPound, Icon: "mdi:shaker"},
	{ObjectID: "aeration_days", Name: "Aeration Days", Platform: platformSensor, Unit: unitDay, Icon: "mdi:air-filter"},
	{
		ObjectID: "battery_voltage", Name: "Battery Voltage", Platform: platformSensor, DeviceClass: "voltage",
		StateClass: stateClassMeasurement, Unit: unitVolt, Icon: iconBattery, DisplayPrecision: 2,
	},
	{
		ObjectID: "battery_percent", Name: "Battery", Platform: platformSensor, DeviceClass: "battery",
		StateClass: stateClassMeasurement, Unit: unitPercent, Icon: iconBattery,
	},
	{
		ObjectID: "total_gallons", Name: "Total Gallons", Platform: platformSensor, DeviceClass: deviceClassWater,
		StateClass: "total_increasing", Unit: unitGallon, Icon: "mdi:counter", DisplayPrecision: 0,
	},
	{
		ObjectID: "total_gallons_remaining", Name: "Total Gallons Remaining", Platform: platformSensor,
		Unit: unitGallon, Icon: "mdi:water-minus",
	},
	{
		ObjectID: "water_used_today", Name: "Water Used Today", Platform: platformSensor, DeviceClass: deviceClassWater,
		StateClass: "total_increasing", Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "avg_water_used", Name: "Average Water Used", Platform: platformSensor,
		Unit: unitGallon, Icon: "mdi:chart-line", DisplayPrecision: 0,
	},
	{
		ObjectID: "peak_flow_today", Name: "Peak Flow Today", Platform: platformSensor,
		StateClass: stateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pulse", DisplayPrecision: 2,
	},
	{ObjectID: "water_hardness", Name: "Water Hardness", Platform: platformSensor, Unit: unitGrainsPerGallon, Icon: "mdi:water-opacity"},
	{ObjectID: "days_until_regen", Name: "Days Until Regen", Platform: platformSensor, Unit: unitDay, Icon: "mdi:calendar-clock"},
	{ObjectID: "days_since_last_regen", Name: "Days Since Last Regen", Platform: platformSensor, Unit: unitDay, Icon: "mdi:calendar"},
	{
		ObjectID: "gallons_since_last_regen", Name: "Gallons Since Last Regen", Platform: platformSensor,
		Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{ObjectID: "regen_counter", Name: "Regen Counter", Platform: platformSensor, Icon: "mdi:numeric"},
	{ObjectID: "valve_error", Name: "Valve Error", Platform: platformSensor, Icon: "mdi:alert-circle"},
	rssiEntity,
}

// legacyViewEntities lists the entities published for Legacy View valves
// (CS_Meter_Soft and siblings).
var legacyViewEntities = []entity{
	{ObjectID: "time", Name: "Time", Platform: platformSensor, Icon: "mdi:clock-outline"},
	{ObjectID: "firmware_version", Name: "Firmware Version", Platform: platformSensor, Icon: "mdi:chip"},
	{
		ObjectID: "battery_voltage", Name: "Battery Voltage", Platform: platformSensor, DeviceClass: "voltage",
		StateClass: stateClassMeasurement, Unit: unitVolt, Icon: iconBattery, DisplayPrecision: 2,
	},
	{
		ObjectID: "current_flow", Name: "Current Flow", Platform: platformSensor,
		StateClass: stateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pump", DisplayPrecision: 2,
	},
	{
		ObjectID: "soft_water_remaining", Name: "Soft Water Remaining", Platform: platformSensor,
		DeviceClass: deviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "treated_usage_today", Name: "Treated Usage Today", Platform: platformSensor,
		DeviceClass: deviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "peak_flow_today", Name: "Peak Flow Today", Platform: platformSensor,
		StateClass: stateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pulse", DisplayPrecision: 2,
	},
	{ObjectID: "water_hardness", Name: "Water Hardness", Platform: platformSensor, Unit: unitGrainsPerGallon, Icon: "mdi:water-opacity"},
	{ObjectID: "regen_time", Name: "Regen Time", Platform: platformSensor, Icon: "mdi:clock-start"},
	{ObjectID: "regen_days", Name: "Regen Days", Platform: platformSensor, Unit: unitDay, Icon: "mdi:calendar-refresh"},
	{ObjectID: "days_to_regen", Name: "Days To Regen", Platform: platformSensor, Unit: unitDay, Icon: "mdi:calendar-clock"},
	{
		ObjectID: "water_used_yesterday", Name: "Water Used Yesterday", Platform: platformSensor,
		DeviceClass: deviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	rssiEntity,
}

// rssiEntity is the signal strength entity, published by both protocols
// from the advertisement that led to each connection.
var rssiEntity = entity{
	ObjectID:    "rssi",
	Name:        "Signal Strength",
	Platform:    platformSensor,
	DeviceClass: "signal_strength",
	StateClass:  stateClassMeasurement,
	Unit:        "dBm",
	Icon:        "mdi:signal",
}

// modelForProtocol returns the Home Assistant device model for a protocol.
func modelForProtocol(protocol string) string {
	if protocol == protocolLegacyView {
		return "Legacy View Valve"
	}
	return "Signature Valve"
}

// GenerateDiscoveryPayload generates a Home Assistant auto-discovery payload
// for a device, with the entity set matching its protocol.
func GenerateDiscoveryPayload(baseTopic string, device *config.DeviceConfig, protocol string) mqtt.HADiscoveryPayload {
	deviceID := SanitizeDeviceID(device.Address)

	entities := signatureEntities
	if protocol == protocolLegacyView {
		entities = legacyViewEntities
	}

	payload := mqtt.HADiscoveryPayload{
		Device: mqtt.DeviceInfo{
			Identifiers:  "csi_" + deviceID,
			Name:         device.Name,
			Manufacturer: "Chandler Systems, Inc.",
			Model:        modelForProtocol(protocol),
			SerialNumber: device.Address,
		},
		Origin: mqtt.OriginInfo{
			Name:       "csible2mqtt",
			SWVersion:  version.Version,
			SupportURL: "https://github.com/markis/csible2mqtt",
		},
		Components:        make(map[string]mqtt.Component, len(entities)+1),
		StateTopic:        GenerateStateTopic(baseTopic, device.Address),
		AvailabilityTopic: GenerateStatusTopic(baseTopic),
		QoS:               1,
	}

	for _, e := range entities {
		component := mqtt.Component{
			Platform:                  e.Platform,
			Name:                      e.Name,
			ValueTemplate:             fmt.Sprintf("{{ value_json.%s }}", e.ObjectID),
			UniqueID:                  deviceID + "_" + e.ObjectID,
			DeviceClass:               e.DeviceClass,
			StateClass:                e.StateClass,
			UnitOfMeasurement:         e.Unit,
			Icon:                      e.Icon,
			SuggestedDisplayPrecision: e.DisplayPrecision,
		}
		// The device icon customizes the headline water-capacity sensor of
		// each protocol.
		if (e.ObjectID == "salt_remaining" || e.ObjectID == "soft_water_remaining") && device.Icon != "" {
			component.Icon = device.Icon
		}
		if device.ExpireAfter > 0 {
			component.ExpireAfter = device.ExpireAfter
		}
		if device.ForceUpdate {
			component.ForceUpdate = true
		}
		payload.Components[deviceID+"_"+e.ObjectID] = component
	}

	// Last seen timestamp sensor sourced from the top-level lastseen field.
	lastSeen := mqtt.Component{
		Platform:      "sensor",
		Name:          "Last Seen",
		DeviceClass:   "timestamp",
		ValueTemplate: "{{ value_json.lastseen }}",
		UniqueID:      deviceID + "_lastseen",
	}
	if device.ExpireAfter > 0 {
		lastSeen.ExpireAfter = device.ExpireAfter
	}
	if device.ForceUpdate {
		lastSeen.ForceUpdate = true
	}
	payload.Components[deviceID+"_lastseen"] = lastSeen

	// Full device state is exposed as attributes on a representative entity.
	attributesID := deviceID + "_regen_step"
	if protocol == protocolLegacyView {
		attributesID = deviceID + "_regen_days"
	}
	if component, ok := payload.Components[attributesID]; ok {
		component.JSONAttributesTopic = GenerateAttributesTopic(baseTopic, device.Address)
		payload.Components[attributesID] = component
	}

	return payload
}

// GenerateDiscoveryTopic generates the MQTT topic for Home Assistant discovery.
func GenerateDiscoveryTopic(haDiscoveryTopic, deviceAddress string) string {
	return fmt.Sprintf("%s/device/%s/config", haDiscoveryTopic, SanitizeDeviceID(deviceAddress))
}

// GenerateStateTopic generates the MQTT topic for device state.
func GenerateStateTopic(baseTopic, deviceAddress string) string {
	return fmt.Sprintf("%s/%s/state", baseTopic, SanitizeDeviceID(deviceAddress))
}

// GenerateAttributesTopic generates the MQTT topic for device attributes.
func GenerateAttributesTopic(baseTopic, deviceAddress string) string {
	return fmt.Sprintf("%s/%s/attributes", baseTopic, SanitizeDeviceID(deviceAddress))
}

// GenerateStatusTopic generates the MQTT topic for online/offline status.
func GenerateStatusTopic(baseTopic string) string {
	return baseTopic + "/status"
}
