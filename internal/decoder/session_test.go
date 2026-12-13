package decoder

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"csible2mqtt/internal/ble"
)

// Test constants shared across session tests.
const (
	testDeviceAddr       = "AA:BB:CC:DD:EE:FF"
	testDeviceTypeString = "Metered Softener"
	testFirmwareString   = "6.11"
)

// sessionHarness wires a fake device to a session and collects emissions.
type sessionHarness struct {
	device *fakeDevice
	done   chan error

	mu      sync.Mutex
	emitted []map[string]any
}

// record collects one emission from the session goroutine.
func (h *sessionHarness) record(snapshot map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.emitted = append(h.emitted, snapshot)
}

// emissionCount returns the number of collected emissions.
func (h *sessionHarness) emissionCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.emitted)
}

// lastEmission returns the most recently collected snapshot, or nil.
func (h *sessionHarness) lastEmission() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.emitted) == 0 {
		return nil
	}
	return h.emitted[len(h.emitted)-1]
}

// startSession runs a session against a fake device in a background
// goroutine and returns a harness for driving notifications.
func startSession(t *testing.T, forceUpdate bool) *sessionHarness {
	t.Helper()

	device := &fakeDevice{}
	harness := &sessionHarness{device: device, done: make(chan error, 1)}

	go func() {
		harness.done <- runSession(
			context.Background(),
			device,
			testDeviceAddr,
			testConfig(testDeviceAddr).BLE,
			[]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF, 0x01, 0x23, 0x45, 0x67, 0x89, 0xAB, 0xCD, 0xEF, 0x01},
			forceUpdate,
			slog.New(slog.DiscardHandler),
			func(snapshot map[string]any, _ map[string]any) {
				harness.record(snapshot)
			},
		)
	}()

	// Wait for the subscription and the initial ID packet write.
	waitFor(t, func() bool {
		writes := device.writesSnapshot()
		return len(writes) > 0 && writes[0][0] == byte(headerIDPacket)
	})
	return harness
}

// waitFor polls a condition with a bounded deadline.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("Timed out waiting for condition")
}

// waitForWrites polls until the recorded writes contain the given sequence.
func waitForWrites(t *testing.T, device *fakeDevice, count int) [][]byte {
	t.Helper()
	waitFor(t, func() bool {
		return len(device.writesSnapshot()) >= count
	})
	return device.writesSnapshot()
}

// TestSessionHandshakeAndStreaming verifies the full session flow:
// ID packet -> ACK+token auth -> authenticated state -> data dump -> emission.
func TestSessionHandshakeAndStreaming(t *testing.T) {
	harness := startSession(t, false)
	device := harness.device

	// The device answers the ID packet with a framed JSON payload.
	device.notify(buildPacketChunk([]byte(`{"ak":1}`), true, true))

	// After the response, the session ACKs the data frame and then queues
	// the raw ACK byte followed by the 17-byte token.
	writes := waitForWrites(t, device, 4)
	if got := writes[1]; len(got) != 1 || got[0] != byte(headerACK) {
		t.Errorf("Expected frame ACK write, got %x", got)
	}
	if got := writes[2]; len(got) != 1 || got[0] != byte(headerACK) {
		t.Errorf("Expected raw auth ACK byte write, got %x", got)
	}
	if len(writes[3]) != 17 {
		t.Errorf("Expected 17-byte token write, got %d bytes", len(writes[3]))
	}

	// The device accepts authentication and starts streaming data. The
	// firmware version arrives before the salt value that scales by it.
	device.notify(buildPacketChunk(
		[]byte(`{"as":2,"gef":611,"dbl":9000,"dbtr":2500,"dtg":10000,"gpf":125,"gra":0,"grs":0,"gedt":1}`), true, true))
	// ... and completes the data dump.
	device.notify(buildPacketChunk([]byte(`{"gdfs":1}`), true, true))

	waitFor(t, func() bool { return harness.emissionCount() > 0 })

	if harness.emissionCount() == 0 {
		t.Fatal("Expected a state emission after the data dump")
	}
	snapshot := harness.lastEmission()
	verifySnapshotValues(t, snapshot)

	// The session must have ACKed the data frames: 1 auth ACK + frame ACKs.
	writes = device.writesSnapshot()
	ackCount := countSingleByteWrites(writes, byte(headerACK))
	if ackCount < 4 {
		t.Errorf("Expected at least 4 ACK writes, got %d", ackCount)
	}

	// Identical repeated state must not re-emit (dedup).
	emittedBefore := harness.emissionCount()
	device.notify(buildPacketChunk([]byte(`{"gdfs":1}`), true, true))
	time.Sleep(100 * time.Millisecond)
	if harness.emissionCount() != emittedBefore {
		t.Error("Unchanged state should not re-emit")
	}
}

