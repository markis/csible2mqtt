// Package decoder implements the Chandler Systems BLE protocol and the
// per-device supervision that keeps connections alive.
//
// The Decoder owns one supervisor goroutine per configured device. Each
// supervisor scans (through a shared scan fan-out), connects, runs a protocol
// session, and reconnects with exponential backoff on loss. Decoded state
// updates are delivered to the controller through Channels.
package decoder

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
)

// Decoder errors.
var (
	ErrDecoderRunning   = errors.New("decoder is already running")
	ErrNoDeviceSource   = errors.New("decoder has no device source")
	ErrScanFanOutClosed = errors.New("scan fan-out closed")
	ErrEmptyAuthToken   = errors.New("auth token is empty")
	ErrInvalidAuthToken = errors.New("invalid auth token")
)

// Reconnect backoff ladder start and multiplier, mirroring CsBleDevice.
const (
	reconnectDelayStart = 500 * time.Millisecond
	reconnectDelayMax   = 5 * time.Second
	// scanRestartBackoff bounds the delay before restarting a dead scan.
	scanRestartBackoff = time.Second
	// sessionSettleDelay gives the host controller time to finish tearing
	// down a connection before the next clean reconnect.
	sessionSettleDelay = 2 * time.Second
	// msgChanSize buffers decoded messages for the controller.
	msgChanSize = 32
	// advChanSize buffers scan fan-out advertisements per supervisor.
	advChanSize = 8
)

// Decoder supervises the BLE connections for all configured devices and
// decodes Chandler Systems packets into state updates.
type Decoder struct {
	config *config.Config
	logger *slog.Logger
	source ble.DeviceSource

	// chans holds the channels of the current run. Stop closes the finished
	// run's done channel and swaps in a fresh set, so readers can snapshot it
	// without taking mu and never observe a partially updated trio.
	chans atomic.Pointer[channelSet]

	onDeviceAcquired func()

	cancel context.CancelFunc
	wg     sync.WaitGroup

	// running is guarded by mu together with the fan-out state.
	mu          sync.Mutex
	running     bool
	subscribers map[chan ble.Advertisement]struct{}
	claims      map[string]string // device address -> config key
	reported    map[string]bool   // config key -> reported initial state
}

// channelSet is the channel group belonging to one decoder run. Stop replaces
// the whole set, so a reader that snapshotted the previous run keeps a valid,
// fully initialized trio instead of a mix of old and new channels.
type channelSet struct {
	msg  chan *Message
	err  chan error
	done chan struct{}
}

// newChannelSet returns the channels for a fresh decoder run.
func newChannelSet() *channelSet {
	return &channelSet{
		msg:  make(chan *Message, msgChanSize),
		err:  make(chan error, 1),
		done: make(chan struct{}),
	}
}

// NewDecoder creates a decoder for the given configuration. The device
// source (BLE hardware access) is injected, enabling tests with fakes.
func NewDecoder(cfg *config.Config, source ble.DeviceSource, logger *slog.Logger) *Decoder {
	if logger == nil {
		logger = slog.Default()
	}
	decoder := &Decoder{
		config:      cfg,
		logger:      logger,
		source:      source,
		subscribers: make(map[chan ble.Advertisement]struct{}),
		claims:      make(map[string]string),
		reported:    make(map[string]bool),
	}
	decoder.chans.Store(newChannelSet())

	return decoder
}

// SetOnDeviceAcquired registers a callback invoked after every successful
// device (re-)acquisition.
func (d *Decoder) SetOnDeviceAcquired(fn func()) {
	d.onDeviceAcquired = fn
}

// Channels returns the decoder output channels: decoded messages, fatal
// errors, and the closed-on-stop signal.
//
// It is safe to call from any goroutine: the channels of the current run are
// snapshotted atomically, and Stop replaces the set rather than mutating it.
// The returned channels belong to the run that was current at call time and
// stay valid after a restart; call Channels again to follow the next run.
func (d *Decoder) Channels() (<-chan *Message, <-chan error, <-chan struct{}) {
	chans := d.chans.Load()
	return chans.msg, chans.err, chans.done
}

// IsRunning reports whether the decoder is currently running.
func (d *Decoder) IsRunning() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.running
}

// AllDevicesReported reports whether every configured device has delivered
// its initial state. Used by the controller for sleep mode.
func (d *Decoder) AllDevicesReported() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.config.Devices {
		if !d.reported[deviceKey(&d.config.Devices[i])] {
			return false
		}
	}
	return true
}

