// Command csibledump exercises the Chandler Systems BLE stack without MQTT:
// it scans for devices, connects, authenticates, and prints decoded state to
// stdout. It is a diagnostic tool for verifying hardware connectivity and
// protocol correctness.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"tinygo.org/x/bluetooth"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
	"csible2mqtt/internal/decoder"
)

func main() {
	var (
		address     = flag.String("address", "", "Device MAC address (XX:XX:XX:XX:XX:XX); empty for the first discovered device")
		token       = flag.String("token", "", "Signature valve 34 hex character auth token")
		password    = flag.String("password", "1234", "Legacy View valve Bluetooth PIN (btPP)")
		scanOnly    = flag.Bool("scan", false, "Only scan and print matching advertisements")
		scanAll     = flag.Bool("scan-all", false, "Scan and print ALL advertisements (unfiltered, for debugging)")
		gattDump    = flag.Bool("gatt", false, "Connect and dump the device's full GATT table (services and characteristics)")
		sniff       = flag.Bool("sniff", false, "Connect, send the 0xEA ID packet, and dump raw notification frames")
		noID        = flag.Bool("no-id", false, "With -sniff: listen only, do not send the ID packet")
		sniffWait   = flag.Int("sniff-timeout", 30, "Seconds to sniff with -sniff")
		scanWait    = flag.Int("scan-timeout", 0, "Seconds to scan before giving up (0 = forever)")
		pollSeconds = flag.Int("poll-seconds", 60, "Legacy View poll interval in seconds")
		verbosity   = flag.String("verbosity", "debug", "Log level (debug, info, warning, error)")
	)
	flag.Parse()

	os.Exit(run(*address, *token, *password, *pollSeconds, *scanOnly, *scanAll, *gattDump, *sniff, *noID, *sniffWait, *scanWait, *verbosity))
}

// run executes the dump tool and returns the process exit code.
func run(
	address, token, password string,
	pollSeconds int,
	scanOnly, scanAll, gattDump, sniff, noID bool,
	sniffWait, scanWait int,
	verbosity string,
) int {
	logger := setupLogger(verbosity)

	if scanAll {
		return runScanAll(logger, scanWait)
	}

	if gattDump {
		return runGATTDump(logger, address, scanWait)
	}

	if sniff {
		return runSniff(logger, address, noID, sniffWait, scanWait)
	}

	source, err := ble.NewManager(logger)
	if err != nil {
		logger.Error("Failed to initialize Bluetooth", "error", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if scanOnly || (token == "" && password == "") {
		if token == "" && password == "" && !scanOnly {
			logger.Info("No credentials given; running in scan-only mode")
		}
		return runScan(ctx, source, logger, address, scanWait)
	}

	return runDecoder(ctx, source, logger, address, token, password, pollSeconds)
}

// runGATTDump connects to a Chandler Systems device (first match, or the
// given address) and prints every service and characteristic it exposes.
func runGATTDump(logger *slog.Logger, address string, scanWait int) int {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		logger.Error("Failed to initialize Bluetooth", "error", err)
		return 1
	}

	logger.Info("Scanning for a Chandler Systems device")

	res, err := scanForCSI(adapter, logger, address, max(scanWait, 60))
	if err != nil {
		logger.Error("Scan failed", "error", err)
		return 1
	}

	writeLine(os.Stdout, fmt.Sprintf("Connecting to %s (name=%s, rssi=%d)...", res.Address.String(), res.LocalName(), res.RSSI))

	device, err := adapter.Connect(res.Address, bluetooth.ConnectionParams{})
	if err != nil {
		logger.Error("Connect failed", "error", err)
		return 1
	}
	defer func() {
		if discErr := device.Disconnect(); discErr != nil {
			logger.Error("Disconnect failed", "error", discErr)
		}
	}()

	return dumpGATTTable(logger, device)
}

// errDeviceNotFoundScan is returned when no CSI device appears in the scan
// window.
var errDeviceNotFoundScan = errors.New("no Chandler Systems device found in scan window")

// scanForCSI scans until a Chandler Systems advertisement is found and
// returns the raw scan result. It logs every CSI advertisement it sees
// while waiting. On macOS adapter.Scan blocks until StopScan, so the scan
// runs in a goroutine and is stopped explicitly on a match or timeout.
func scanForCSI(adapter *bluetooth.Adapter, logger *slog.Logger, address string, waitSeconds int) (bluetooth.ScanResult, error) {
	matchCh := make(chan bluetooth.ScanResult, 1)
	scanReturn := make(chan error, 1)

	go func() {
		scanReturn <- adapter.Scan(csiScanHandler(logger, address, matchCh))
	}()

	deadline := time.After(time.Duration(waitSeconds) * time.Second)
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case res := <-matchCh:
			if err := adapter.StopScan(); err != nil {
				logger.Warn("Failed to stop scan after match", "error", err)
			}
			if endErr := <-scanReturn; endErr != nil {
				logger.Warn("Scan ended with error", "error", endErr)
			}
			return res, nil

		case <-heartbeat.C:
			logger.Info("Still scanning for a Chandler Systems device...")

		case err := <-scanReturn:
			// Non-blocking platform (Linux): the scan returned on its own.
			if err != nil {
				return bluetooth.ScanResult{}, fmt.Errorf("failed to start scan: %w", err)
			}
			logger.Debug("Scan is running in the background")

		case <-deadline:
			if err := adapter.StopScan(); err != nil {
				logger.Error("Failed to stop scan", "error", err)
			}
			return bluetooth.ScanResult{}, fmt.Errorf("%w (%ds)", errDeviceNotFoundScan, waitSeconds)
		}
	}
}

