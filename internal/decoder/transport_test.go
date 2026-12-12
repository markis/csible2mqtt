package decoder

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

// crc16CCITTFalse is an independent bit-by-bit implementation of
// CRC-16/CCITT-FALSE (poly 0x1021, init 0xFFFF, no reflection, no final
// XOR). It cross-checks the byte-swapped implementation translated from
// CsCrc16: the catalog check value for "123456789" is 0x29B1.
func crc16CCITTFalse(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func TestComputeCRC16CheckValue(t *testing.T) {
	// CRC-16/CCITT-FALSE check value for "123456789".
	const expected = 0x29B1
	if got := ComputeCRC16([]byte("123456789")); got != expected {
		t.Errorf("ComputeCRC16(\"123456789\") = 0x%04X, want 0x%04X", got, expected)
	}
}

func TestComputeCRC16MatchesCCITTFalse(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 100 {
		data := make([]byte, rng.Intn(64)+1)
		for i := range data {
			data[i] = byte(rng.Intn(256))
		}
		want := crc16CCITTFalse(data)
		if got := ComputeCRC16(data); got != want {
			t.Fatalf("CRC mismatch on %x: got 0x%04X, want 0x%04X", data, got, want)
		}
	}
}

func TestBuildPacketChunkRoundTrip(t *testing.T) {
	payload := []byte(`{"grs":1}`)

	packet := buildPacketChunk(payload, true, true)
	if len(packet) != overhead+len(payload) {
		t.Fatalf("Expected frame length %d, got %d", overhead+len(payload), len(packet))
	}
	if packet[0] != byte(headerSinglePacket) {
		t.Errorf("Expected single-packet header 0xC0, got 0x%02X", packet[0])
	}

	// The trailing little-endian CRC must validate.
	crc := binary.LittleEndian.Uint16(packet[len(packet)-crcSize:])
	if crc != ComputeCRC16(packet[:len(packet)-crcSize]) {
		t.Error("Frame CRC does not match its contents")
	}

	// The transport must accept the frame and decode the payload.
	transport := newTransport()
	ev := transport.processFrame(packet)
	if ev.kind != eventPayload {
		t.Fatalf("Expected eventPayload, got %d", ev.kind)
	}
	if !bytes.Equal(ev.payload, payload) {
		t.Errorf("Payload round trip failed: got %q, want %q", ev.payload, payload)
	}
	if !ev.ack {
		t.Error("Accepted data chunk must request an ACK")
	}
}

func TestTransportSingleChunkJSONDecode(t *testing.T) {
	payload := []byte(`{"grs":1,"gve":0}`)
	packet := buildPacketChunk(payload, true, true)

	transport := newTransport()
	ev := transport.processFrame(packet)
	if ev.kind != eventPayload {
		t.Fatalf("Expected eventPayload, got %d", ev.kind)
	}
	if len(ev.changes) != 2 {
		t.Fatalf("Expected 2 changes, got %d", len(ev.changes))
	}
}

func TestTransportMultiChunkReassembly(t *testing.T) {
	// A payload larger than one chunk: reassemble first/middle/last.
	payload := []byte(`{"gesa":123,"gesb":456,"gef":611,"gedt":1,"dwh":25}`)
	chunks := buildDataPackets(payload, 8)
	if len(chunks) < 3 {
		t.Fatalf("Expected at least 3 chunks, got %d", len(chunks))
	}

	transport := newTransport()
	var ev event
	for i, chunk := range chunks {
		ev = transport.processFrame(chunk)
		if i < len(chunks)-1 {
			if ev.kind != eventNone {
				t.Errorf("Chunk %d: expected eventNone, got %d", i, ev.kind)
			}
		}
	}

	if ev.kind != eventPayload {
		t.Fatalf("Expected eventPayload after last chunk, got %d", ev.kind)
	}
	if !bytes.Equal(ev.payload, payload) {
		t.Errorf("Reassembled payload = %q, want %q", ev.payload, payload)
	}
}

func TestTransportCrcError(t *testing.T) {
	packet := buildPacketChunk([]byte(`{"gve":0}`), true, true)
	packet[len(packet)-1] ^= 0xFF // Corrupt the CRC.

	transport := newTransport()
	ev := transport.processFrame(packet)
	if ev.kind != eventCrcError {
		t.Fatalf("Expected eventCrcError, got %d", ev.kind)
	}
}

func TestTransportStatusFrames(t *testing.T) {
	tests := []struct {
		frame []byte
		kind  eventKind
	}{
		{[]byte{byte(headerACK)}, eventAck},
		{[]byte{byte(headerNAK)}, eventNak},
		{[]byte{byte(headerMarco)}, eventKeepAlive},
		{[]byte{byte(headerPolo)}, eventKeepAlive},
		{[]byte{byte(headerTimeoutQuery)}, eventTimeoutQuery},
		{[]byte{byte(headerTimeoutAck)}, eventTimeoutAck},
	}

	transport := newTransport()
	for _, test := range tests {
		ev := transport.processFrame(test.frame)
		if ev.kind != test.kind {
			t.Errorf("processFrame(%02X) kind = %d, want %d", test.frame[0], ev.kind, test.kind)
		}
	}
}

func TestTransportProtocolError(t *testing.T) {
	transport := newTransport()

	// A single-byte no-op is a protocol error in the reference transport.
	if ev := transport.processFrame([]byte{0x00}); ev.kind != eventProtocolError {
		t.Errorf("Expected protocol error for no-op byte, got %d", ev.kind)
	}

	// A middle chunk with no reassembly in progress is a protocol error.
	orphan := buildPacketChunk([]byte{1, 2, 3}, false, false)
	if ev := transport.processFrame(orphan); ev.kind != eventProtocolError {
		t.Errorf("Expected protocol error for orphan chunk, got %d", ev.kind)
	}

	// Invalid JSON payloads are protocol errors.
	packet := buildPacketChunk([]byte("not-json"), true, true)
	if ev := transport.processFrame(packet); ev.kind != eventProtocolError {
		t.Errorf("Expected protocol error for invalid JSON, got %d", ev.kind)
	}
}

func TestTransportReassemblyResetsOnNewFirstChunk(t *testing.T) {
	transport := newTransport()

	// Start a multi-chunk payload.
	transport.processFrame(buildPacketChunk([]byte(`{"a":"AAAA`), true, false))
	// A new first chunk resets the buffer.
	transport.processFrame(buildPacketChunk([]byte(`{"b":"BBBB`), true, false))
	ev := transport.processFrame(buildPacketChunk([]byte(`CCCC"}`), false, true))

	if ev.kind != eventPayload {
		t.Fatalf("Expected eventPayload, got %d", ev.kind)
	}
	if string(ev.payload) != `{"b":"BBBBCCCC"}` {
		t.Errorf("Reassembled payload = %q, want %q", ev.payload, `{"b":"BBBBCCCC"}`)
	}
}