// ResetReportedStatus clears the initial-state tracking so sleep mode can
// re-arm after the decoder restarts.
func (d *Decoder) ResetReportedStatus() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reported = make(map[string]bool)
}

// Start starts scanning and the per-device supervisors. It fails when the
// decoder is already running or has no device source.
func (d *Decoder) Start(ctx context.Context) error {
	d.mu.Lock()
	if d.running {
		d.mu.Unlock()
		return ErrDecoderRunning
	}
	if d.source == nil {
		d.mu.Unlock()
		return ErrNoDeviceSource
	}
	d.running = true

	runCtx, cancel := context.WithCancel(ctx)
	d.cancel = cancel
	d.mu.Unlock()

	d.wg.Add(1)
	go d.runScanLoop(runCtx)

	for i := range d.config.Devices {
		deviceCfg := &d.config.Devices[i]
		d.wg.Add(1)
		go d.runSupervisor(runCtx, deviceCfg)
	}

	d.logger.Info("Decoder started", "devices", len(d.config.Devices))
	return nil
}

// Stop cancels all sessions and waits for them to wind down.
//
// The channels of the finished run stay valid; Channels returns a fresh set for
// the next run, swapped in atomically so concurrent readers never observe a
// half-updated trio and a restart never reuses a closed done channel.
func (d *Decoder) Stop() error {
	d.mu.Lock()
	if !d.running {
		d.mu.Unlock()
		return nil
	}
	d.mu.Unlock()

	d.cancel()
	d.wg.Wait()

	d.mu.Lock()
	d.running = false
	d.mu.Unlock()

	close(d.chans.Load().done)
	d.chans.Store(newChannelSet())
	d.logger.Info("Decoder stopped")
	return nil
}

// runScanLoop keeps a BLE scan running for the lifetime of the decoder and
// fans out matching advertisements to the device supervisors.
func (d *Decoder) runScanLoop(ctx context.Context) {
	defer d.wg.Done()

	for ctx.Err() == nil {
		advCh, err := d.source.Scan(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			d.logger.Error("Scan failed; retrying", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(scanRestartBackoff):
			}
			continue
		}

		for adv := range advCh {
			if ctx.Err() != nil {
				return
			}
			d.fanOut(adv)
		}

		if ctx.Err() != nil {
			return
		}
		// The scan ended unexpectedly (for example bluetoothd restarted).
		d.logger.Warn("Scan ended unexpectedly; restarting")
		select {
		case <-ctx.Done():
			return
		case <-time.After(scanRestartBackoff):
		}
	}
}

// fanOut delivers an advertisement to all supervisors. Slow supervisors
// drop advertisements; they reappear on the next advertising interval.
func (d *Decoder) fanOut(adv ble.Advertisement) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for ch := range d.subscribers {
		select {
		case ch <- adv:
		default:
		}
	}
}

// subscribe registers an advertisement channel with the scan fan-out.
func (d *Decoder) subscribe() (chan ble.Advertisement, func()) {
	ch := make(chan ble.Advertisement, advChanSize)
	d.mu.Lock()
	d.subscribers[ch] = struct{}{}
	d.mu.Unlock()
	return ch, func() {
		d.mu.Lock()
		delete(d.subscribers, ch)
		d.mu.Unlock()
	}
}

// claim marks a device address as owned by a configuration. It reports false
// when the address is claimed by another configuration or reserved by an
// explicit address match. Auto (empty address) configurations cannot claim
// addresses that are explicitly configured elsewhere.
func (d *Decoder) claim(adv ble.Advertisement, deviceCfg *config.DeviceConfig) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Explicitly configured addresses are reserved for their configuration.
	// Case-insensitive: macOS addresses are lowercase UUIDs, config MACs are
	// normalized to uppercase.
	for i := range d.config.Devices {
		cfg := &d.config.Devices[i]
		if cfg.Address != "" && strings.EqualFold(cfg.Address, adv.Address) && cfg != deviceCfg {
			return false
		}
	}

	if owner, claimed := d.claims[adv.Address]; claimed {
		return owner == deviceKey(deviceCfg)
	}

	d.claims[adv.Address] = deviceKey(deviceCfg)
	return true
}

// releaseClaim drops a claim on a device address when owned by the
// configuration.
func (d *Decoder) releaseClaim(address string, deviceCfg *config.DeviceConfig) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.claims[address] == deviceKey(deviceCfg) {
		delete(d.claims, address)
	}
}

