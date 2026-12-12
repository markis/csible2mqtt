// Package ble provides the Bluetooth Low Energy hardware access layer.
//
// The package wraps a BLE stack (BlueZ on Linux, CoreBluetooth on macOS) and
// exposes a small interface for discovering Chandler Systems, Inc. devices
// and exchanging data with them over their GATT profile. It is intentionally
// free of protocol knowledge: packet framing, authentication, and decoding
// live in the decoder package.
package ble

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"
)

// ManufacturerIDCSI is the Bluetooth SIG manufacturer ID for Chandler
// Systems, Inc. Devices advertise it in their manufacturer-specific data.
const ManufacturerIDCSI = 0x073A

// Known device name prefixes: "C2_" is used by Signature valves, "CS_" by
// other Chandler Systems devices (for example "CS_Meter_Soft"). The name is
// informational; the manufacturer ID is the definitive filter.
const (
	DeviceNamePrefixC2 = "C2_"
	DeviceNamePrefixCS = "CS_"
)

// GATT profile exposed by Chandler Systems devices.
const (
	ServiceUUID   = "a725458c-bee1-4d2e-9555-edf5a8082303"
	ReadCharUUID  = "a725458c-bee2-4d2e-9555-edf5a8082303"
	WriteCharUUID = "a725458c-bee3-4d2e-9555-edf5a8082303"
)

// Nordic UART Service (NUS) profile used by some Chandler Systems devices
// (for example the CS_Meter_Soft metered softener). NUS RX accepts writes
// and NUS TX sends notifications; the CSI framing runs over the pipe.
const (
	NUSServiceUUID   = "6e400001-b5a3-f393-e0a9-e50e24dcca9e"
	NUSWriteCharUUID = "6e400002-b5a3-f393-e0a9-e50e24dcca9e"
	NUSReadCharUUID  = "6e400003-b5a3-f393-e0a9-e50e24dcca9e"
)

// Advertisement channel buffer size. Dropped advertisements reappear on the
// next advertising interval, so a bounded buffer is safe.
const scanChanSize = 16

// scanStartGrace is how long Scan waits to distinguish a blocking scan
// backend (macOS CoreBluetooth, where adapter.Scan blocks until StopScan)
// from a non-blocking one (Linux BlueZ, where it returns immediately).
const scanStartGrace = 500 * time.Millisecond

// Static errors for the BLE layer.
var (
	ErrAdapterUnavailable     = errors.New("bluetooth adapter unavailable")
	ErrDeviceNotFound         = errors.New("device with matching service not found")
	ErrCharacteristicNotFound = errors.New("characteristic not found")
	ErrScanAlreadyRunning     = errors.New("scan already in progress")
	ErrWriteIncomplete        = errors.New("short write to BLE device")
)

// Advertisement represents a discovered Chandler Systems BLE device.
type Advertisement struct {
	// Address is the uppercase MAC address in XX:XX:XX:XX:XX:XX form.
	Address string
	// Name is the advertised local name (for example "C2_01").
	Name string
	// RSSI is the received signal strength in dBm.
	RSSI int16
	// Raw carries the platform-specific scan result needed to connect. Only
	// the concrete Manager understands its contents.
	Raw any
}

// Device represents a connected Chandler Systems BLE peripheral.
type Device interface {
	// SubscribeNotifications enables notifications on the device's notify
	// characteristic and delivers received frames to fn. Fn must not block.
	SubscribeNotifications(fn func([]byte)) error
	// Write sends data to the device with an acknowledged write request.
	Write(data []byte) error
	// WriteWithoutResponse sends data to the device without acknowledgment.
	WriteWithoutResponse(data []byte) error
	// Profile reports the resolved GATT profile: "CSI" (Signature valves)
	// or "NUS" (Legacy View devices).
	Profile() string
	// Disconnect terminates the BLE connection.
	Disconnect() error
}

// DeviceSource provides access to BLE devices. Both startup and recovery
// funnel through it, and tests inject fakes.
type DeviceSource interface {
	// Scan starts scanning for Chandler Systems devices and delivers matched
	// advertisements on the returned channel. Scanning stops when ctx is
	// canceled; the channel is closed afterwards.
	Scan(ctx context.Context) (<-chan Advertisement, error)
	// Connect establishes a GATT connection to the advertised device,
	// bounded by ctx.
	Connect(ctx context.Context, adv Advertisement) (Device, error)
}

// Manager implements DeviceSource using the tinygo bluetooth stack.
type Manager struct {
	adapter *bluetooth.Adapter
	logger  *slog.Logger

	mu       sync.Mutex
	scanning bool
}

// compile-time check that Manager implements DeviceSource.
var _ DeviceSource = (*Manager)(nil)

// NewManager enables the default Bluetooth adapter and returns a manager.
func NewManager(logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return nil, errors.Join(ErrAdapterUnavailable, err)
	}
	return &Manager{adapter: adapter, logger: logger}, nil
}

