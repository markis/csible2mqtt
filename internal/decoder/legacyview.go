package decoder

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Legacy View protocol packet sizes and timeouts. The Legacy View valve
// (CS_Meter_Soft, EVB019/EVB034 hardware) speaks a request/response packet
// protocol over the Nordic UART Service, mirroring the pycsmeter reference
// client.
const (
	// legacyPacketSize is the fixed write length for hello, login, and
	// get-data requests.
	legacyPacketSize = 20
	// legacyPacketTimeout bounds the wait for each response packet.
	legacyPacketTimeout = 15 * time.Second
	// legacyHistoryChunks is the number of packets the history response
	// spans.
	legacyHistoryChunks = 4
	// legacyHistoryDays is the number of daily usage entries the valve
	// reports.
	legacyHistoryDays = 62
)

// Legacy View packet errors.
var (
	ErrLegacyPacket        = errors.New("invalid legacy packet")
	ErrLegacyAuthenticated = errors.New("legacy valve rejected the password")
)

// Legacy View packet type markers (first byte, second byte, packet ID).
const (
	legacyHelloByte   = 0x74
	legacyDataByte    = 0x75
	legacyIDHello     = 0x00
	legacyIDDashboard = 0x00
	legacyIDAdvanced  = 0x01
	legacyIDHistory   = 0x02
)

// legacyHelloPacket is the fixed hello request: twenty 0x74 bytes.
var legacyHelloPacket = func() []byte {
	packet := make([]byte, legacyPacketSize)
	for i := range packet {
		packet[i] = legacyHelloByte
	}
	return packet
}()

// legacyGetDataPacket is the fixed get-data request: twenty 0x75 bytes.
var legacyGetDataPacket = func() []byte {
	packet := make([]byte, legacyPacketSize)
	for i := range packet {
		packet[i] = legacyDataByte
	}
	return packet
}()

// legacyHelloResponse is a parsed hello packet from the valve.
type legacyHelloResponse struct {
	seed          byte
	majorVersion  int
	minorVersion  int
	authenticated bool
	serial        string
}

// parseLegacyHello parses a hello response. The packet starts with
// 74 74 00; the seed is at offset 11, the BCD firmware version at 5-6, the
// authenticated flag (0x80) at 7, and the BCD serial at 13-16.
func parseLegacyHello(data []byte) (legacyHelloResponse, error) {
	if len(data) < 17 {
		return legacyHelloResponse{}, fmt.Errorf("%w: hello too short (%d bytes)", ErrLegacyPacket, len(data))
	}
	if data[0] != legacyHelloByte || data[1] != legacyHelloByte || data[2] != legacyIDHello {
		return legacyHelloResponse{}, fmt.Errorf("%w: not a hello packet: %x", ErrLegacyPacket, data[:min(3, len(data))])
	}

	return legacyHelloResponse{
		seed:          data[11],
		majorVersion:  bcdToInt(data[5]),
		minorVersion:  bcdToInt(data[6]),
		authenticated: data[7] == 0x80,
		serial:        fmt.Sprintf("%02X%02X%02X%02X", data[13], data[14], data[15], data[16]),
	}, nil
}

// bcdToInt decodes a binary-coded-decimal byte the way the reference client
// does: the byte is rendered as two hex digits and read back as decimal.
func bcdToInt(b byte) int {
	return int(b>>4)*10 + int(b&0x0F)
}

// legacyPasswordCrypto implements the valve's bitwise password rotation.
// It mirrors pycsmeter's PasswordCrypto byte for byte.
type legacyPasswordCrypto struct {
	factor byte
	idx    byte
}

// init sets the crypto parameters.
func (c *legacyPasswordCrypto) init(number, factor byte) {
	c.idx = number
	c.factor = factor
}

// rotate performs one byte rotation step, mutating the factor.
func (c *legacyPasswordCrypto) rotate(index byte) byte {
	byteIndex := index
	byteCrypt := c.factor

	for range 8 {
		rotate := byteCrypt&0x80 != 0
		byteCrypt = (byteCrypt << 1) & 0xFF
		if byteIndex&0x80 != 0 {
			byteCrypt |= 0x01
		}
		byteIndex = (byteIndex << 1) & 0xFF
		if rotate {
			byteCrypt ^= c.idx
		}
	}

	c.factor = byteCrypt
	return byteCrypt
}

