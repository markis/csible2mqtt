package decoder

import "encoding/binary"

// Frame overhead: one header byte plus a little-endian uint16 CRC.
const (
	headerSize = 1
	crcSize    = 2
	overhead   = headerSize + crcSize
)

// eventKind classifies an inbound frame event.
type eventKind int

// Inbound frame event kinds.
const (
	eventNone eventKind = iota
	// eventAck acknowledges the current outbound queue entry chunk.
	eventAck
	// eventNak rejects the current outbound queue entry chunk.
	eventNak
	// eventKeepAlive is a Marco/Polo keep-alive frame.
	eventKeepAlive
	// eventTimeoutAck acknowledges a timeout query response.
	eventTimeoutAck
	// eventTimeoutQuery asks whether the link is still up.
	eventTimeoutQuery
	// eventPayload is a complete reassembled data payload. Its JSON changes
	// have been decoded and are available in the event.
	eventPayload
	// eventCrcError marks a data frame whose CRC failed validation.
	eventCrcError
	// eventProtocolError marks a frame that could not be classified.
	eventProtocolError
)

// event is the result of processing an inbound frame. The session loop acts
// on events (writing ACK/keep-alive responses, applying changes, advancing
// the TX queue).
type event struct {
	kind eventKind
	// hdr is the frame's header byte.
	hdr header
	// payload is the reassembled payload for eventPayload.
	payload []byte
	// changes holds the decoded JSON changes for eventPayload.
	changes []change
	// ack reports that the frame was an accepted data chunk that must be
	// acknowledged with an ACK frame, regardless of whether it completed a
	// payload.
	ack bool
}

// transport implements the Chandler Systems packet framing: inbound frame
// classification, multi-chunk reassembly, CRC validation, and outbound
// packet construction. It mirrors CsBlePacketTransport.
type transport struct {
	reassembling bool
	buffer       []byte
}

// newTransport returns a transport in a clean state.
func newTransport() *transport {
	return &transport{}
}

// reset clears the reassembly state.
func (t *transport) reset() {
	t.reassembling = false
	t.buffer = t.buffer[:0]
}

// processFrame classifies a raw notification frame and returns the event the
// session must act on. It mirrors CsBlePacketTransport::ProcessPayload,
// including the status/data classification rules.
func (t *transport) processFrame(data []byte) event {
	if len(data) == 0 {
		return event{kind: eventNone}
	}

	if ev, ok := t.tryHandleStatusPacket(data); ok {
		return ev
	}

	if ev, ok := t.tryHandleDataPacket(data); ok {
		if ev.kind == eventPayload {
			// Decode the reassembled payload as JSON. A payload that is not
			// a JSON object is a protocol error.
			changes, err := decodePayload(ev.payload)
			if err != nil {
				return event{kind: eventProtocolError, hdr: ev.hdr}
			}
			ev.changes = changes
		}
		return ev
	}

	return event{kind: eventProtocolError, hdr: header(data[0])}
}

// tryHandleStatusPacket classifies single-byte status frames. It reports
// false when the frame is not a status frame so data handling can proceed.
func (t *transport) tryHandleStatusPacket(data []byte) (event, bool) {
	if len(data) != headerSize {
		return event{}, false
	}

	hdr := header(data[0])
	if hdr.isNoop() || !hdr.isStatus() {
		return event{}, false
	}

	ev := event{hdr: hdr}

	switch {
	case hdr.isAck():
		ev.kind = eventAck
	case hdr.isNak():
		ev.kind = eventNak
	case hdr.isKeepAlive():
		ev.kind = eventKeepAlive
	case hdr.isTimeoutAck():
		ev.kind = eventTimeoutAck
	case hdr.isTimeoutQuery():
		ev.kind = eventTimeoutQuery
	default:
		ev.kind = eventProtocolError
	}

	return ev, true
}

// tryHandleDataPacket classifies multi-byte data frames, validates their
// CRC, and drives chunk reassembly. It reports false when the frame is
// neither a status nor a valid data frame candidate.
func (t *transport) tryHandleDataPacket(data []byte) (event, bool) {
	if len(data) < overhead {
		return event{}, false
	}

	hdr := header(data[0])
	if hdr.isStatus() || hdr.isIDPacket() {
		return event{}, false
	}

	if !validateFrameCRC(data) {
		return event{kind: eventCrcError, hdr: hdr}, true
	}

	payload := data[headerSize : len(data)-crcSize]

	switch {
	case hdr.isSinglePacket():
		return event{kind: eventPayload, hdr: hdr, payload: append([]byte(nil), payload...), ack: true}, true

	case hdr.isFirstPacket():
		t.reset()
		t.reassembling = true
		t.buffer = append(t.buffer, payload...)

		if hdr.isLastPacket() {
			complete := append([]byte(nil), t.buffer...)
			t.reset()
			return event{kind: eventPayload, hdr: hdr, payload: complete, ack: true}, true
		}
		return event{kind: eventNone, hdr: hdr, ack: true}, true

	default:
		// Middle or last chunk without a first chunk seen: protocol error.
		if !t.reassembling {
			return event{kind: eventProtocolError, hdr: hdr}, true
		}

		t.buffer = append(t.buffer, payload...)

		if hdr.isLastPacket() {
			complete := append([]byte(nil), t.buffer...)
			t.reset()
			return event{kind: eventPayload, hdr: hdr, payload: complete, ack: true}, true
		}
		return event{kind: eventNone, hdr: hdr, ack: true}, true
	}
}

// validateFrameCRC checks the trailing little-endian CRC-16 of a data frame.
func validateFrameCRC(data []byte) bool {
	if len(data) < overhead {
		return false
	}
	expected := binary.LittleEndian.Uint16(data[len(data)-crcSize:])
	return expected == ComputeCRC16(data[:len(data)-crcSize])
}

// buildPacketChunk frames a payload chunk with the given position markers
// and a trailing little-endian CRC-16 computed over header plus payload.
func buildPacketChunk(payload []byte, isFirst, isLast bool) []byte {
	var hdr header
	if isFirst {
		hdr |= headerFirstPacket
	}
	if isLast {
		hdr |= headerLastPacket
	}

	packet := make([]byte, 0, overhead+len(payload))
	packet = append(packet, byte(hdr))
	packet = append(packet, payload...)

	crc := ComputeCRC16(packet)
	packet = binary.LittleEndian.AppendUint16(packet, crc)
	return packet
}

// buildDataPackets splits a payload into framed chunks that each fit within
// maxChunk payload bytes.
func buildDataPackets(payload []byte, maxChunk int) [][]byte {
	if len(payload) == 0 || maxChunk <= 0 {
		return nil
	}

	var packets [][]byte
	for offset := 0; offset < len(payload); {
		remaining := len(payload) - offset
		chunkLen := min(maxChunk, remaining)
		isFirst := offset == 0
		isLast := offset+chunkLen >= len(payload)

		packets = append(packets, buildPacketChunk(payload[offset:offset+chunkLen], isFirst, isLast))
		offset += chunkLen
	}
	return packets
}

// buildAckPacket returns the single-byte ACK frame.
func buildAckPacket() []byte { return []byte{byte(headerACK)} }

// buildNakPacket returns the single-byte NAK frame.
func buildNakPacket() []byte { return []byte{byte(headerNAK)} }

// buildPoloPacket returns the single-byte Polo keep-alive frame.
func buildPoloPacket() []byte { return []byte{byte(headerPolo)} }

// buildTimeoutAckPacket returns the single-byte timeout acknowledgment frame.
func buildTimeoutAckPacket() []byte { return []byte{byte(headerTimeoutAck)} }
