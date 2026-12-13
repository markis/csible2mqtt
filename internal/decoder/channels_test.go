package decoder

import (
	"context"
	"log/slog"
	"sync"
	"testing"
)

// startDecoder starts d, failing the test on error.
func startDecoder(t *testing.T, d *Decoder) {
	t.Helper()

	if err := d.Start(context.Background()); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
}

// stopDecoder stops d, failing the test on error.
func stopDecoder(t *testing.T, d *Decoder) {
	t.Helper()

	if err := d.Stop(); err != nil {
		t.Fatalf("Stop() failed: %v", err)
	}
}

// TestStopSwapsChannelSet guards the lifecycle of the channel set: Stop closes
// the finished run's done channel and hands out a fresh trio, while the
// previous channels stay valid and receive nothing from the new run.
func TestStopSwapsChannelSet(t *testing.T) {
	d := NewDecoder(testConfig(testDeviceAddr), newFakeDeviceSource(), slog.New(slog.DiscardHandler))

	startDecoder(t, d)

	msgChan, errChan, doneChan := d.Channels()
	stopDecoder(t, d)

	select {
	case <-doneChan:
	default:
		t.Fatal("Stop() did not close the finished run's done channel")
	}

	nextMsg, nextErr, nextDone := d.Channels()
	if nextMsg == msgChan || nextErr == errChan || nextDone == doneChan {
		t.Fatal("Stop() did not swap in a fresh channel set")
	}

	// A message belonging to the new run must not land on the old channel. The
	// views returned by Channels are receive-only, so send through the current
	// set directly.
	current := d.chans.Load()
	current.msg <- &Message{}

	select {
	case <-msgChan:
		t.Fatal("new run's message landed on the old channel")
	default:
	}

	select {
	case <-nextMsg:
	default:
		t.Fatal("new run's message is missing from the new channel")
	}
}

// TestRestartKeepsDoneChannelOpen is the regression test for the restart loop
// and the double close: before Stop swapped the channel set, a restarted
// decoder kept the closed done channel, so the runner's select fired forever
// and the next Stop panicked with "close of closed channel".
func TestRestartKeepsDoneChannelOpen(t *testing.T) {
	d := NewDecoder(testConfig(testDeviceAddr), newFakeDeviceSource(), slog.New(slog.DiscardHandler))

	startDecoder(t, d)
	stopDecoder(t, d)

	startDecoder(t, d)

	_, _, done := d.Channels()
	select {
	case <-done:
		t.Fatal("done channel is already closed after restart; the runner would spin")
	default:
	}

	// Stopping the restarted decoder must not close an already-closed channel.
	stopDecoder(t, d)

	// The same cycle a third time: Start after Stop must work again.
	startDecoder(t, d)
	stopDecoder(t, d)
}

// TestChannelsConcurrentWithRestart guards the atomic snapshot: readers may
// call Channels at any time while the decoder is stopped and restarted. Run
// under -race (CI does) to catch unsynchronized access to the channel set.
func TestChannelsConcurrentWithRestart(t *testing.T) {
	d := NewDecoder(testConfig(testDeviceAddr), newFakeDeviceSource(), slog.New(slog.DiscardHandler))

	stopReaders := make(chan struct{})

	var wg sync.WaitGroup

	wg.Go(func() {
		for {
			select {
			case <-stopReaders:
				return
			default:
				if msgChan, errChan, doneChan := d.Channels(); msgChan == nil || errChan == nil || doneChan == nil {
					t.Error("Channels() returned a nil channel during a restart")
					return
				}
			}
		}
	})

	for range 5 {
		startDecoder(t, d)
		stopDecoder(t, d)
	}

	close(stopReaders)
	wg.Wait()
}