// Scan starts a BLE scan and returns a channel of matching advertisements.
// Advertisements that are not Chandler Systems devices are filtered out.
//
// Platform quirk: on Linux (BlueZ), adapter.Scan returns immediately and the
// scan runs in the background; on macOS (CoreBluetooth), adapter.Scan blocks
// until StopScan is called. This method handles both: the scan runs in a
// goroutine, ctx cancellation stops it, and the results channel closes once
// the scan has fully ended.
func (m *Manager) Scan(ctx context.Context) (<-chan Advertisement, error) {
	m.mu.Lock()
	if m.scanning {
		m.mu.Unlock()
		return nil, ErrScanAlreadyRunning
	}
	m.scanning = true
	m.mu.Unlock()

	results := make(chan Advertisement, scanChanSize)
	scanReturn := make(chan error, 1)

	// Buffered writes: the scanner must never block on a slow consumer.
	go func() {
		scanReturn <- m.adapter.Scan(func(_ *bluetooth.Adapter, res bluetooth.ScanResult) {
			adv, ok := matchCSIAdvertisement(res)
			if !ok {
				return
			}
			select {
			case results <- adv:
			default:
			}
		})
	}()

	// Distinguish an immediate scan failure from a running scan. A
	// non-blocking platform (Linux) returns nil right away and keeps
	// scanning in the background.
	nonBlocking := false
	select {
	case err := <-scanReturn:
		if err != nil {
			m.mu.Lock()
			m.scanning = false
			m.mu.Unlock()
			return nil, fmt.Errorf("failed to start scan: %w", err)
		}
		nonBlocking = true
	case <-time.After(scanStartGrace):
		// Blocking platform (macOS): the scan runs inside adapter.Scan.
	}

	go func() {
		<-ctx.Done()
		if err := m.adapter.StopScan(); err != nil {
			m.logger.Warn("Failed to stop scan", "error", err)
		}
		// On blocking platforms, StopScan unblocks adapter.Scan; wait for it
		// so the channel closes only after the callback can no longer fire.
		if !nonBlocking {
			if err := <-scanReturn; err != nil {
				m.logger.Warn("Scan ended with error", "error", err)
			}
		}
		close(results)
		m.mu.Lock()
		m.scanning = false
		m.mu.Unlock()
	}()

	return results, nil
}

// matchCSIAdvertisement reports whether a scan result is a Chandler Systems
// device, returning the normalized advertisement. The manufacturer ID is
// the filter; device names vary by product line ("C2_...", "CS_...") and
// are kept as informational only.
func matchCSIAdvertisement(res bluetooth.ScanResult) (Advertisement, bool) {
	found := false
	for _, mfg := range res.ManufacturerData() {
		if mfg.CompanyID == ManufacturerIDCSI {
			found = true
			break
		}
	}
	if !found {
		return Advertisement{}, false
	}

	return Advertisement{
		Address: res.Address.String(),
		Name:    res.LocalName(),
		RSSI:    res.RSSI,
		Raw:     res,
	}, true
}

// Connect establishes a GATT connection to the advertised device.
func (m *Manager) Connect(ctx context.Context, adv Advertisement) (Device, error) {
	res, ok := adv.Raw.(bluetooth.ScanResult)
	if !ok {
		return nil, fmt.Errorf("%w: advertisement is not from this manager", ErrDeviceNotFound)
	}

	type connectResult struct {
		device bluetooth.Device
		err    error
	}
	resultCh := make(chan connectResult, 1)

	go func() {
		device, err := m.adapter.Connect(res.Address, bluetooth.ConnectionParams{})
		resultCh <- connectResult{device, err}
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("connect canceled: %w", ctx.Err())
	case result := <-resultCh:
		if result.err != nil {
			return nil, fmt.Errorf("failed to connect to %s: %w", adv.Address, result.err)
		}
		return newCSIDevice(result.device, m.logger)
	}
}

// csiDevice is a connected Chandler Systems peripheral. The GATT profile
// (custom CSI or Nordic UART Service) is resolved once at connect time and
// the characteristics are reused for the lifetime of the connection.
type csiDevice struct {
	device    bluetooth.Device
	readChar  bluetooth.DeviceCharacteristic
	writeChar bluetooth.DeviceCharacteristic
	profile   string
	logger    *slog.Logger
}

// compile-time check that csiDevice implements Device.
var _ Device = (*csiDevice)(nil)

// gattProfile pairs a service with its notify (read) and write
// characteristics.
type gattProfile struct {
	name      string
	service   string
	readChar  string
	writeChar string
}

// gattProfiles lists the GATT profiles Chandler Systems devices expose, in
// priority order: the custom CSI profile used by Signature valves, and the
// Nordic UART Service used by other devices such as CS_Meter_Soft.
var gattProfiles = []gattProfile{
	{
		name:      "CSI",
		service:   ServiceUUID,
		readChar:  ReadCharUUID,
		writeChar: WriteCharUUID,
	},
	{
		name:      "NUS",
		service:   NUSServiceUUID,
		readChar:  NUSReadCharUUID,
		writeChar: NUSWriteCharUUID,
	},
}