// csiScanHandler returns a scan callback that forwards the first matching CSI
// advertisement to matchCh and ignores everything else.
func csiScanHandler(
	logger *slog.Logger,
	address string,
	matchCh chan<- bluetooth.ScanResult,
) func(*bluetooth.Adapter, bluetooth.ScanResult) {
	return func(_ *bluetooth.Adapter, res bluetooth.ScanResult) {
		if address != "" && !strings.EqualFold(res.Address.String(), address) {
			return
		}
		for _, mfg := range res.ManufacturerData() {
			if mfg.CompanyID != ble.ManufacturerIDCSI {
				continue
			}
			logger.Info("CSI advertisement", "address", res.Address.String(),
				"name", res.LocalName(), "rssi", res.RSSI)
			select {
			case matchCh <- res:
			default:
			}
			return
		}
	}
}

// runSniff connects to a Chandler Systems device, enables notifications on
// whichever GATT profile it exposes, optionally sends the raw 0xEA ID
// packet, and prints every raw notification frame as hex with a first-byte
// classification. This verifies the device's wire protocol without needing
// an auth token.
func runSniff(logger *slog.Logger, address string, noID bool, sniffWait, scanWait int) int {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		logger.Error("Failed to initialize Bluetooth", "error", err)
		return 1
	}

	res, err := scanForCSI(adapter, logger, address, max(scanWait, 60))
	if err != nil {
		logger.Error("Scan failed", "error", err)
		return 1
	}

	writeLine(os.Stdout, fmt.Sprintf("Connecting to %s (name=%s)...", res.Address.String(), res.LocalName()))

	device, err := adapter.Connect(res.Address, bluetooth.ConnectionParams{})
	if err != nil {
		logger.Error("Connect failed", "error", err)
		return 1
	}
	defer func() {
		if discErr := device.Disconnect(); discErr != nil {
			logger.Error("Disconnect failed", "error", discErr)
		}
	}()

	// Resolve the device's GATT profile: custom CSI or Nordic UART Service.
	chars, err := resolveSniffCharacteristics(device)
	if err != nil {
		logger.Error("Failed to resolve GATT profile", "error", err)
		return 1
	}
	writeLine(os.Stdout, "Using "+chars.profile+" profile")

	frames := make(chan []byte, 16)
	if err := chars.read.EnableNotifications(func(data []byte) {
		buf := append([]byte(nil), data...)
		select {
		case frames <- buf:
		default:
		}
	}); err != nil {
		logger.Error("Failed to enable notifications", "error", err)
		return 1
	}

	if !noID {
		// Mimic the reference queue processor: response timeout of 3s with
		// retries, since the device may drop writes while finishing its
		// connection setup.
		writeLine(os.Stdout, "Sending 0xEA ID packet (with retries)...")
		go func() {
			for range 5 {
				if _, err := chars.write.Write([]byte{0xEA}); err != nil {
					logger.Error("Failed to write ID packet", "error", err)
					return
				}
				time.Sleep(3 * time.Second)
			}
		}()
	}

	writeLine(os.Stdout, fmt.Sprintf("Sniffing notifications for %ds (Ctrl+C to stop)...", sniffWait))
	deadline := time.After(time.Duration(sniffWait) * time.Second)
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-deadline:
			writeLine(os.Stdout, "Sniff finished")
			return 0

		case <-heartbeat.C:
			logger.Info("Still sniffing...")

		case frame := <-frames:
			writeLine(os.Stdout, "RX "+classifyFrame(frame))
		}
	}
}

