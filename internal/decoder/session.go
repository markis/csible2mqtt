package decoder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
)

// Session timing constants, mirroring CsBleDevice.
const (
	// handshakeTimeout bounds connect-to-authenticated time.
	handshakeTimeout = 30 * time.Second
	// linkSilenceTimeout bounds notification silence once ready.
	linkSilenceTimeout = 10 * time.Second
	// notificationChanSize buffers inbound notification frames.
	notificationChanSize = 64
)

// Session errors.
var (
	ErrHandshakeTimeout = errors.New("device handshake timed out")
	ErrLinkSilent       = errors.New("device link went silent")
	ErrNotAuthenticated = errors.New("device rejected authentication")
)

// emitFunc receives published state snapshots from a session. It must not
// block.
type emitFunc func(snapshot map[string]any, attributes map[string]any)

// session runs the Chandler Systems protocol over one BLE connection: GATT
// subscription, the ID/auth handshake, keep-alive handling, packet framing,
// JSON decoding, and state publishing.
type session struct {
	device      ble.Device
	deviceAddr  string
	cfg         config.BLEConfig
	token       []byte
	forceUpdate bool
	logger      *slog.Logger
	emit        emitFunc

	transport *transport
	queue     *queue
	state     *valveState

	notifications chan []byte

	initSent bool
	authSent bool

	// lastSnapshot enables change-based emission.
	lastSnapshot map[string]any
}

// runSession runs a protocol session over an established connection. It
// blocks until the connection dies, the handshake fails, or ctx is done.
func runSession(
	ctx context.Context,
	device ble.Device,
	deviceAddr string,
	cfg config.BLEConfig,
	token []byte,
	forceUpdate bool,
	logger *slog.Logger,
	emit emitFunc,
) error {
	s := &session{
		device:        device,
		deviceAddr:    deviceAddr,
		cfg:           cfg,
		token:         token,
		forceUpdate:   forceUpdate,
		logger:        logger,
		emit:          emit,
		transport:     newTransport(),
		state:         newValveState(),
		notifications: make(chan []byte, notificationChanSize),
	}

	if err := device.SubscribeNotifications(s.handleNotification); err != nil {
		return fmt.Errorf("failed to subscribe to notifications: %w", err)
	}

	s.queue = newQueue(device.Write)

	// Device initialization: raw ID packet, answered by a data payload.
	if _, err := s.queue.enqueueRaw([]byte{byte(headerIDPacket)}, completionResponse); err != nil {
		return fmt.Errorf("failed to queue ID packet: %w", err)
	}
	s.initSent = true

	// Arm the handshake watchdog. It is disarmed once authenticated.
	handshakeCh := time.After(handshakeTimeout)

	// The TX timeout channel is nil (blocking) while no entry is pending.
	var txCh <-chan time.Time
	var silenceCh <-chan time.Time

	logger.Info("BLE session started", "address", deviceAddr)

	for {
		select {
		case <-ctx.Done():
			s.disconnect()
			return fmt.Errorf("session canceled: %w", ctx.Err())

		case data := <-s.notifications:
			ev := s.transport.processFrame(data)
			if ev.kind == eventNone {
				continue
			}

			var err error
			txCh, err = s.handleEvent(ev, txCh)
			if err != nil {
				s.disconnect()
				return err
			}

			// Authentication disarms the handshake watchdog. Every
			// notification while ready resets the link-silence watchdog;
			// re-arming replaces the channel, orphaning the old timer.
			if s.state.isReady() {
				handshakeCh = nil
				silenceCh = time.After(linkSilenceTimeout)
			}

		case <-txCh:
			timeout, err := s.queue.handleTimeout()
			if err != nil {
				s.disconnect()
				return err
			}
			txCh = armTimeout(timeout, txCh)

		case <-handshakeCh:
			s.disconnect()
			if s.state.authState == authStateRateLimited {
				return fmt.Errorf("%w: rate limited", ErrNotAuthenticated)
			}
			return fmt.Errorf("%w after %s", ErrHandshakeTimeout, handshakeTimeout)

		case <-silenceCh:
			s.disconnect()
			return fmt.Errorf("%w after %s", ErrLinkSilent, linkSilenceTimeout)
		}
	}
}

// handleNotification is called by the BLE stack on its own goroutine. It
// copies the frame (buffers may be reused) and forwards it to the run loop.
func (s *session) handleNotification(data []byte) {
	buf := append([]byte(nil), data...)
	select {
	case s.notifications <- buf:
	default:
		// The run loop is wedged; drop the frame. The silence watchdog
		// triggers a reconnect.
		s.logger.Warn("Notification buffer full; dropping frame", "address", s.deviceAddr)
	}
}

// handleEvent processes one inbound frame event, performing any required
// writes and state updates. It returns the new TX timeout channel.
func (s *session) handleEvent(ev event, txCh <-chan time.Time) (<-chan time.Time, error) {
	// Every accepted data chunk is acknowledged, mirroring
	// CsBleQueueProcessor::OnDataPacketAccepted.
	if ev.ack {
		if err := s.device.Write(buildAckPacket()); err != nil {
			return nil, fmt.Errorf("failed to send ACK: %w", err)
		}
	}

	if timeout, handled, err := s.handleStatusEvent(ev); handled || err != nil {
		if err != nil {
			return nil, err
		}
		return armTimeout(timeout, txCh), nil
	}

	timeout, err := s.handleDataEvent(ev)
	if err != nil {
		return nil, err
	}
	return armTimeout(timeout, txCh), nil
}