// verifySnapshotValues asserts the entity values decoded from the streamed
// data frame.
func verifySnapshotValues(t *testing.T, snapshot map[string]any) {
	t.Helper()

	if got := snapshot["battery_voltage"]; got != 9.0 {
		t.Errorf("battery_voltage = %v, want 9.0", got)
	}
	if got := snapshot["salt_remaining"]; got != uint32(250) {
		t.Errorf("salt_remaining = %v, want 250", got)
	}
	if got := snapshot["device_type"]; got != testDeviceTypeString {
		t.Errorf("device_type = %v, want %s", got, testDeviceTypeString)
	}
	if got := snapshot["firmware_version"]; got != testFirmwareString {
		t.Errorf("firmware_version = %v, want %s", got, testFirmwareString)
	}
}

// countSingleByteWrites counts writes consisting of exactly one byte value.
func countSingleByteWrites(writes [][]byte, value byte) int {
	count := 0
	for _, w := range writes {
		if len(w) == 1 && w[0] == value {
			count++
		}
	}
	return count
}

// TestSessionKeepAlive verifies Marco is answered with Polo and timeout
// queries are answered.
func TestSessionKeepAlive(t *testing.T) {
	harness := startSession(t, false)
	device := harness.device

	before := len(device.writesSnapshot())
	device.notify([]byte{byte(headerMarco)})
	device.notify([]byte{byte(headerTimeoutQuery)})

	writes := waitForWrites(t, device, before+2)
	foundPolo, foundTimeoutAck := false, false
	for _, w := range writes[before:] {
		if len(w) == 1 && w[0] == byte(headerPolo) {
			foundPolo = true
		}
		if len(w) == 1 && w[0] == byte(headerTimeoutAck) {
			foundTimeoutAck = true
		}
	}
	if !foundPolo {
		t.Error("Expected a Polo response to Marco")
	}
	if !foundTimeoutAck {
		t.Error("Expected a timeout ACK response to timeout query")
	}
}

// TestSessionCrcErrorNAKs verifies a corrupt frame is NAKed.
func TestSessionCrcErrorNAKs(t *testing.T) {
	harness := startSession(t, false)
	device := harness.device

	before := len(device.writesSnapshot())
	corrupt := buildPacketChunk([]byte(`{"gve":0}`), true, true)
	corrupt[len(corrupt)-1] ^= 0xFF
	device.notify(corrupt)

	writes := waitForWrites(t, device, before+1)
	if got := writes[before]; len(got) != 1 || got[0] != byte(headerNAK) {
		t.Errorf("Expected NAK response to CRC error, got %x", got)
	}
}

// TestDecoderEndToEnd drives the decoder against a scripted device source
// and verifies message delivery and reported-state tracking.
// verifyMessageRSSI asserts the RSSI from the advertisement flows through to
// the message, its state snapshot, and its attributes.
func verifyMessageRSSI(t *testing.T, msg *Message, want int16) {
	t.Helper()

	if msg.RSSI != want {
		t.Errorf("Message.RSSI = %d, want %d", msg.RSSI, want)
	}
	if got := msg.State["rssi"]; got != want {
		t.Errorf("state rssi = %v, want %d", got, want)
	}
	if got := msg.Attributes["rssi"]; got != want {
		t.Errorf("attributes rssi = %v, want %d", got, want)
	}
}

