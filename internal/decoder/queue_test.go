package decoder

import (
	"errors"
	"testing"
	"time"
)

// errTestWrite is a static injected write failure.
var errTestWrite = errors.New("write failed")

// recordingWriter captures queue writes and can inject failures.
type recordingWriter struct {
	writes [][]byte
	fail   bool
}

func (w *recordingWriter) write(data []byte) error {
	if w.fail {
		return errTestWrite
	}
	w.writes = append(w.writes, append([]byte(nil), data...))
	return nil
}

func TestQueueRawImmediateWrites(t *testing.T) {
	writer := &recordingWriter{}
	q := newQueue(writer.write)

	if _, err := q.enqueueRaw([]byte{0xCC}, completionImmediate); err != nil {
		t.Fatalf("enqueueRaw failed: %v", err)
	}
	if _, err := q.enqueueRaw([]byte{1, 2, 3}, completionImmediate); err != nil {
		t.Fatalf("enqueueRaw failed: %v", err)
	}

	if len(writer.writes) != 2 {
		t.Fatalf("Expected 2 immediate writes, got %d", len(writer.writes))
	}
	if writer.writes[0][0] != 0xCC {
		t.Errorf("First write = %x, want cc", writer.writes[0])
	}
	if q.busy() {
		t.Error("Queue should be idle after immediate entries complete")
	}
}

func TestQueueResponseCompletion(t *testing.T) {
	writer := &recordingWriter{}
	q := newQueue(writer.write)

	// The ID packet awaits a data payload response.
	timeout, err := q.enqueueRaw([]byte{byte(headerIDPacket)}, completionResponse)
	if err != nil {
		t.Fatalf("enqueueRaw failed: %v", err)
	}
	if timeout != time.Duration(responseTimeoutMs)*time.Millisecond {
		t.Errorf("Expected response timeout, got %v", timeout)
	}

	// An ACK does not complete a response entry.
	if _, err := q.handleAck(); err != nil {
		t.Fatalf("handleAck failed: %v", err)
	}
	if !q.busy() {
		t.Error("Response entry must remain active after ACK")
	}

	// A payload completes it.
	if _, err := q.handlePayload(); err != nil {
		t.Fatalf("handlePayload failed: %v", err)
	}
	if q.busy() {
		t.Error("Queue should be idle after response completes")
	}
}

func TestQueueAckCompletionAdvancesChunks(t *testing.T) {
	writer := &recordingWriter{}
	q := newQueue(writer.write)

	payload := []byte(`{"grn":1}`)
	chunks := buildDataPackets(payload, 4) // force multiple chunks
	if len(chunks) < 2 {
		t.Fatalf("Expected multiple chunks, got %d", len(chunks))
	}

	if _, err := q.enqueueData(payload, 4, completionAck); err != nil {
		t.Fatalf("enqueueData failed: %v", err)
	}

	// Only the first chunk is written before the first ACK.
	if len(writer.writes) != 1 {
		t.Fatalf("Expected 1 write before ACK, got %d", len(writer.writes))
	}

	// ACK every chunk; the queue should advance and complete.
	for range chunks {
		if _, err := q.handleAck(); err != nil {
			t.Fatalf("handleAck failed: %v", err)
		}
	}

	if q.busy() {
		t.Error("Queue should be idle after all chunks are ACKed")
	}
	if len(writer.writes) != len(chunks) {
		t.Errorf("Expected %d writes, got %d", len(chunks), len(writer.writes))
	}
}

func TestQueueNakRetries(t *testing.T) {
	writer := &recordingWriter{}
	q := newQueue(writer.write)

	if _, err := q.enqueueRaw([]byte{byte(headerIDPacket)}, completionAck); err != nil {
		t.Fatalf("enqueueRaw failed: %v", err)
	}

	// NAK retries the same chunk up to the retry limit.
	for i := range maxQueueRetries {
		if _, err := q.handleNak(); err != nil {
			t.Fatalf("handleNak %d failed: %v", i+1, err)
		}
		if len(writer.writes) != i+2 {
			t.Errorf("Expected %d writes after NAK %d, got %d", i+2, i+1, len(writer.writes))
		}
	}

	// The next NAK fails the entry terminally.
	if _, err := q.handleNak(); !errors.Is(err, errQueueEntryFailed) {
		t.Errorf("Expected errQueueEntryFailed after %d retries, got %v", maxQueueRetries, err)
	}
	if q.busy() {
		t.Error("Queue should drop the failed entry")
	}
}

func TestQueueTimeoutRetries(t *testing.T) {
	writer := &recordingWriter{}
	q := newQueue(writer.write)

	if _, err := q.enqueueRaw([]byte{byte(headerIDPacket)}, completionAck); err != nil {
		t.Fatalf("enqueueRaw failed: %v", err)
	}

	for range maxQueueRetries {
		if _, err := q.handleTimeout(); err != nil {
			t.Fatalf("handleTimeout failed: %v", err)
		}
	}

	if _, err := q.handleTimeout(); !errors.Is(err, errQueueEntryFailed) {
		t.Errorf("Expected errQueueEntryFailed after retry limit, got %v", err)
	}
}

func TestQueueWriteFailure(t *testing.T) {
	writer := &recordingWriter{fail: true}
	q := newQueue(writer.write)

	if _, err := q.enqueueRaw([]byte{0xEA}, completionImmediate); !errors.Is(err, errQueueEntryFailed) {
		t.Errorf("Expected errQueueEntryFailed on write error, got %v", err)
	}
}

func TestQueueEmptyPayloadRejected(t *testing.T) {
	q := newQueue(func([]byte) error { return nil })
	if _, err := q.enqueueRaw(nil, completionImmediate); !errors.Is(err, errQueueEmpty) {
		t.Errorf("Expected errQueueEmpty, got %v", err)
	}
}

func TestQueueStrayAck(t *testing.T) {
	q := newQueue(func([]byte) error { return nil })
	if _, err := q.handleAck(); err != nil {
		t.Errorf("Stray ACK must not fail, got %v", err)
	}
}
