package decoder

// crc16Seed is the default CRC-16 seed used by the Chandler Systems packet
// framing (reflected CCITT, polynomial 0x1021).
const crc16Seed = 0xFFFF

// ComputeCRC16 computes the CRC-16 used by the Chandler Systems packet
// transport over the given data with the default seed.
func ComputeCRC16(data []byte) uint16 {
	return computeCRC16(data, crc16Seed)
}

// computeCRC16 computes the reflected CCITT CRC-16 (poly 0x1021) over data,
// seeded with the given value. This mirrors CsCrc16::Compute byte for byte:
// no reflection table, no final XOR.
func computeCRC16(data []byte, seed uint16) uint16 {
	crc := seed
	for _, b := range data {
		crc = (crc >> 8) | (crc << 8)
		crc ^= uint16(b)
		crc ^= (crc & 0xFF) >> 4
		crc ^= crc << 12
		crc ^= (crc & 0xFF) << 5
	}
	return crc
}