func TestDecoderEndToEnd(t *testing.T) {
	source := newFakeDeviceSource()
	cfg := testConfig(testDeviceAddr)
	logger := slog.New(slog.DiscardHandler)

	decoder := NewDecoder(cfg, source, logger)

	acquired := make(chan struct{}, 4)
	decoder.SetOnDeviceAcquired(func() { acquired <- struct{}{} })

	ctx := t.Context()

	if err := decoder.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Advertise the device, repeating like a real peripheral until the
	// decoder connects.
	adv := ble.Advertisement{Address: testDeviceAddr, Name: "C2_01", RSSI: -67}
	go func() {
		for {
			source.advertise(adv)
			if source.device(testDeviceAddr) != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	// Wait for the connection and ID packet.
	device := source.device(testDeviceAddr)
	if device == nil {
		waitFor(t, func() bool { return source.device(testDeviceAddr) != nil })
		device = source.device(testDeviceAddr)
	}
	waitForWrites(t, device, 1)

	// Run the auth and data dump. The firmware version must arrive before
	// the salt value that scales by it.
	device.notify(buildPacketChunk([]byte(`{"ak":1}`), true, true))
	waitForWrites(t, device, 4)
	device.notify(buildPacketChunk([]byte(`{"as":2,"gef":611,"dbtr":2500,"gdfs":1}`), true, true))

	// The decoded message must arrive on the msg channel.
	msgChan, _, _ := decoder.Channels()
	var msg *Message
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for msg == nil {
		select {
		case <-deadline.C:
			t.Fatal("Timed out waiting for decoded message")
		case m := <-msgChan:
			msg = m
		}
	}

	if msg.DeviceID != testDeviceAddr {
		t.Errorf("DeviceID = %q, want %s", msg.DeviceID, testDeviceAddr)
	}
	if msg.Config.Name != "Test Softener" {
		t.Errorf("Config.Name = %q, want Test Softener", msg.Config.Name)
	}
	if got := msg.State["salt_remaining"]; got != uint32(250) {
		t.Errorf("salt_remaining = %v, want 250", got)
	}
	if msg.Attributes["address"] != testDeviceAddr {
		t.Errorf("attributes address = %v, want %s", msg.Attributes["address"], testDeviceAddr)
	}
	verifyMessageRSSI(t, msg, -67)

	if !decoder.AllDevicesReported() {
		t.Error("AllDevicesReported should be true after the first message")
	}

	decoder.ResetReportedStatus()
	if decoder.AllDevicesReported() {
		t.Error("AllDevicesReported should be false after reset")
	}

	if err := decoder.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

// TestDecoderAutoAddress verifies a device configured without an address
// connects to the first advertised CSI device.
func TestDecoderAutoAddress(t *testing.T) {
	source := newFakeDeviceSource()
	cfg := testConfig("")
	cfg.Devices[0].Name = "Auto Softener"
	logger := slog.New(slog.DiscardHandler)

	decoder := NewDecoder(cfg, source, logger)
	ctx := t.Context()

	if err := decoder.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Advertise repeatedly like a real peripheral.
	go func() {
		for {
			source.advertise(ble.Advertisement{Address: "11:22:33:44:55:66", Name: "C2_02", RSSI: -60})
			if source.device("11:22:33:44:55:66") != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	waitFor(t, func() bool { return source.device("11:22:33:44:55:66") != nil })

	device := source.device("11:22:33:44:55:66")
	waitForWrites(t, device, 1)

	if err := decoder.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

// TestParseAuthToken verifies token parsing.
func TestParseAuthToken(t *testing.T) {
	valid := strings.Repeat("AB", 17)
	token, err := parseAuthToken(valid)
	if err != nil {
		t.Fatalf("parseAuthToken failed: %v", err)
	}
	if len(token) != 17 {
		t.Errorf("Token length = %d, want 17", len(token))
	}

	if _, err := parseAuthToken(""); err == nil {
		t.Error("Expected error for empty token")
	}
	if _, err := parseAuthToken("1234"); err == nil {
		t.Error("Expected error for short token")
	}
	if _, err := parseAuthToken(strings.Repeat("ZZ", 17)); err == nil {
		t.Error("Expected error for non-hex token")
	}
}

// TestNextReconnectDelay verifies the backoff ladder.
func TestNextReconnectDelay(t *testing.T) {
	const maxDelay = 5 * time.Second
	if got := nextReconnectDelay(0, maxDelay); got != reconnectDelayStart {
		t.Errorf("First delay = %v, want %v", got, reconnectDelayStart)
	}
	if got := nextReconnectDelay(reconnectDelayStart, maxDelay); got != time.Second {
		t.Errorf("Second delay = %v, want 1s", got)
	}
	if got := nextReconnectDelay(4*time.Second, maxDelay); got != maxDelay {
		t.Errorf("Capped delay = %v, want %v", got, maxDelay)
	}
	if got := nextReconnectDelay(maxDelay, 0); got != maxDelay {
		t.Errorf("Zero cap should fall back to the default max, got %v", got)
	}
}

// TestSessionBackoffDelay verifies that clean poll cycles settle before
// reconnecting and failed sessions use the backoff ladder.
func TestSessionBackoffDelay(t *testing.T) {
	// errTestWrite is a static error reused from the queue tests.
	sessionErr := errTestWrite

	if got := sessionBackoffDelay(nil, 0, 5*time.Second); got != sessionSettleDelay {
		t.Errorf("Clean session delay = %v, want %v", got, sessionSettleDelay)
	}
	// The settle delay replaces a grown ladder, so failed histories do not
	// linger after a clean cycle.
	if got := sessionBackoffDelay(nil, 5*time.Second, 5*time.Second); got != sessionSettleDelay {
		t.Errorf("Clean session delay after failures = %v, want %v", got, sessionSettleDelay)
	}
	if got := sessionBackoffDelay(sessionErr, 0, 5*time.Second); got != reconnectDelayStart {
		t.Errorf("Failed session delay = %v, want %v", got, reconnectDelayStart)
	}
}