// charPair holds the resolved notify and write characteristics of a GATT
// profile.
type charPair struct {
	read    bluetooth.DeviceCharacteristic
	write   bluetooth.DeviceCharacteristic
	profile string
}

// gattProfile names a supported GATT profile and its service and
// characteristic UUIDs.
type gattProfile struct {
	name      string
	service   string
	readChar  string
	writeChar string
}

// profileUUIDs holds a profile's parsed service and characteristic UUIDs.
type profileUUIDs struct {
	service bluetooth.UUID
	read    bluetooth.UUID
	write   bluetooth.UUID
}

// parseProfileUUIDs parses the UUID strings of a profile definition.
func parseProfileUUIDs(profile gattProfile) (profileUUIDs, error) {
	serviceUUID, err := bluetooth.ParseUUID(profile.service)
	if err != nil {
		return profileUUIDs{}, fmt.Errorf("invalid %s service UUID: %w", profile.name, err)
	}
	readUUID, err := bluetooth.ParseUUID(profile.readChar)
	if err != nil {
		return profileUUIDs{}, fmt.Errorf("invalid %s read UUID: %w", profile.name, err)
	}
	writeUUID, err := bluetooth.ParseUUID(profile.writeChar)
	if err != nil {
		return profileUUIDs{}, fmt.Errorf("invalid %s write UUID: %w", profile.name, err)
	}

	return profileUUIDs{service: serviceUUID, read: readUUID, write: writeUUID}, nil
}

// matchCharacteristics selects the notify and write characteristics from a
// discovered set by UUID.
func matchCharacteristics(characteristics []bluetooth.DeviceCharacteristic, uuids profileUUIDs) charPair {
	var result charPair
	for _, char := range characteristics {
		switch char.UUID().String() {
		case uuids.read.String():
			result.read = char
		case uuids.write.String():
			result.write = char
		}
	}

	return result
}

// resolveSniffCharacteristics finds the notify and write characteristics on
// whichever CSI GATT profile the device exposes.
func resolveSniffCharacteristics(device bluetooth.Device) (charPair, error) {
	profiles := []gattProfile{
		{"CSI", ble.ServiceUUID, ble.ReadCharUUID, ble.WriteCharUUID},
		{"NUS", ble.NUSServiceUUID, ble.NUSReadCharUUID, ble.NUSWriteCharUUID},
	}

	for _, profile := range profiles {
		uuids, err := parseProfileUUIDs(profile)
		if err != nil {
			return charPair{}, err
		}

		services, err := device.DiscoverServices([]bluetooth.UUID{uuids.service})
		if err != nil {
			// A missing service means this profile is absent; try the next one.
			if errors.Is(err, bluetooth.ErrServiceNotFound) {
				continue
			}
			return charPair{}, fmt.Errorf("failed to discover %s services: %w", profile.name, err)
		}
		if len(services) == 0 {
			continue
		}

		characteristics, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{uuids.read, uuids.write})
		if err != nil {
			return charPair{}, fmt.Errorf("failed to discover %s characteristics: %w", profile.name, err)
		}

		result := matchCharacteristics(characteristics, uuids)
		if result.read.UUID().String() == "" || result.write.UUID().String() == "" {
			continue
		}
		result.profile = profile.name
		return result, nil
	}

	return charPair{}, fmt.Errorf("no CSI GATT profile found: %w", ble.ErrDeviceNotFound)
}