// deviceKey returns a stable key for a device configuration.
func deviceKey(deviceCfg *config.DeviceConfig) string {
	if deviceCfg.Address != "" {
		return "addr:" + deviceCfg.Address
	}
	return "name:" + deviceCfg.Name
}

// runSupervisor keeps a device connected: wait for its advertisement, run a
// session, and reconnect with exponential backoff on loss.
func (d *Decoder) runSupervisor(ctx context.Context, deviceCfg *config.DeviceConfig) {
	defer d.wg.Done()

	logger := d.logger.With("device", deviceCfg.Name)

	// A configured Signature API token is validated up front to fail fast.
	// Legacy View devices use the PIN instead and connect without a token.
	var token []byte
	if deviceCfg.AuthToken != "" {
		var err error
		token, err = parseAuthToken(deviceCfg.AuthToken)
		if err != nil {
			logger.Error("Invalid auth token; supervisor exiting", "address", deviceCfg.Address, "error", err)
			d.fatal(err)
			return
		}
	}

	delay := time.Duration(0)

	for ctx.Err() == nil {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			delay = 0
		}

		var done bool
		delay, done = d.superviseOnce(ctx, deviceCfg, token, logger, delay)
		if done {
			return
		}
	}
}

// superviseOnce runs a single acquire-connect-session cycle and returns the
// delay before the next attempt. done reports that ctx was canceled and the
// supervisor should exit.
func (d *Decoder) superviseOnce(
	ctx context.Context,
	deviceCfg *config.DeviceConfig,
	token []byte,
	logger *slog.Logger,
	delay time.Duration,
) (time.Duration, bool) {
	adv, err := d.waitForAdvertisement(ctx, deviceCfg)
	if err != nil {
		if ctx.Err() != nil {
			return 0, true
		}
		logger.Error("Failed to acquire advertisement", "error", err)
		return nextReconnectDelay(delay, d.config.BLE.DeviceRetryInterval()), false
	}

	device, err := d.connectDevice(ctx, adv)
	if err != nil {
		if ctx.Err() != nil {
			return 0, true
		}
		logger.Error("Failed to connect to device", "address", adv.Address, "error", err)
		return nextReconnectDelay(delay, d.config.BLE.DeviceRetryInterval()), false
	}

	if d.onDeviceAcquired != nil {
		d.onDeviceAcquired()
	}

	logger.Info("Device acquired", "address", adv.Address, "profile", device.Profile())

	sessionErr := d.runProtocolSession(ctx, device, adv.Address, adv.RSSI, deviceCfg, token, logger)

	if err := device.Disconnect(); err != nil {
		logger.Debug("Failed to disconnect device after session", "address", adv.Address, "error", err)
	}
	d.releaseClaim(adv.Address, deviceCfg)
	if ctx.Err() != nil {
		return 0, true
	}

	if sessionErr == nil {
		// A clean session end is a completed poll cycle (the Legacy View
		// protocol is one poll per connection); reconnect immediately without
		// the backoff ladder.
		logger.Info("Session completed; reconnecting for the next cycle", "address", adv.Address)
	} else {
		// runProtocolSession returns an error only on connection loss or
		// failure.
		logger.Warn("BLE session ended; reconnecting", "address", adv.Address, "error", sessionErr)
	}

	return sessionBackoffDelay(sessionErr, delay, d.config.BLE.DeviceRetryInterval()), false
}

// sessionBackoffDelay returns the reconnect delay after a session ends.
// Failed sessions use the exponential backoff ladder; clean poll cycles
// (the Legacy View one-shot protocol) reconnect after a short settle
// delay so the host controller finishes tearing down the previous
// connection — reconnecting immediately triggers BlueZ's
// le-connection-abort-by-local.
func sessionBackoffDelay(sessionErr error, current, maxDelay time.Duration) time.Duration {
	if sessionErr == nil {
		return sessionSettleDelay
	}
	return nextReconnectDelay(current, maxDelay)
}

