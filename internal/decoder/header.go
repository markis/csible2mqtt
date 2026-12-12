package decoder

// header is the first byte of every Chandler Systems packet frame. The bits
// classify the frame as a status frame (ACK/NAK, keep-alive, timeout) or a
// data frame (first/last chunk markers).
type header uint8

// Header bit values, mirroring CsBlePacketTransportHeader.
const (
	headerNop           header = 0x00
	headerTimeoutType   header = 0x01 // bit0: type of timeout response
	headerTimeout       header = 0x02 // bit1: timeout response
	headerAckNakType    header = 0x04 // bit2: ACK (set) vs NAK (clear)
	headerAckNak        header = 0x08 // bit3: ACK/NAK response
	headerKeepAliveType header = 0x10 // bit4: Polo (set) vs Marco (clear)
	headerKeepAlive     header = 0x20 // bit5: keep-alive
	headerLastPacket    header = 0x40 // bit6
	headerFirstPacket   header = 0x80 // bit7
	// headerSinglePacket marks a single-chunk data packet.
	headerSinglePacket = headerFirstPacket | headerLastPacket // 0xC0
	// headerIDPacket is the raw ID packet byte that initiates device init.
	headerIDPacket = headerTimeout | headerAckNak | headerKeepAlive | headerSinglePacket // 0xEA
	// headerACK acknowledges an accepted data chunk.
	headerACK = headerSinglePacket | headerAckNak | headerAckNakType // 0xCC
	// headerNAK rejects a chunk with a bad CRC.
	headerNAK = headerSinglePacket | headerAckNak // 0xC8
	// headerMarco is the device's keep-alive probe.
	headerMarco = headerSinglePacket | headerKeepAlive // 0xE0
	// headerPolo answers the device's keep-alive probe.
	headerPolo = headerSinglePacket | headerKeepAlive | headerKeepAliveType // 0xF0
	// headerTimeoutQuery is the device asking whether the link is still up.
	headerTimeoutQuery = headerSinglePacket | headerTimeout // 0xC2
	// headerTimeoutAck answers the device's timeout query.
	headerTimeoutAck = headerSinglePacket | headerTimeout | headerTimeoutType // 0xC3
	// headerDisconnect is the raw ASCII disconnect request.
	headerDisconnect header = 'R'
)

// isNoop reports whether the header is a no-op.
func (h header) isNoop() bool {
	return h == headerNop
}

// isIDPacket reports whether the header is the ID packet byte.
func (h header) isIDPacket() bool {
	return h == headerIDPacket
}

// isFirstPacket reports whether the first-chunk marker is set.
func (h header) isFirstPacket() bool {
	return h&headerFirstPacket != 0
}

// isLastPacket reports whether the last-chunk marker is set.
func (h header) isLastPacket() bool {
	return h&headerLastPacket != 0
}

// isSinglePacket reports whether both chunk markers are set.
func (h header) isSinglePacket() bool {
	return h&headerSinglePacket == headerSinglePacket
}

// isStatus reports whether any status bit (keep-alive, ACK/NAK, timeout) is
// set. Status frames are single-byte header-only frames.
func (h header) isStatus() bool {
	return h&(headerKeepAlive|headerAckNak|headerTimeout) != 0
}

// isKeepAlive reports whether the keep-alive bit is set.
func (h header) isKeepAlive() bool {
	return h&headerKeepAlive != 0
}

// isKeepAlivePolo reports whether the frame is a Polo keep-alive.
func (h header) isKeepAlivePolo() bool {
	return h.isKeepAlive() && h&headerKeepAliveType != 0
}

// isKeepAliveMarco reports whether the frame is a Marco keep-alive probe.
func (h header) isKeepAliveMarco() bool {
	return h.isKeepAlive() && !h.isKeepAlivePolo()
}

// isAckNak reports whether the ACK/NAK bit is set.
func (h header) isAckNak() bool {
	return h&headerAckNak != 0
}

// isAck reports whether the frame is an ACK.
func (h header) isAck() bool {
	return h.isAckNak() && h&headerAckNakType != 0
}

// isNak reports whether the frame is a NAK.
func (h header) isNak() bool {
	return h.isAckNak() && !h.isAck()
}

// isTimeout reports whether the timeout bit is set.
func (h header) isTimeout() bool {
	return h&headerTimeout != 0
}

// isTimeoutAck reports whether the frame is a timeout acknowledgment.
func (h header) isTimeoutAck() bool {
	return h.isTimeout() && h&headerTimeoutType != 0
}

// isTimeoutQuery reports whether the frame is a timeout query.
func (h header) isTimeoutQuery() bool {
	return h.isTimeout() && !h.isTimeoutAck()
}