// buildLegacyLoginPacket generates the login request for a hello seed and
// the valve's PIN. It mirrors pycsmeter's LoginPacket.generate.
func buildLegacyLoginPacket(seed byte, pin int) []byte {
	packet := append([]byte(nil), legacyHelloPacket...)

	// PIN digits, least significant first: ones, tens, hundreds,
	// thousands. The PIN is at most four digits, so each digit stays in
	// byte range.
	digits := [4]byte{
		byte(pin % 10),          //nolint:gosec // protocol-defined narrowing
		byte((pin / 10) % 10),   //nolint:gosec // protocol-defined narrowing
		byte((pin / 100) % 10),  //nolint:gosec // protocol-defined narrowing
		byte((pin / 1000) % 10), //nolint:gosec // protocol-defined narrowing
	}

	const (
		idx     = 0x53
		random1 = 0x0D
		random2 = 0x99
	)

	crypt := legacyPasswordCrypto{}
	crypt.init(idx, random1)

	seedVal := seed ^ crypt.rotate(random2)

	packet[2] = 0x50
	packet[3] = 0x41
	packet[4] = idx
	packet[5] = random1
	packet[6] = random2
	packet[7] = crypt.rotate(seedVal) ^ digits[3]
	packet[8] = crypt.rotate(packet[7]) ^ digits[2]
	packet[9] = crypt.rotate(packet[8]) ^ digits[1]
	packet[10] = crypt.rotate(packet[9]) ^ digits[0]

	return packet
}

// legacyDashboard is a parsed dashboard packet.
type legacyDashboard struct {
	hour               int
	minute             int
	hourPM             int
	batteryADC         byte
	batteryVoltage     float64
	currentFlow        float64
	softWaterRemaining int
	treatedUsageToday  int
	peakFlowToday      float64
	waterHardness      int
	regenHour          int
}

// parseLegacyDashboard parses a dashboard packet (75 75 00 ...). Fields are
// big-endian; the battery voltage derives from the ADC reading.
func parseLegacyDashboard(data []byte) (legacyDashboard, error) {
	if len(data) < 18 {
		return legacyDashboard{}, fmt.Errorf("%w: dashboard too short (%d bytes)", ErrLegacyPacket, len(data))
	}
	if data[0] != legacyDataByte || data[1] != legacyDataByte || data[2] != legacyIDDashboard {
		return legacyDashboard{}, fmt.Errorf("%w: not a dashboard packet: %x", ErrLegacyPacket, data[:3])
	}

	hour := int(data[3])
	if data[5] == 1 && hour < 12 {
		hour += 12
	}
	regenHour := int(data[16])
	if data[17] == 1 && regenHour < 12 {
		regenHour += 12
	}

	return legacyDashboard{
		hour:               hour,
		minute:             int(data[4]),
		hourPM:             int(data[5]),
		batteryADC:         data[6],
		batteryVoltage:     float64(data[6]) * 0.08797,
		currentFlow:        float64(binary.BigEndian.Uint16(data[7:9])) / 100.0,
		softWaterRemaining: int(binary.BigEndian.Uint16(data[9:11])),
		treatedUsageToday:  int(binary.BigEndian.Uint16(data[11:13])),
		peakFlowToday:      float64(binary.BigEndian.Uint16(data[13:15])) / 100.0,
		waterHardness:      int(data[15]),
		regenHour:          regenHour,
	}, nil
}

// legacyAdvanced is a parsed advanced status packet.
type legacyAdvanced struct {
	regenDays   int
	daysToRegen int
}

// parseLegacyAdvanced parses an advanced packet (75 75 01 ...).
func parseLegacyAdvanced(data []byte) (legacyAdvanced, error) {
	if len(data) < 5 {
		return legacyAdvanced{}, fmt.Errorf("%w: advanced too short (%d bytes)", ErrLegacyPacket, len(data))
	}
	if data[0] != legacyDataByte || data[1] != legacyDataByte || data[2] != legacyIDAdvanced {
		return legacyAdvanced{}, fmt.Errorf("%w: not an advanced packet: %x", ErrLegacyPacket, data[:3])
	}
	return legacyAdvanced{regenDays: int(data[3]), daysToRegen: int(data[4])}, nil
}

// parseLegacyHistory merges the four history chunks into 62 daily gallon
// counters (each entry is tens of gallons, index 0 is yesterday).
func parseLegacyHistory(chunks [][]byte) ([]byte, error) {
	if len(chunks) != legacyHistoryChunks {
		return nil, fmt.Errorf("%w: expected %d history chunks, got %d",
			ErrLegacyPacket, legacyHistoryChunks, len(chunks))
	}

	first := chunks[0]
	if len(first) < 19 || first[0] != legacyDataByte || first[1] != legacyDataByte || first[2] != legacyIDHistory {
		return nil, fmt.Errorf("%w: invalid first history chunk: %x", ErrLegacyPacket, first[:min(3, len(first))])
	}
	if len(chunks[1]) < legacyPacketSize || len(chunks[2]) < legacyPacketSize || len(chunks[3]) < 5 {
		return nil, fmt.Errorf("%w: history chunk too short", ErrLegacyPacket)
	}

	history := make([]byte, 0, legacyHistoryDays)
	history = append(history, first[3:20]...)
	history = append(history, chunks[1][:20]...)
	history = append(history, chunks[2][:20]...)
	history = append(history, chunks[3][:5]...)

	if len(history) != legacyHistoryDays {
		return nil, fmt.Errorf("%w: history is %d bytes, want %d", ErrLegacyPacket, len(history), legacyHistoryDays)
	}
	return history, nil
}
