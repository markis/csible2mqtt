package decoder

import (
	"context"
	"log/slog"
	"testing"
)

// testHandler counts log records.
type testHandler struct {
	warns int
}

func (h *testHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *testHandler) Handle(_ context.Context, record slog.Record) error { //nolint:gocritic // slog.Handler passes records by value
	if record.Level == slog.LevelWarn {
		h.warns++
	}
	return nil
}

func (h *testHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h } //nolint:ireturn // stateless test handler
func (h *testHandler) WithGroup(_ string) slog.Handler      { return h } //nolint:ireturn // stateless test handler

func TestNotificationPumpDeliversFrames(t *testing.T) {
	pump := newNotificationPump(slog.New(slog.DiscardHandler), testDeviceAddr)

	pump.callback([]byte{1, 2, 3})
	pump.callback([]byte{4})

	frames := pump.channel()
	first := <-frames
	if len(first) != 3 || first[0] != 1 {
		t.Fatalf("first frame = %v, want [1 2 3]", first)
	}
	second := <-frames
	if len(second) != 1 || second[0] != 4 {
		t.Fatalf("second frame = %v, want [4]", second)
	}
}

func TestNotificationPumpOverflowWarnsOnce(t *testing.T) {
	handler := &testHandler{}
	pump := newNotificationPump(slog.New(handler), testDeviceAddr)

	// Overfill far beyond the buffer capacity; the warning fires once.
	for range notificationChanSize * 10 {
		pump.callback([]byte{0x74})
	}

	if handler.warns != 1 {
		t.Errorf("overflow warnings = %d, want 1", handler.warns)
	}
}

func TestNotificationPumpCloseDropsSilently(t *testing.T) {
	handler := &testHandler{}
	pump := newNotificationPump(slog.New(handler), testDeviceAddr)

	pump.close()

	// Frames after close are dropped without warning.
	for range notificationChanSize * 2 {
		pump.callback([]byte{0x74})
	}

	if handler.warns != 0 {
		t.Errorf("post-close warnings = %d, want 0", handler.warns)
	}

	select {
	case frame := <-pump.channel():
		t.Errorf("frame delivered after close: %v", frame)
	default:
	}
}