// runProtocolSession runs the protocol session matching the device's GATT
// profile: Signature valves use the custom CSI profile, Legacy View valves
// expose only the Nordic UART Service.
func (d *Decoder) runProtocolSession(
	ctx context.Context,
	device ble.Device,
	deviceAddr string,
	rssi int16,
	deviceCfg *config.DeviceConfig,
	token []byte,
	logger *slog.Logger,
) error {
	emit := func(snapshot, attributes map[string]any) {
		d.emitMessage(deviceCfg, deviceAddr, sessionProtocol(device), rssi, snapshot, attributes)
	}

	if device.Profile() == "NUS" {
		return runLegacySession(ctx, device, deviceAddr, deviceCfg, logger, emit)
	}

	if token == nil {
		return fmt.Errorf("%w: Signature valves require auth_token", ErrEmptyAuthToken)
	}
	return runSession(ctx, device, deviceAddr, d.config.BLE, token, deviceCfg.ForceUpdate, logger, emit)
}

// sessionProtocol maps a device profile to the message protocol identifier.
func sessionProtocol(device ble.Device) string {
	if device.Profile() == "NUS" {
		return ProtocolLegacyView
	}
	return ProtocolSignature
}

// waitForAdvertisement subscribes to the scan fan-out and waits for a
// matching, unclaimed advertisement.
func (d *Decoder) waitForAdvertisement(ctx context.Context, deviceCfg *config.DeviceConfig) (ble.Advertisement, error) {
	advCh, unsubscribe := d.subscribe()
	defer unsubscribe()

	for {
		select {
		case <-ctx.Done():
			return ble.Advertisement{}, fmt.Errorf("supervisor canceled: %w", ctx.Err())
		case adv, ok := <-advCh:
			if !ok {
				return ble.Advertisement{}, ErrScanFanOutClosed
			}
			// Case-insensitive: on Linux addresses are uppercase MACs; on
			// macOS CoreBluetooth exposes opaque lowercase UUID addresses.
			if deviceCfg.Address != "" && !strings.EqualFold(adv.Address, deviceCfg.Address) {
				continue
			}
			if !d.claim(adv, deviceCfg) {
				continue
			}
			return adv, nil
		}
	}
}

// connectDevice connects to an advertisement with the configured timeout.
// The manager already adds the device address to its errors.
func (d *Decoder) connectDevice(ctx context.Context, adv ble.Advertisement) (ble.Device, error) {
	connectCtx, cancel := context.WithTimeout(ctx, d.config.BLE.ConnectTimeout())
	defer cancel()
	device, err := d.source.Connect(connectCtx, adv)
	if err != nil {
		return nil, fmt.Errorf("connect attempt failed: %w", err)
	}
	return device, nil
}

// emitMessage wraps a session snapshot into a Message and delivers it to
// the controller channel.
func (d *Decoder) emitMessage(deviceCfg *config.DeviceConfig, address, protocol string, rssi int16, snapshot, attributes map[string]any) {
	msg := &Message{
		DeviceID:   address,
		Protocol:   protocol,
		RSSI:       rssi,
		Config:     deviceCfg,
		State:      snapshot,
		Attributes: attributes,
	}
	attributes["address"] = address
	attributes["protocol"] = protocol
	if rssi != 0 {
		// The signal strength from the advertisement that led to this
		// connection; zero means the platform did not report one.
		snapshot["rssi"] = rssi
		attributes["rssi"] = rssi
	}

	d.mu.Lock()
	d.reported[deviceKey(deviceCfg)] = true
	d.mu.Unlock()

	chans := d.chans.Load()
	select {
	case chans.msg <- msg:
	default:
		d.logger.Warn("Message channel full; dropping state update", "device", deviceCfg.Name, "address", address)
	}
}

// fatal reports a terminal decoder error to the controller.
func (d *Decoder) fatal(err error) {
	chans := d.chans.Load()
	select {
	case chans.err <- err:
	default:
	}
}

// parseAuthToken converts a 34 hex character token into 17 raw bytes.
func parseAuthToken(token string) ([]byte, error) {
	if token == "" {
		return nil, ErrEmptyAuthToken
	}
	if len(token) != config.DefaultAuthTokenLength*2 {
		return nil, fmt.Errorf("%w: must be %d hex characters, got %d",
			ErrInvalidAuthToken, config.DefaultAuthTokenLength*2, len(token))
	}
	bytes, err := hex.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("%w: not valid hex: %w", ErrInvalidAuthToken, err)
	}
	return bytes, nil
}

// nextReconnectDelay doubles the reconnect delay, capped by the given maxDelay.
// A zero delay returns the start of the ladder.
func nextReconnectDelay(current, maxDelay time.Duration) time.Duration {
	if maxDelay <= 0 {
		maxDelay = reconnectDelayMax
	}
	if current <= 0 {
		return reconnectDelayStart
	}
	return min(current*2, maxDelay)
}
