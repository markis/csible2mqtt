// Package discovery provides functions to generate Home Assistant auto-discovery payloads for Chandler Systems BLE devices.
package discovery

import (
	hads "github.com/markis/ha-mqtt/discovery"

	"csible2mqtt/internal/config"
	"csible2mqtt/pkg/version"
)

// Protocol selector used to choose the Legacy View entity set.
const protocolLegacyView = "legacyview"

// Units and icons used in Home Assistant discovery components.
const (
	unitGallon          = "gal"
	unitGallonPerMinute = "gal/min"
	unitDay             = "d"
	unitPound           = "lb"
	unitVolt            = "V"
	unitPercent         = "%"
	unitGrainsPerGallon = "gpg"
	iconBattery         = "mdi:battery"
	iconWater           = "mdi:water"
)

// signatureEntities lists the entities published for Signature valves.
// Values are resolved from the flattened device state payload; entities whose
// values have not been reported yet simply show as unknown in Home Assistant.
var signatureEntities = []hads.Entity{
	{ObjectID: "time", Name: "Time", Platform: hads.PlatformSensor, Icon: "mdi:clock-outline"},
	{ObjectID: "regen_active", Name: "Regenerating", Platform: hads.PlatformBinarySensor, Icon: "mdi:autorenew"},
	{ObjectID: "regen_step", Name: "Regen Step", Platform: hads.PlatformSensor, Icon: "mdi:rotate-360"},
	{ObjectID: "device_type", Name: "Device Type", Platform: hads.PlatformSensor, Icon: iconWater},
	{ObjectID: "firmware_version", Name: "Firmware Version", Platform: hads.PlatformSensor, Icon: "mdi:chip"},
	{
		ObjectID: "present_flow", Name: "Present Flow", Platform: hads.PlatformSensor,
		StateClass: hads.StateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pump", DisplayPrecision: 2,
	},
	{ObjectID: "salt_remaining", Name: "Salt Remaining", Platform: hads.PlatformSensor, Unit: unitPound, Icon: "mdi:shaker"},
	{ObjectID: "aeration_days", Name: "Aeration Days", Platform: hads.PlatformSensor, Unit: unitDay, Icon: "mdi:air-filter"},
	{
		ObjectID: "battery_voltage", Name: "Battery Voltage", Platform: hads.PlatformSensor, DeviceClass: "voltage",
		StateClass: hads.StateClassMeasurement, Unit: unitVolt, Icon: iconBattery, DisplayPrecision: 2,
	},
	{
		ObjectID: "battery_percent", Name: "Battery", Platform: hads.PlatformSensor, DeviceClass: hads.DeviceClassBattery,
		StateClass: hads.StateClassMeasurement, Unit: unitPercent, Icon: iconBattery,
	},
	{
		ObjectID: "total_gallons", Name: "Total Gallons", Platform: hads.PlatformSensor, DeviceClass: hads.DeviceClassWater,
		StateClass: hads.StateClassTotalIncreasing, Unit: unitGallon, Icon: "mdi:counter", DisplayPrecision: 0,
	},
	{
		ObjectID: "total_gallons_remaining", Name: "Total Gallons Remaining", Platform: hads.PlatformSensor,
		Unit: unitGallon, Icon: "mdi:water-minus",
	},
	{
		ObjectID: "water_used_today", Name: "Water Used Today", Platform: hads.PlatformSensor, DeviceClass: hads.DeviceClassWater,
		StateClass: hads.StateClassTotalIncreasing, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "avg_water_used", Name: "Average Water Used", Platform: hads.PlatformSensor,
		Unit: unitGallon, Icon: "mdi:chart-line", DisplayPrecision: 0,
	},
	{
		ObjectID: "peak_flow_today", Name: "Peak Flow Today", Platform: hads.PlatformSensor,
		StateClass: hads.StateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pulse", DisplayPrecision: 2,
	},
	{ObjectID: "water_hardness", Name: "Water Hardness", Platform: hads.PlatformSensor, Unit: unitGrainsPerGallon, Icon: "mdi:water-opacity"},
	{ObjectID: "days_until_regen", Name: "Days Until Regen", Platform: hads.PlatformSensor, Unit: unitDay, Icon: "mdi:calendar-clock"},
	{ObjectID: "days_since_last_regen", Name: "Days Since Last Regen", Platform: hads.PlatformSensor, Unit: unitDay, Icon: "mdi:calendar"},
	{
		ObjectID: "gallons_since_last_regen", Name: "Gallons Since Last Regen", Platform: hads.PlatformSensor,
		Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{ObjectID: "regen_counter", Name: "Regen Counter", Platform: hads.PlatformSensor, Icon: "mdi:numeric"},
	{ObjectID: "valve_error", Name: "Valve Error", Platform: hads.PlatformSensor, Icon: "mdi:alert-circle"},
	rssiEntity,
}

// legacyViewEntities lists the entities published for Legacy View valves
// (CS_Meter_Soft and siblings).
var legacyViewEntities = []hads.Entity{
	{ObjectID: "time", Name: "Time", Platform: hads.PlatformSensor, Icon: "mdi:clock-outline"},
	{ObjectID: "firmware_version", Name: "Firmware Version", Platform: hads.PlatformSensor, Icon: "mdi:chip"},
	{
		ObjectID: "battery_voltage", Name: "Battery Voltage", Platform: hads.PlatformSensor, DeviceClass: "voltage",
		StateClass: hads.StateClassMeasurement, Unit: unitVolt, Icon: iconBattery, DisplayPrecision: 2,
	},
	{
		ObjectID: "current_flow", Name: "Current Flow", Platform: hads.PlatformSensor,
		StateClass: hads.StateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pump", DisplayPrecision: 2,
	},
	{
		ObjectID: "soft_water_remaining", Name: "Soft Water Remaining", Platform: hads.PlatformSensor,
		DeviceClass: hads.DeviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "treated_usage_today", Name: "Treated Usage Today", Platform: hads.PlatformSensor,
		DeviceClass: hads.DeviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	{
		ObjectID: "peak_flow_today", Name: "Peak Flow Today", Platform: hads.PlatformSensor,
		StateClass: hads.StateClassMeasurement, Unit: unitGallonPerMinute, Icon: "mdi:pulse", DisplayPrecision: 2,
	},
	{ObjectID: "water_hardness", Name: "Water Hardness", Platform: hads.PlatformSensor, Unit: unitGrainsPerGallon, Icon: "mdi:water-opacity"},
	{ObjectID: "regen_time", Name: "Regen Time", Platform: hads.PlatformSensor, Icon: "mdi:clock-start"},
	{ObjectID: "regen_days", Name: "Regen Days", Platform: hads.PlatformSensor, Unit: unitDay, Icon: "mdi:calendar-refresh"},
	{ObjectID: "days_to_regen", Name: "Days To Regen", Platform: hads.PlatformSensor, Unit: unitDay, Icon: "mdi:calendar-clock"},
	{
		ObjectID: "water_used_yesterday", Name: "Water Used Yesterday", Platform: hads.PlatformSensor,
		DeviceClass: hads.DeviceClassWater, Unit: unitGallon, Icon: iconWater, DisplayPrecision: 0,
	},
	rssiEntity,
}

// rssiEntity is the signal strength entity, published by both protocols
// from the advertisement that led to each connection.
var rssiEntity = hads.Entity{
	ObjectID:    "rssi",
	Name:        "Signal Strength",
	Platform:    hads.PlatformSensor,
	DeviceClass: "signal_strength",
	StateClass:  hads.StateClassMeasurement,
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

// attributesObjectID returns the entity that carries the full device state as
// attributes, which differs by protocol.
func attributesObjectID(protocol string) string {
	if protocol == protocolLegacyView {
		return "regen_days"
	}
	return "regen_step"
}

// GenerateDiscoveryPayload generates a Home Assistant auto-discovery payload
// for a device, with the entity set matching its protocol.
func GenerateDiscoveryPayload(baseTopic string, device *config.DeviceConfig, protocol string) hads.Payload {
	deviceID := hads.NormalizeID(device.Address)

	entities := signatureEntities
	if protocol == protocolLegacyView {
		entities = legacyViewEntities
	}

	payload := hads.NewBuilder(device.Address).
		WithDevice(hads.DeviceInfo{
			Identifiers:  "csi_" + deviceID,
			Name:         device.Name,
			Manufacturer: "Chandler Systems, Inc.",
			Model:        modelForProtocol(protocol),
			SerialNumber: device.Address,
		}).
		WithOrigin(hads.OriginInfo{
			Name:       "csible2mqtt",
			SWVersion:  version.Version,
			SupportURL: "https://github.com/markis/csible2mqtt",
		}).
		WithTopics(baseTopic).
		AddEntities(entities, func(objectID string, component *hads.Component) {
			// The device icon customizes the headline water-capacity sensor of
			// each protocol.
			if (objectID == "salt_remaining" || objectID == "soft_water_remaining") && device.Icon != "" {
				component.Icon = device.Icon
			}
		}).
		AddLastSeen().
		WithAttributesTopic(baseTopic, attributesObjectID(protocol)).
		Build()

	// Per-device availability settings apply to every entity, including the
	// last-seen sensor.
	if device.ExpireAfter > 0 || device.ForceUpdate {
		for key := range payload.Components {
			component := payload.Components[key]
			if device.ExpireAfter > 0 {
				component.ExpireAfter = device.ExpireAfter
			}
			if device.ForceUpdate {
				component.ForceUpdate = true
			}
			payload.Components[key] = component
		}
	}

	return payload
}