// newCSIDevice resolves the device's GATT profile and returns a usable
// device. Both profiles are tried; the first one with a resolvable service
// and characteristics wins.
func newCSIDevice(device bluetooth.Device, logger *slog.Logger) (*csiDevice, error) {
	for _, profile := range gattProfiles {
		result, err := resolveProfile(device, profile, logger)
		if err != nil {
			return nil, err
		}
		if result != nil {
			return result, nil
		}
	}
	return nil, ErrDeviceNotFound
}

// resolveProfile resolves one GATT profile. It returns nil (without error)
// when the device does not expose the profile's service.
func resolveProfile(device bluetooth.Device, profile gattProfile, logger *slog.Logger) (*csiDevice, error) {
	serviceUUID, err := bluetooth.ParseUUID(profile.service)
	if err != nil {
		return nil, fmt.Errorf("invalid %s service UUID: %w", profile.name, err)
	}
	readUUID, err := bluetooth.ParseUUID(profile.readChar)
	if err != nil {
		return nil, fmt.Errorf("invalid %s read characteristic UUID: %w", profile.name, err)
	}
	writeUUID, err := bluetooth.ParseUUID(profile.writeChar)
	if err != nil {
		return nil, fmt.Errorf("invalid %s write characteristic UUID: %w", profile.name, err)
	}

	services, err := device.DiscoverServices([]bluetooth.UUID{serviceUUID})
	if err != nil {
		// A missing service means this profile is absent; try the next one.
		// (Some platforms return ErrServiceNotFound instead of an empty
		// list.)
		if errors.Is(err, bluetooth.ErrServiceNotFound) {
			return nil, nil //nolint:nilnil // miss means "try the next profile"
		}
		return nil, fmt.Errorf("failed to discover %s services: %w", profile.name, err)
	}
	if len(services) == 0 {
		// The device does not expose this profile; try the next one. A nil
		// device with no error signals "not found", consumed by
		// newCSIDevice.
		return nil, nil //nolint:nilnil // miss means "try the next profile"
	}

	characteristics, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{readUUID, writeUUID})
	if err != nil {
		return nil, fmt.Errorf("failed to discover %s characteristics: %w", profile.name, err)
	}

	var readChar, writeChar bluetooth.DeviceCharacteristic
	for _, char := range characteristics {
		switch char.UUID().String() {
		case readUUID.String():
			readChar = char
		case writeUUID.String():
			writeChar = char
		}
	}
	if readChar.UUID().String() == "" || writeChar.UUID().String() == "" {
		return nil, fmt.Errorf("%w: %s profile incomplete", ErrCharacteristicNotFound, profile.name)
	}

	return &csiDevice{
		device:    device,
		readChar:  readChar,
		writeChar: writeChar,
		profile:   profile.name,
		logger:    logger,
	}, nil
}

// SubscribeNotifications enables notifications on the read characteristic.
func (d *csiDevice) SubscribeNotifications(fn func([]byte)) error {
	if err := d.readChar.EnableNotifications(fn); err != nil {
		return fmt.Errorf("failed to enable notifications: %w", err)
	}
	return nil
}

// Write sends data to the write characteristic. The Signature protocol's
// reference implementation uses an acknowledged write request (NimBLE
// ble_gattc_write_flat), so write-with-response is used here.
func (d *csiDevice) Write(data []byte) error {
	n, err := d.writeChar.Write(data)
	if err != nil {
		return fmt.Errorf("failed to write to device: %w", err)
	}
	if n != len(data) {
		return fmt.Errorf("%w: wrote %d of %d bytes", ErrWriteIncomplete, n, len(data))
	}
	return nil
}

// WriteWithoutResponse sends data to the write characteristic as an
// unacknowledged write command. The Legacy View protocol's reference client
// (bleak, pycsmeter) uses unacknowledged writes.
func (d *csiDevice) WriteWithoutResponse(data []byte) error {
	n, err := d.writeChar.WriteWithoutResponse(data)
	if err != nil {
		return fmt.Errorf("failed to write to device: %w", err)
	}
	if n != len(data) {
		return fmt.Errorf("%w: wrote %d of %d bytes", ErrWriteIncomplete, n, len(data))
	}
	return nil
}

// Profile reports the resolved GATT profile.
func (d *csiDevice) Profile() string { return d.profile }

// Disconnect terminates the BLE connection. Notifications are disabled
// first: the BlueZ backend registers a D-Bus signal match per subscription
// that is only removed by disabling, and BlueZ reuses characteristic
// object paths across reconnects — an undisabled subscription would keep
// receiving frames from every later connection to the same device.
func (d *csiDevice) Disconnect() error {
	if err := d.readChar.EnableNotifications(nil); err != nil {
		// Cleanup is best effort: the characteristic may already be gone.
		// The backend still removes its signal handlers when it errors.
		d.logger.Warn("Failed to disable notifications during disconnect", "error", err)
	}
	if err := d.device.Disconnect(); err != nil {
		return fmt.Errorf("failed to disconnect device: %w", err)
	}
	return nil
}
