package decoder

import (
	"log/slog"
	"sync/atomic"
)

// notificationPump funnels BLE notification callbacks into a bounded
// channel. The callback must never block the Bluetooth stack, so overflow
// drops frames; to keep the log usable the overflow warning fires at most
// once per pump.
//
// Frames delivered after Close are dropped silently: the BlueZ backend
// delivers notifications to subscriptions whose characteristic object path
// matches, and BlueZ reuses those paths across reconnects — a dead session
// must not log a warning for every frame of a later connection.
type notificationPump struct {
	frames  chan []byte
	closed  chan struct{}
	logged  atomic.Bool
	logger  *slog.Logger
	address string
}

// newNotificationPump creates a pump for a device connection.
func newNotificationPump(logger *slog.Logger, address string) *notificationPump {
	return &notificationPump{
		frames:  make(chan []byte, notificationChanSize),
		closed:  make(chan struct{}),
		logger:  logger,
		address: address,
	}
}

// callback delivers a raw notification frame. It never blocks.
func (p *notificationPump) callback(data []byte) {
	buf := append([]byte(nil), data...)

	select {
	case <-p.closed:
		// The session ended; frames belong to a later connection.
		return
	default:
	}

	select {
	case p.frames <- buf:
	default:
		if p.logged.CompareAndSwap(false, true) {
			p.logger.Warn("Notification buffer full; dropping frames",
				"address", p.address, "buffer_size", notificationChanSize)
		}
	}
}

// channel returns the frame channel for the session loop.
func (p *notificationPump) channel() <-chan []byte {
	return p.frames
}

// close marks the pump ended; later deliveries are dropped silently.
func (p *notificationPump) close() {
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
}
