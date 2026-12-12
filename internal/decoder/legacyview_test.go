package decoder

import (
	"bytes"
	"testing"
)

// A hello response captured from the reference protocol: starts 74 74 00,
// with the BCD firmware version at 5-6, the authenticated flag at 7, the
// seed at 11, and the BCD serial at 13-16.
func legacyHelloBytes(authenticated bool) []byte {
	data := make([]byte, 17)
	data[0], data[1], data[2] = 0x74, 0x74, 0x00
	data[5], data[6] = 0x04, 0x40 // firmware 4.40
	if authenticated {
		data[7] = 0x80
	}
	data[11] = 0xA7 // seed
	data[13], data[14], data[15], data[16] = 0x12, 0x34, 0x56, 0x78
	return data
}

func TestParseLegacyHello(t *testing.T) {
	hello, err := parseLegacyHello(legacyHelloBytes(false))
	if err != nil {
		t.Fatalf("parseLegacyHello failed: %v", err)
	}
	if hello.seed != 0xA7 {
		t.Errorf("seed = 0x%02X, want 0xA7", hello.seed)
	}
	if hello.majorVersion != 4 || hello.minorVersion != 40 {
		t.Errorf("version = %d.%d, want 4.40", hello.majorVersion, hello.minorVersion)
	}
	if hello.authenticated {
		t.Error("authenticated should be false")
	}
	if hello.serial != "12345678" {
		t.Errorf("serial = %q, want 12345678", hello.serial)
	}

	authed, err := parseLegacyHello(legacyHelloBytes(true))
	if err != nil {
		t.Fatalf("parseLegacyHello failed: %v", err)
	}
	if !authed.authenticated {
		t.Error("authenticated should be true")
	}
}

