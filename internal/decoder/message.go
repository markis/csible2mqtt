package decoder

import "csible2mqtt/internal/config"

// Device protocols supported by the decoder.
const (
	// ProtocolSignature is the Signature valve protocol (custom CSI GATT
	// profile, framed JSON stream with an API token).
	ProtocolSignature = "signature"
	// ProtocolLegacyView is the Legacy View valve protocol (Nordic UART
	// Service, request/response packets with a PIN login).
	ProtocolLegacyView = "legacyview"
)

// Message carries a decoded device state update to the controller. It is
// emitted after a device has authenticated and delivered usable data.
type Message struct {
	// DeviceID is the resolved uppercase MAC address of the device.
	DeviceID string
	// Protocol identifies the device protocol: ProtocolSignature or
	// ProtocolLegacyView.
	Protocol string
	// RSSI is the received signal strength in dBm from the advertisement
	// that led to this connection.
	RSSI int16
	// Config is the configuration of the device that produced the message.
	Config *config.DeviceConfig
	// State holds the entity values keyed by entity object ID.
	State map[string]any
	// Attributes holds the full decoded device state.
	Attributes map[string]any
}