// handleStatusEvent handles single-byte status frames (ACK/NAK, keep-alive,
// timeout). It reports whether the event was a status frame.
func (s *session) handleStatusEvent(ev event) (time.Duration, bool, error) {
	switch ev.kind {
	case eventAck, eventNak:
		timeout, err := s.handleQueueSignal(ev.kind)
		return timeout, true, err

	case eventKeepAlive:
		// Marco must be answered with Polo; Polo needs no response.
		if ev.hdr.isKeepAliveMarco() {
			if writeErr := s.device.Write(buildPoloPacket()); writeErr != nil {
				return 0, true, fmt.Errorf("failed to send Polo: %w", writeErr)
			}
		}
		return 0, true, nil

	case eventTimeoutQuery:
		if writeErr := s.device.Write(buildTimeoutAckPacket()); writeErr != nil {
			return 0, true, fmt.Errorf("failed to send timeout ack: %w", writeErr)
		}
		return 0, true, nil

	case eventTimeoutAck:
		s.logger.Debug("Timeout ack received", "address", s.deviceAddr)
		return 0, true, nil

	case eventNone, eventPayload, eventCrcError, eventProtocolError:
		// Data frames are handled by handleDataEvent.
		return 0, false, nil
	}

	return 0, false, nil
}

// handleDataEvent handles data frames (payloads, CRC errors, protocol
// errors).
func (s *session) handleDataEvent(ev event) (time.Duration, error) {
	switch ev.kind {
	case eventPayload:
		return s.handlePayload(ev.payload), nil

	case eventCrcError:
		if err := s.device.Write(buildNakPacket()); err != nil {
			return 0, fmt.Errorf("failed to send NAK: %w", err)
		}
		s.logger.Warn("CRC error received", "address", s.deviceAddr)
		return 0, nil

	case eventProtocolError:
		s.logger.Warn("Protocol error received", "header", fmt.Sprintf("0x%02X", byte(ev.hdr)), "address", s.deviceAddr)
		return 0, nil

	case eventNone:
		// Nothing to do.
		return 0, nil

	case eventAck, eventNak, eventKeepAlive, eventTimeoutAck, eventTimeoutQuery:
		// Status frames are handled by handleStatusEvent.
		return 0, nil
	}

	s.logger.Warn("Unknown frame event", "kind", int(ev.kind), "address", s.deviceAddr)
	return 0, nil
}

// handleQueueSignal advances the TX queue on an ACK or NAK signal.
func (s *session) handleQueueSignal(kind eventKind) (time.Duration, error) {
	if kind == eventAck {
		return s.queue.handleAck()
	}
	return s.queue.handleNak()
}

// handlePayload applies decoded changes to the state, resolves queue
// response completions, queues the auth handshake, and emits updates.
func (s *session) handlePayload(payload []byte) time.Duration {
	changes, err := decodePayload(payload)
	if err != nil {
		s.logger.Warn("Failed to decode payload", "error", err, "address", s.deviceAddr)
		return 0
	}

	if !s.state.applyChanges(changes) {
		s.logger.Debug("No applicable changes in payload", "address", s.deviceAddr)
	}

	// A payload completes any response-type queue entry.
	timeout, err := s.queue.handlePayload()
	if err != nil {
		s.logger.Error("Queue error after payload", "error", err, "address", s.deviceAddr)
	}

	// After the ID packet response, send the auth handshake.
	if s.initSent && !s.authSent {
		if err := s.sendAuth(); err != nil {
			s.logger.Error("Failed to send auth handshake", "error", err, "address", s.deviceAddr)
		}
	}

	s.maybeEmit()
	return timeout
}

// sendAuth queues the raw ACK byte followed by the 17-byte auth token, both
// with immediate completion, mirroring CsBleDevice::StartAuthentication.
func (s *session) sendAuth() error {
	if len(s.token) == 0 {
		return fmt.Errorf("%w: auth token not configured", ErrNotAuthenticated)
	}
	if _, err := s.queue.enqueueRaw([]byte{byte(headerACK)}, completionImmediate); err != nil {
		return err
	}
	if _, err := s.queue.enqueueRaw(s.token, completionImmediate); err != nil {
		return err
	}
	s.authSent = true
	s.logger.Info("Auth handshake queued", "address", s.deviceAddr)
	return nil
}

// maybeEmit publishes the current entity snapshot when the initial data dump
// has completed and the snapshot changed since the last emission.
func (s *session) maybeEmit() {
	if !s.state.dataFullySent || !s.state.isReady() {
		return
	}

	snapshot := s.state.entitySnapshot()
	if !s.forceUpdate && reflect.DeepEqual(snapshot, s.lastSnapshot) {
		return
	}
	s.lastSnapshot = snapshot

	s.emit(snapshot, s.state.attributes())
}

// disconnect sends the raw 'R' disconnect request and closes the connection.
func (s *session) disconnect() {
	if err := s.device.Write([]byte{byte(headerDisconnect)}); err != nil {
		s.logger.Debug("Failed to send disconnect request", "error", err, "address", s.deviceAddr)
	}
	if err := s.device.Disconnect(); err != nil {
		s.logger.Debug("Failed to disconnect device", "error", err, "address", s.deviceAddr)
	}
}

// armTimeout arms the TX timeout channel, keeping the current channel (which
// blocks forever when nil) when the timeout is zero. A non-zero timeout
// replaces the current channel, orphaning any previous timer.
func armTimeout(timeout time.Duration, current <-chan time.Time) <-chan time.Time {
	if timeout <= 0 {
		return current
	}
	return time.After(timeout)
}