// classifyFrame renders a raw frame as hex with the transport meaning of its
// header byte.
func classifyFrame(frame []byte) string {
	if len(frame) == 0 {
		return "(empty)"
	}

	hdr := frame[0]
	var kind string
	switch {
	case hdr == 0xEA:
		kind = "id-packet"
	case hdr == 0xCC:
		kind = "ack"
	case hdr == 0xC8:
		kind = "nak"
	case hdr == 0xE0:
		kind = "keepalive-marco"
	case hdr == 0xF0:
		kind = "keepalive-polo"
	case hdr == 0xC2:
		kind = "timeout-query"
	case hdr == 0xC3:
		kind = "timeout-ack"
	case hdr&0xC0 == 0xC0:
		kind = "data-single"
	case hdr&0x80 != 0:
		kind = "data-first"
	case hdr&0x40 != 0:
		kind = "data-last"
	default:
		kind = "data-middle"
	}

	return fmt.Sprintf("hdr=0x%02X %-14s len=%d data=%x", hdr, kind, len(frame), frame)
}

// dumpGATTTable prints every service and characteristic of a device.
func dumpGATTTable(logger *slog.Logger, device bluetooth.Device) int {
	services, err := device.DiscoverServices(nil)
	if err != nil {
		logger.Error("Service discovery failed", "error", err)
		return 1
	}

	writeLine(os.Stdout, fmt.Sprintf("GATT table: %d services", len(services)))
	for _, svc := range services {
		writeLine(os.Stdout, "SERVICE "+svc.UUID().String())

		characteristics, charErr := svc.DiscoverCharacteristics(nil)
		if charErr != nil {
			writeLine(os.Stdout, fmt.Sprintf("  (characteristic discovery failed: %v)", charErr))
			continue
		}
		for _, char := range characteristics {
			writeLine(os.Stdout, "  CHAR "+char.UUID().String())
		}
	}

	writeLine(os.Stdout, "GATT dump complete")
	return 0
}

// runScanAll prints every BLE advertisement with a local name or manufacturer
// data, unfiltered, to debug the CSI advertisement format on this platform.
func runScanAll(logger *slog.Logger, waitSeconds int) int {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		logger.Error("Failed to initialize Bluetooth", "error", err)
		return 1
	}

	logger.Info("Scanning ALL BLE advertisements (Ctrl+C to stop)")

	// On macOS adapter.Scan blocks until StopScan; run it in a goroutine so
	// the wait window is enforced either way.
	scanReturn := make(chan error, 1)
	go func() {
		scanReturn <- adapter.Scan(scanAllHandler())
	}()

	deadline := time.After(time.Duration(waitSeconds) * time.Second)
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-deadline:
			if err := adapter.StopScan(); err != nil {
				logger.Error("Failed to stop scan", "error", err)
				return 1
			}
			if endErr := <-scanReturn; endErr != nil {
				logger.Warn("Scan ended with error", "error", endErr)
			}
			logger.Info("Scan finished")
			return 0

		case <-heartbeat.C:
			logger.Info("Still scanning...")

		case err := <-scanReturn:
			// Non-blocking platform: the scan returned on its own.
			if err != nil {
				logger.Error("Scan failed", "error", err)
				return 1
			}
			logger.Info("Scan finished")
			return 0
		}
	}
}