func TestParseLegacyHelloRejectsInvalid(t *testing.T) {
	if _, err := parseLegacyHello([]byte{0x74, 0x74}); err == nil {
		t.Error("Expected error for short hello")
	}
	if _, err := parseLegacyHello([]byte{0x75, 0x75, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err == nil {
		t.Error("Expected error for non-hello packet")
	}
}

func TestLegacyPasswordCryptoRotation(t *testing.T) {
	// The rotation mutates its factor each call; distinct inputs produce a
	// deterministic sequence for a given init.
	crypt := legacyPasswordCrypto{}
	crypt.init(0x53, 0x0D)

	first := crypt.rotate(0x99)
	if first == 0 {
		t.Error("rotation produced zero")
	}
	second := crypt.rotate(first)
	if second == first {
		t.Error("rotation is not advancing state")
	}
}

func TestBuildLegacyLoginPacket(t *testing.T) {
	packet := buildLegacyLoginPacket(0xA7, 1234)

	if len(packet) != legacyPacketSize {
		t.Fatalf("login packet length = %d, want %d", len(packet), legacyPacketSize)
	}
	// Fixed header bytes from the reference implementation.
	expectedPrefix := []byte{0x74, 0x74, 0x50, 0x41, 0x53, 0x0D, 0x99}
	if !bytes.Equal(packet[:7], expectedPrefix) {
		t.Errorf("login prefix = %x, want %x", packet[:7], expectedPrefix)
	}
	// The remaining bytes carry the obfuscated PIN; they must not be zero.
	if bytes.Equal(packet[7:11], []byte{0, 0, 0, 0}) {
		t.Error("login PIN bytes are all zero")
	}
	// The rest of the packet stays filled with 0x74.
	if packet[11] != 0x74 || packet[19] != 0x74 {
		t.Error("login packet filler changed")
	}
}

func TestBuildLegacyLoginPacketDeterministic(t *testing.T) {
	// Same seed and PIN must produce the same packet.
	a := buildLegacyLoginPacket(0x42, 1234)
	b := buildLegacyLoginPacket(0x42, 1234)
	if !bytes.Equal(a, b) {
		t.Error("login packet is not deterministic")
	}
	// Different PINs produce different obfuscated bytes.
	c := buildLegacyLoginPacket(0x42, 9999)
	if bytes.Equal(a[7:11], c[7:11]) {
		t.Error("different PINs produced identical obfuscated bytes")
	}
}

// legacyDashboardBytes builds a dashboard packet with known values.
func legacyDashboardBytes() []byte {
	data := make([]byte, 18)
	data[0], data[1], data[2] = 0x75, 0x75, 0x00
	data[3] = 2                     // hour
	data[4] = 7                     // minute
	data[5] = 1                     // hour PM flag
	data[6] = 92                    // battery ADC
	data[7], data[8] = 0x03, 0x20   // current flow 800 -> 8.00
	data[9], data[10] = 0x0B, 0xB8  // soft remaining 3000
	data[11], data[12] = 0x01, 0xF4 // treated usage today 500
	data[13], data[14] = 0x01, 0x2C // peak flow 300 -> 3.00
	data[15] = 25                   // hardness
	data[16] = 2                    // regen hour
	data[17] = 0                    // regen PM flag
	return data
}

func TestParseLegacyDashboard(t *testing.T) {
	dashboard, err := parseLegacyDashboard(legacyDashboardBytes())
	if err != nil {
		t.Fatalf("parseLegacyDashboard failed: %v", err)
	}

	if dashboard.hour != 14 {
		t.Errorf("hour = %d, want 14 (PM adjustment)", dashboard.hour)
	}
	if dashboard.minute != 7 {
		t.Errorf("minute = %d, want 7", dashboard.minute)
	}
	// An ADC reading of 92 converts to roughly 8.09 volts.
	if dashboard.batteryVoltage < 8.09 || dashboard.batteryVoltage > 8.10 {
		t.Errorf("batteryVoltage = %v, want ~8.09", dashboard.batteryVoltage)
	}
	if dashboard.currentFlow != 8.0 {
		t.Errorf("currentFlow = %v, want 8.0", dashboard.currentFlow)
	}
	if dashboard.softWaterRemaining != 3000 {
		t.Errorf("softWaterRemaining = %d, want 3000", dashboard.softWaterRemaining)
	}
	if dashboard.treatedUsageToday != 500 {
		t.Errorf("treatedUsageToday = %d, want 500", dashboard.treatedUsageToday)
	}
	if dashboard.peakFlowToday != 3.0 {
		t.Errorf("peakFlowToday = %v, want 3.0", dashboard.peakFlowToday)
	}
	if dashboard.waterHardness != 25 {
		t.Errorf("waterHardness = %d, want 25", dashboard.waterHardness)
	}
	if dashboard.regenHour != 2 {
		t.Errorf("regenHour = %d, want 2", dashboard.regenHour)
	}
}

func TestParseLegacyDashboardRejectsInvalid(t *testing.T) {
	short := append([]byte{0x75, 0x75, 0x00}, make([]byte, 5)...)
	if _, err := parseLegacyDashboard(short); err == nil {
		t.Error("Expected error for short dashboard")
	}
	advanced := append([]byte{0x75, 0x75, 0x01, 0, 0}, make([]byte, 15)...)
	if _, err := parseLegacyDashboard(advanced); err == nil {
		t.Error("Expected error for non-dashboard packet")
	}
}

func TestParseLegacyAdvanced(t *testing.T) {
	data := []byte{0x75, 0x75, 0x01, 4, 2}
	advanced, err := parseLegacyAdvanced(data)
	if err != nil {
		t.Fatalf("parseLegacyAdvanced failed: %v", err)
	}
	if advanced.regenDays != 4 {
		t.Errorf("regenDays = %d, want 4", advanced.regenDays)
	}
	if advanced.daysToRegen != 2 {
		t.Errorf("daysToRegen = %d, want 2", advanced.daysToRegen)
	}

	if _, err := parseLegacyAdvanced([]byte{0x75, 0x75, 0x00, 1, 1}); err == nil {
		t.Error("Expected error for non-advanced packet")
	}
}

func TestParseLegacyHistory(t *testing.T) {
	// First chunk: 75 75 02 + 17 history bytes.
	first := append([]byte{0x75, 0x75, 0x02}, bytes.Repeat([]byte{1}, 17)...)
	second := bytes.Repeat([]byte{2}, 20)
	third := bytes.Repeat([]byte{3}, 20)
	fourth := bytes.Repeat([]byte{4}, 5)

	history, err := parseLegacyHistory([][]byte{first, second, third, fourth})
	if err != nil {
		t.Fatalf("parseLegacyHistory failed: %v", err)
	}
	if len(history) != legacyHistoryDays {
		t.Fatalf("history length = %d, want %d", len(history), legacyHistoryDays)
	}
	if history[0] != 1 {
		t.Errorf("history[0] = %d, want 1 (yesterday)", history[0])
	}
	if history[61] != 4 {
		t.Errorf("history[61] = %d, want 4 (last day)", history[61])
	}
}

func TestParseLegacyHistoryRejectsInvalid(t *testing.T) {
	first := append([]byte{0x75, 0x75, 0x02}, make([]byte, 17)...)
	if _, err := parseLegacyHistory([][]byte{first}); err == nil {
		t.Error("Expected error for missing chunks")
	}
	badFirst := append([]byte{0x75, 0x75, 0x00}, make([]byte, 17)...)
	if _, err := parseLegacyHistory([][]byte{badFirst, make([]byte, 20), make([]byte, 20), make([]byte, 5)}); err == nil {
		t.Error("Expected error for invalid first chunk")
	}
}

func TestLegacySnapshotAndAttributes(t *testing.T) {
	dashboard, err := parseLegacyDashboard(legacyDashboardBytes())
	if err != nil {
		t.Fatalf("parseLegacyDashboard failed: %v", err)
	}
	advanced := legacyAdvanced{regenDays: 4, daysToRegen: 2}
	history := make([]byte, legacyHistoryDays)
	history[0] = 12 // 120 gallons yesterday

	snapshot := legacySnapshot(&dashboard, &advanced, history, "4.40")
	if got := snapshot["time"]; got != "2:07 PM" {
		t.Errorf("time = %v, want 2:07 PM", got)
	}
	if got := snapshot["soft_water_remaining"]; got != 3000 {
		t.Errorf("soft_water_remaining = %v, want 3000", got)
	}
	if got := snapshot["firmware_version"]; got != "4.40" {
		t.Errorf("firmware_version = %v, want 4.40", got)
	}
	if got := snapshot["regen_time"]; got != "2:00 AM" {
		t.Errorf("regen_time = %v, want 2:00 AM", got)
	}
	if got := snapshot["water_used_yesterday"]; got != 120.0 {
		t.Errorf("water_used_yesterday = %v, want 120", got)
	}

	hello, err := parseLegacyHello(legacyHelloBytes(false))
	if err != nil {
		t.Fatalf("parseLegacyHello failed: %v", err)
	}
	attrs := legacyAttributes(hello, &dashboard, history)
	if attrs["serial_number"] != "12345678" {
		t.Errorf("serial_number = %v, want 12345678", attrs["serial_number"])
	}
	if attrs["firmware_version"] != "4.40" {
		t.Errorf("firmware_version = %v, want 4.40", attrs["firmware_version"])
	}
	usage, ok := attrs["water_usage_history"].([]map[string]any)
	if !ok || len(usage) != legacyHistoryDays {
		t.Fatalf("water_usage_history malformed: %T", attrs["water_usage_history"])
	}
	if usage[0]["gallons"] != 120.0 {
		t.Errorf("history[0] gallons = %v, want 120", usage[0]["gallons"])
	}
}

func TestFormatLegacyClock(t *testing.T) {
	tests := []struct {
		hour, minute int
		want         string
	}{
		{0, 0, "12:00 AM"},
		{9, 5, "9:05 AM"},
		{12, 0, "12:00 PM"},
		{14, 7, "2:07 PM"},
		{23, 59, "11:59 PM"},
	}
	for _, test := range tests {
		if got := formatLegacyClock(test.hour, test.minute); got != test.want {
			t.Errorf("formatLegacyClock(%d, %d) = %q, want %q", test.hour, test.minute, got, test.want)
		}
	}
}

func TestLegacyHelloAndGetDataPackets(t *testing.T) {
	if !bytes.Equal(legacyHelloPacket, bytes.Repeat([]byte{0x74}, 20)) {
		t.Error("hello packet must be twenty 0x74 bytes")
	}
	if !bytes.Equal(legacyGetDataPacket, bytes.Repeat([]byte{0x75}, 20)) {
		t.Error("get-data packet must be twenty 0x75 bytes")
	}
}
