package decoder

import (
	"errors"
	"fmt"
	"time"
)

// Queue timing and retry constants, mirroring CsBleQueueProcessor.
const (
	// ackTimeoutMs bounds the wait for a device ACK of a chunk.
	ackTimeoutMs = 1500
	// responseTimeoutMs bounds the wait for a data payload response.
	responseTimeoutMs = 3000
	// maxQueueRetries is the number of retries per queue entry.
	maxQueueRetries = 4
)

var (
	// errQueueEntryFailed marks a queue entry that exhausted its retries or
	// could not be written.
	errQueueEntryFailed = errors.New("queue entry failed")
	// errQueueEmpty is returned when enqueuing an empty payload.
	errQueueEmpty = errors.New("cannot enqueue empty payload")
)

// completionType describes when a queue entry is considered complete.
type completionType int

// Queue entry completion types.
const (
	// completionImmediate writes all chunks back-to-back without waiting.
	completionImmediate completionType = iota
	// completionAck waits for a device ACK after every chunk.
	completionAck
	// completionResponse waits for ACKs on all chunks but a data payload on
	// the last one.
	completionResponse
)

// queueEntry is a single outbound payload split into framed packets.
type queueEntry struct {
	payload    []byte
	packets    [][]byte
	index      int
	retries    int
	completion completionType
}

// queue is the outbound packet queue. It is not safe for concurrent use; the
// session loop owns it. Every operation returns the timeout the caller must
// arm (0 for none) and an error when an entry fails terminally.
type queue struct {
	write   func([]byte) error
	entries []queueEntry
	active  *queueEntry
}

// newQueue returns a queue that writes packets through the given function.
func newQueue(write func([]byte) error) *queue {
	return &queue{write: write}
}

// enqueueRaw queues an unframed raw payload (for example the ID packet or
// auth packets).
func (q *queue) enqueueRaw(payload []byte, completion completionType) (time.Duration, error) {
	if len(payload) == 0 {
		return 0, errQueueEmpty
	}
	return q.enqueue(payload, [][]byte{payload}, completion)
}

// enqueueData queues a framed JSON payload split into chunks of at most
// maxChunk payload bytes.
func (q *queue) enqueueData(payload []byte, maxChunk int, completion completionType) (time.Duration, error) {
	packets := buildDataPackets(payload, maxChunk)
	if len(payload) == 0 || len(packets) == 0 {
		return 0, errQueueEmpty
	}
	return q.enqueue(payload, packets, completion)
}

// enqueue appends an entry and starts it when the queue is idle.
func (q *queue) enqueue(payload []byte, packets [][]byte, completion completionType) (time.Duration, error) {
	q.entries = append(q.entries, queueEntry{payload: payload, packets: packets, completion: completion})
	return q.tryStartNext()
}

// busy reports whether the queue has an active entry or pending entries.
func (q *queue) busy() bool {
	return q.active != nil || len(q.entries) > 0
}

// tryStartNext starts the next entry when the queue is idle.
func (q *queue) tryStartNext() (time.Duration, error) {
	if q.active != nil || len(q.entries) == 0 {
		return 0, nil
	}
	entry := q.entries[0]
	q.entries = q.entries[1:]
	q.active = &entry
	return q.sendCurrentPacket()
}

// sendCurrentPacket writes the active entry's current chunk and returns the
// timeout to arm.
func (q *queue) sendCurrentPacket() (time.Duration, error) {
	entry := q.active
	if entry == nil {
		return 0, nil
	}
	if entry.index >= len(entry.packets) {
		return 0, fmt.Errorf("%w: entry has no packets left", errQueueEntryFailed)
	}

	if err := q.write(entry.packets[entry.index]); err != nil {
		return 0, fmt.Errorf("%w: %w", errQueueEntryFailed, err)
	}

	isLast := entry.index+1 >= len(entry.packets)

	switch entry.completion {
	case completionImmediate:
		if isLast {
			return q.completeActive()
		}
		entry.index++
		return q.sendCurrentPacket()

	case completionAck:
		return ackTimeoutMs * time.Millisecond, nil

	case completionResponse:
		if isLast {
			return responseTimeoutMs * time.Millisecond, nil
		}
		return ackTimeoutMs * time.Millisecond, nil
	}

	return 0, nil
}

// completeActive completes the active entry and starts the next one.
func (q *queue) completeActive() (time.Duration, error) {
	q.active = nil
	return q.tryStartNext()
}

// handleAck advances the active entry on a device ACK.
func (q *queue) handleAck() (time.Duration, error) {
	entry := q.active
	if entry == nil {
		// Stray ACK; nothing to do.
		return 0, nil
	}

	isLast := entry.index+1 >= len(entry.packets)
	if !isLast {
		entry.index++
		return q.sendCurrentPacket()
	}

	if entry.completion == completionResponse {
		return responseTimeoutMs * time.Millisecond, nil
	}
	return q.completeActive()
}

// handleNak retries the active entry's current chunk.
func (q *queue) handleNak() (time.Duration, error) {
	return q.retryCurrent()
}

// handleTimeout retries the active entry's current chunk after a timeout.
func (q *queue) handleTimeout() (time.Duration, error) {
	return q.retryCurrent()
}

// retryCurrent resends the current chunk up to maxQueueRetries times.
func (q *queue) retryCurrent() (time.Duration, error) {
	entry := q.active
	if entry == nil {
		return 0, nil
	}

	if entry.retries >= maxQueueRetries {
		err := fmt.Errorf("%w after %d retries: %x", errQueueEntryFailed, maxQueueRetries, entry.payload)
		q.active = nil
		return 0, err
	}
	entry.retries++

	return q.sendCurrentPacket()
}

// handlePayload completes the active entry when it awaited a data payload
// response.
func (q *queue) handlePayload() (time.Duration, error) {
	entry := q.active
	if entry == nil || entry.completion != completionResponse {
		return 0, nil
	}
	return q.completeActive()
}