// scanAllHandler returns a scan callback that prints every advertisement with
// a local name or manufacturer data.
func scanAllHandler() func(*bluetooth.Adapter, bluetooth.ScanResult) {
	return func(_ *bluetooth.Adapter, res bluetooth.ScanResult) {
		name := res.LocalName()
		mfgData := res.ManufacturerData()
		mfgParts := make([]string, 0, len(mfgData))
		for _, mfg := range mfgData {
			mfgParts = append(mfgParts, fmt.Sprintf("0x%04X:%X", mfg.CompanyID, mfg.Data))
		}

		// Skip empty anonymous packets that flood the 2.4 GHz band.
		if name == "" && len(mfgParts) == 0 {
			return
		}

		line := fmt.Sprintf("ADV  address=%s rssi=%d", res.Address.String(), res.RSSI)
		if name != "" {
			line += fmt.Sprintf(" name=%q", name)
		}
		if len(mfgParts) > 0 {
			line += " mfg=" + strings.Join(mfgParts, ",")
		}
		writeLine(os.Stdout, line)
	}
}

// runScan prints every matching Chandler Systems advertisement it sees.
func runScan(ctx context.Context, source ble.DeviceSource, logger *slog.Logger, address string, waitSeconds int) int {
	logger.Info("Scanning for Chandler Systems devices (Ctrl+C to stop)")

	if waitSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(waitSeconds)*time.Second)
		defer cancel()
	}

	advCh, err := source.Scan(ctx)
	if err != nil {
		logger.Error("Scan failed", "error", err)
		return 1
	}

	seen := 0
	for {
		select {
		case <-ctx.Done():
			logger.Info("Scan finished", "advertisements", seen)
			return 0
		case adv, ok := <-advCh:
			if !ok {
				logger.Info("Scan finished", "advertisements", seen)
				return 0
			}
			seen++
			if address != "" && adv.Address != config.NormalizeAddress(address) {
				continue
			}
			writeLine(os.Stdout, fmt.Sprintf("ADV  address=%s name=%s rssi=%d", adv.Address, adv.Name, adv.RSSI))
		}
	}
}

// runDecoder runs the full decoder pipeline (scan, connect, handshake,
// auth, decode) and prints decoded state updates as JSON.
func runDecoder(ctx context.Context, source ble.DeviceSource, logger *slog.Logger, address, token, password string, pollSeconds int) int {
	cfg := config.DefaultConfig()
	cfg.BLE.ScanTimeoutSeconds = 30
	cfg.Devices = []config.DeviceConfig{{
		Address:     config.NormalizeAddress(address),
		Name:        "CSI Device",
		AuthToken:   strings.ToUpper(strings.ReplaceAll(token, "-", "")),
		Password:    password,
		PollSeconds: pollSeconds,
	}}

	dec := decoder.NewDecoder(cfg, source, logger)
	dec.SetOnDeviceAcquired(func() {
		logger.Info("Device acquired")
	})

	msgChan, errChan, doneChan := dec.Channels()

	logger.Info("Starting decoder", "address", cfg.Devices[0].Address, "token_set", token != "", "password_set", password != "")
	if err := dec.Start(ctx); err != nil {
		logger.Error("Failed to start decoder", "error", err)
		return 1
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")

	for {
		select {
		case <-ctx.Done():
			logger.Info("Shutting down")
			if err := dec.Stop(); err != nil {
				logger.Error("Failed to stop decoder", "error", err)
			}
			return 0

		case msg := <-msgChan:
			writeLine(os.Stdout, fmt.Sprintf("=== %s (%s) ===", msg.DeviceID, msg.Config.Name))
			if err := enc.Encode(msg.State); err != nil {
				logger.Error("Failed to encode state", "error", err)
			}

		case err := <-errChan:
			logger.Error("Decoder error", "error", err)

		case <-doneChan:
			logger.Warn("Decoder stopped")
			return 1
		}
	}
}

// writeLine writes a line to a writer, treating a broken pipe as success.
func writeLine(w io.Writer, line string) {
	if _, err := fmt.Fprintln(w, line); err != nil {
		// The output stream is already broken; stderr is the last place left to
		// report it.
		fmt.Fprintf(os.Stderr, "write failed: %v\n", err)
	}
}

// setupLogger configures the logger based on verbosity level.
func setupLogger(verbosity string) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(verbosity) {
	case "error":
		level = slog.LevelError
	case "warning":
		level = slog.LevelWarn
	case "info":
		level = slog.LevelInfo
	case "debug":
		level = slog.LevelDebug
	default:
		level = slog.LevelInfo
	}

	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}
