package decoder

import (
	"context"
	"sync"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
)

// fakeDevice is a scripted BLE peripheral for session tests. It records
// writes and lets tests inject notification frames.
type fakeDevice struct {
	mu           sync.Mutex
	writes       [][]byte
	notifyFn     func([]byte)
	disconnected bool
}

// SubscribeNotifications captures the notification callback.
func (f *fakeDevice) SubscribeNotifications(fn func([]byte)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifyFn = fn
	return nil
}

// Write records an outbound write.
func (f *fakeDevice) Write(data []byte) error {
	f.mu.Lock()
	f.writes = append(f.writes, append([]byte(nil), data...))
	f.mu.Unlock()
	return nil
}

// WriteWithoutResponse records an unacknowledged write.
func (f *fakeDevice) WriteWithoutResponse(data []byte) error {
	return f.Write(data)
}

// Profile reports the fake device's GATT profile ("CSI" by default, so
// signature session tests apply).
func (f *fakeDevice) Profile() string { return "CSI" }

// Disconnect marks the device disconnected.
func (f *fakeDevice) Disconnect() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnected = true
	return nil
}

// notify injects a frame as if the device sent it.
func (f *fakeDevice) notify(data []byte) {
	f.mu.Lock()
	fn := f.notifyFn
	f.mu.Unlock()
	if fn != nil {
		fn(append([]byte(nil), data...))
	}
}

// writesSnapshot returns a copy of the recorded writes.
func (f *fakeDevice) writesSnapshot() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := make([][]byte, len(f.writes))
	copy(result, f.writes)
	return result
}

// fakeDeviceSource is a scripted DeviceSource for decoder tests.
type fakeDeviceSource struct {
	mu        sync.Mutex
	input     chan ble.Advertisement
	scanCalls int
	connected map[string]*fakeDevice
}

func newFakeDeviceSource() *fakeDeviceSource {
	return &fakeDeviceSource{
		input:     make(chan ble.Advertisement, 8),
		connected: make(map[string]*fakeDevice),
	}
}

// Scan pipes the scripted advertisement stream into a per-scan channel that
// closes when ctx is done, mimicking the real manager.
func (f *fakeDeviceSource) Scan(ctx context.Context) (<-chan ble.Advertisement, error) {
	f.mu.Lock()
	f.scanCalls++
	f.mu.Unlock()

	ch := make(chan ble.Advertisement, 8)
	go func() {
		for {
			select {
			case <-ctx.Done():
				close(ch)
				return
			case adv := <-f.input:
				select {
				case ch <- adv:
				default:
				}
			}
		}
	}()
	return ch, nil
}

// advertise injects an advertisement into the scripted stream.
func (f *fakeDeviceSource) advertise(adv ble.Advertisement) {
	f.input <- adv
}

// Connect returns a connected fake device for the advertisement.
func (f *fakeDeviceSource) Connect(_ context.Context, adv ble.Advertisement) (ble.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	device, ok := f.connected[adv.Address]
	if !ok {
		device = &fakeDevice{}
		f.connected[adv.Address] = device
	}
	return device, nil
}

// device returns the fake device connected for an address.
func (f *fakeDeviceSource) device(address string) *fakeDevice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected[address]
}

// testConfig builds a minimal valid configuration with one device.
func testConfig(address string) *config.Config {
	cfg := config.DefaultConfig()
	cfg.MQTT.Host = "localhost"
	cfg.Devices = []config.DeviceConfig{{
		Address:   address,
		Name:      "Test Softener",
		AuthToken: "0123456789ABCDEF0123456789ABCDEF01",
	}}
	return cfg
}
